package auth

// lo24_initial_secret_delete_test.go — leftover LO-24, the Secret part. Once
// the first admin picked their own password, the generated one in
// sharko-initial-admin-secret no longer works. Sharko deletes that Secret, but
// only the one Sharko made, and only for the user who changed the password.

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// firstAdminStore makes the first admin the way a real first start does, and
// returns the store and the generated password read back from the Secret.
func firstAdminStore(t *testing.T) (*Store, string) {
	t.Helper()
	t.Setenv(EnvBootstrapAdminPassword, "")
	t.Setenv(EnvWriteInitialAdminSecret, "")
	s := newEmptyK8sStore(t)
	if s.mustChange == nil {
		s.mustChange = make(map[string]bool)
	}
	_, restore := captureSlog(t)
	defer restore()
	if created, err := s.EnsureInitialAdmin(context.Background()); err != nil || !created {
		t.Fatalf("EnsureInitialAdmin: created=%v err=%v", created, err)
	}
	sec, err := s.clientset.CoreV1().Secrets(testBootstrapNS).Get(context.Background(), InitialAdminSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("the first start did not write %s: %v", InitialAdminSecretName, err)
	}
	return s, string(sec.Data["password"])
}

func initialSecretExists(t *testing.T, s *Store) bool {
	t.Helper()
	_, err := s.clientset.CoreV1().Secrets(testBootstrapNS).Get(context.Background(), InitialAdminSecretName, metav1.GetOptions{})
	if err == nil {
		return true
	}
	if !apierrors.IsNotFound(err) {
		t.Fatalf("reading %s: %v", InitialAdminSecretName, err)
	}
	return false
}

func TestLO24_SharkosOwnFirstPasswordSecretIsDeletedAfterTheChange(t *testing.T) {
	s, first := firstAdminStore(t)
	if err := s.UpdatePassword("admin", first, "a-new-password-of-mine"); err != nil {
		t.Fatalf("UpdatePassword: %v", err)
	}
	deleted, err := s.DeleteGeneratedInitialAdminSecretFor(context.Background(), "admin")
	if err != nil || !deleted {
		t.Fatalf("deleted=%v err=%v, want the Secret Sharko made deleted", deleted, err)
	}
	if initialSecretExists(t, s) {
		t.Fatal("the Secret with the old first password is still there")
	}
	// A second change finds nothing to do, and says so without an error.
	deleted, err = s.DeleteGeneratedInitialAdminSecretFor(context.Background(), "admin")
	if err != nil || deleted {
		t.Fatalf("second call: deleted=%v err=%v, want false and no error", deleted, err)
	}
}

// The Secret `sharko reset-admin` writes carries the same labels, so it goes
// too once the admin picked a new password after the reset.
func TestLO24_TheResetAdminSecretIsSharkosOwnToo(t *testing.T) {
	s := newBootstrapStore(t, nil)
	if _, err := s.clientset.CoreV1().Secrets(testBootstrapNS).Create(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      InitialAdminSecretName,
			Namespace: testBootstrapNS,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "sharko",
				"app.kubernetes.io/component":  "bootstrap",
			},
			Annotations: map[string]string{"sharko.dev/initial-secret": "rotated-on-reset-admin"},
		},
		Data: map[string][]byte{"username": []byte("admin"), "password": []byte("from-reset-admin")},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	deleted, err := s.DeleteGeneratedInitialAdminSecretFor(context.Background(), "admin")
	if err != nil || !deleted || initialSecretExists(t, s) {
		t.Fatalf("deleted=%v err=%v, want the reset-admin Secret deleted", deleted, err)
	}
}

// A Secret with this name that the installer made (no Sharko labels) is
// never deleted.
func TestLO24_AnInstallersOwnSecretWithThatNameIsLeftAlone(t *testing.T) {
	s := newBootstrapStore(t, nil)
	if _, err := s.clientset.CoreV1().Secrets(testBootstrapNS).Create(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: InitialAdminSecretName, Namespace: testBootstrapNS},
		Data:       map[string][]byte{"username": []byte("admin"), "password": []byte("the-installers-own")},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	deleted, err := s.DeleteGeneratedInitialAdminSecretFor(context.Background(), "admin")
	if err != nil || deleted {
		t.Fatalf("deleted=%v err=%v, want the installer's Secret left alone", deleted, err)
	}
	if !initialSecretExists(t, s) {
		t.Fatal("the installer's own Secret was deleted")
	}
}

// Another user changing their password does not touch the admin's Secret.
func TestLO24_AnotherUsersChangeLeavesTheSecret(t *testing.T) {
	s, _ := firstAdminStore(t)
	deleted, err := s.DeleteGeneratedInitialAdminSecretFor(context.Background(), "bob")
	if err != nil || deleted {
		t.Fatalf("deleted=%v err=%v, want nothing deleted for another user", deleted, err)
	}
	if !initialSecretExists(t, s) {
		t.Fatal("bob's password change deleted the admin's Secret")
	}
}

// sharkoLabelledInitialSecret writes sharko-initial-admin-secret with
// Sharko's own labels, the way `sharko reset-admin` does.
func sharkoLabelledInitialSecret(t *testing.T, s *Store, password string) {
	t.Helper()
	if _, err := s.clientset.CoreV1().Secrets(testBootstrapNS).Create(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      InitialAdminSecretName,
			Namespace: testBootstrapNS,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "sharko",
				"app.kubernetes.io/component":  "bootstrap",
			},
			Annotations: map[string]string{"sharko.dev/initial-secret": "rotated-on-reset-admin"},
		},
		Data: map[string][]byte{"username": []byte("admin"), "password": []byte(password)},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

// AUTH-8. The installer chose the admin password, so the server never wrote
// this Secret, but `sharko reset-admin` did, with Sharko's labels. Once the
// admin picked their own password after the reset, the reset password in it
// no longer works, so it goes.
func TestAUTH8_InstallerChosePassword_ResetAdminSecretGoesAfterTheChange(t *testing.T) {
	t.Setenv(EnvBootstrapAdminPassword, "the-installer-chose-this")
	s := newBootstrapStore(t, nil)
	sharkoLabelledInitialSecret(t, s, "from-reset-admin")
	deleted, err := s.DeleteGeneratedInitialAdminSecretFor(context.Background(), "admin")
	if err != nil || !deleted {
		t.Fatalf("deleted=%v err=%v, want the reset-admin Secret with its dead password deleted", deleted, err)
	}
	if initialSecretExists(t, s) {
		t.Fatal("the Secret from reset-admin is still there, holding a password that no longer works")
	}
}

// The pair: a Sharko-labelled Secret that holds the installer's own password
// is kept. Sharko puts that password back on every start, so it still works,
// and the install may read it from this very Secret.
func TestAUTH8_InstallerChosePassword_SecretWithThatPasswordIsKept(t *testing.T) {
	t.Setenv(EnvBootstrapAdminPassword, "the-installer-chose-this")
	s := newBootstrapStore(t, nil)
	sharkoLabelledInitialSecret(t, s, "the-installer-chose-this")
	deleted, err := s.DeleteGeneratedInitialAdminSecretFor(context.Background(), "admin")
	if err != nil || deleted {
		t.Fatalf("deleted=%v err=%v, want the Secret that holds the installer's password kept", deleted, err)
	}
	if !initialSecretExists(t, s) {
		t.Fatal("the Secret that holds the installer's live password was deleted")
	}
}

func TestLO24_NoSecretAndLocalModeAreNotErrors(t *testing.T) {
	s := newBootstrapStore(t, nil)
	if deleted, err := s.DeleteGeneratedInitialAdminSecretFor(context.Background(), "admin"); err != nil || deleted {
		t.Fatalf("no Secret: deleted=%v err=%v", deleted, err)
	}
	local := newLocalStore(t)
	if deleted, err := local.DeleteGeneratedInitialAdminSecretFor(context.Background(), "admin"); err != nil || deleted {
		t.Fatalf("local mode: deleted=%v err=%v", deleted, err)
	}
}

// A refused delete comes back as an error, so the caller can log it. The
// Secret stays.
func TestLO24_ARefusedDeleteIsAnError(t *testing.T) {
	s, _ := firstAdminStore(t)
	cs := s.clientset.(*fake.Clientset)
	cs.PrependReactor("delete", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, InitialAdminSecretName, nil)
	})
	deleted, err := s.DeleteGeneratedInitialAdminSecretFor(context.Background(), "admin")
	if err == nil || deleted {
		t.Fatalf("deleted=%v err=%v, want an error", deleted, err)
	}
	if !apierrors.IsForbidden(err) {
		t.Fatalf("the error lost its kind: %v", err)
	}
}

// The delete names the exact Secret that was read, so one replaced in
// between is not deleted by mistake.
func TestLO24_TheDeleteNamesTheSecretItRead(t *testing.T) {
	s, _ := firstAdminStore(t)
	cs := s.clientset.(*fake.Clientset)
	var opts metav1.DeleteOptions
	cs.PrependReactor("delete", "secrets", func(a k8stesting.Action) (bool, runtime.Object, error) {
		opts = a.(k8stesting.DeleteActionImpl).DeleteOptions
		return false, nil, nil
	})
	if _, err := s.DeleteGeneratedInitialAdminSecretFor(context.Background(), "admin"); err != nil {
		t.Fatal(err)
	}
	if opts.Preconditions == nil || opts.Preconditions.ResourceVersion == nil || opts.Preconditions.UID == nil {
		t.Fatalf("the delete has no preconditions: %+v", opts)
	}
}
