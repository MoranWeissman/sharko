package auth

// docs2_upgraded_first_password_test.go — DOCS-2. Sharko 4.0.x printed the
// admin's first password and kept it in sharko-initial-admin-secret, but
// saved no "must pick a new password" mark. After an upgrade nothing asked
// the admin to change it. Now each start looks: a Sharko-made Secret whose
// password still matches the admin's saved hash puts the mark on.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const docs2FirstPassword = "made-by-sharko-4-0-x"

// docs2Server is an install upgraded from 4.0.x: the admin's hash is in the
// auth Secret, there is no mark and no admin.initialPassword (4.0.x took it
// out at the first start), and sharko-initial-admin-secret is still there.
func docs2Server(t *testing.T, adminPassword string, labelled bool) (*rvServer, *Store) {
	t.Helper()
	t.Setenv(EnvBootstrapAdminPassword, "")
	hash, err := bcrypt.GenerateFromPassword([]byte(adminPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	srv := newRVServer(t, "admin:\n  enabled: true\n  role: admin\n", map[string][]byte{
		"admin.password": hash,
	})
	initial := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: InitialAdminSecretName, Namespace: rvNS},
		Data:       map[string][]byte{"username": []byte("admin"), "password": []byte(docs2FirstPassword)},
	}
	if labelled {
		initial.Labels = map[string]string{
			"app.kubernetes.io/managed-by": "sharko",
			"app.kubernetes.io/component":  "bootstrap",
		}
	}
	if _, err := srv.cs.CoreV1().Secrets(rvNS).Create(context.Background(), initial, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	st := srv.store()
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if st.MustChangePassword("admin") {
		t.Fatal("the upgraded admin has a mark before the check ran")
	}
	return srv, st
}

func TestDOCS2_UpgradedAdminStillOnTheFirstPasswordIsAsked(t *testing.T) {
	buf, restore := captureSlog(t)
	defer restore()
	srv, st := docs2Server(t, docs2FirstPassword, true)

	marked, err := st.MarkFirstPasswordStillInUse(context.Background())
	if err != nil || !marked {
		t.Fatalf("MarkFirstPasswordStillInUse = %v, %v; want true, nil", marked, err)
	}
	if !markIn(srv.secretData(t), "admin") {
		t.Errorf("the mark was not saved: the Secret has %v", keysOf(srv.secretData(t)))
	}
	if !st.ValidateCredentials("admin", docs2FirstPassword) {
		t.Fatal("the first password does not work")
	}
	if !st.MustChangePassword("admin") {
		t.Error("the upgraded admin still on the first password is not asked for a new one")
	}
	const want = "the admin still uses the password in sharko-initial-admin-secret, so Sharko asks for a new one at the next login"
	if FirstPasswordStillInUseLog != want {
		t.Errorf("log line = %q, want %q", FirstPasswordStillInUseLog, want)
	}
	if !strings.Contains(buf.String(), want) {
		t.Errorf("no log line saying why: %s", buf.String())
	}
	if strings.Contains(buf.String(), docs2FirstPassword) {
		t.Error("the log carries the password")
	}

	// The pair: once the admin picks their own, the mark is gone, and a
	// restart does not put it back (the old password no longer matches).
	if err := st.UpdatePassword("admin", docs2FirstPassword, "my-own-new-password-123"); err != nil {
		t.Fatalf("UpdatePassword: %v", err)
	}
	if st.MustChangePassword("admin") {
		t.Error("still asked after picking an own password")
	}
	fresh := srv.store()
	if err := fresh.reload(); err != nil {
		t.Fatal(err)
	}
	if again, err := fresh.MarkFirstPasswordStillInUse(context.Background()); err != nil || again {
		t.Errorf("after the change a restart marks again: %v, %v", again, err)
	}
	if fresh.MustChangePassword("admin") {
		t.Error("after the change and a restart the admin is asked again")
	}
}

func TestDOCS2_AdminWhoPickedTheirOwnIsNotAsked(t *testing.T) {
	srv, st := docs2Server(t, "the-admin-picked-this-one", true)
	marked, err := st.MarkFirstPasswordStillInUse(context.Background())
	if err != nil || marked {
		t.Fatalf("MarkFirstPasswordStillInUse = %v, %v; want false, nil", marked, err)
	}
	if st.MustChangePassword("admin") || markIn(srv.secretData(t), "admin") {
		t.Error("an admin who changed the first password is asked for a new one")
	}
}

func TestDOCS2_SecretSomeoneElseMadeIsNotTrusted(t *testing.T) {
	// Same password, but no Sharko labels: someone made this Secret, for
	// example for bootstrapAdmin.existingSecret. It says nothing about
	// whether Sharko printed the password.
	srv, st := docs2Server(t, docs2FirstPassword, false)
	marked, err := st.MarkFirstPasswordStillInUse(context.Background())
	if err != nil || marked {
		t.Fatalf("MarkFirstPasswordStillInUse = %v, %v; want false, nil", marked, err)
	}
	if st.MustChangePassword("admin") || markIn(srv.secretData(t), "admin") {
		t.Error("a Secret without Sharko's labels put the mark on")
	}
}

func TestDOCS2_InstallerChosePasswordIsNotAsked(t *testing.T) {
	srv, st := docs2Server(t, docs2FirstPassword, true)
	t.Setenv(EnvBootstrapAdminPassword, docs2FirstPassword)
	marked, err := st.MarkFirstPasswordStillInUse(context.Background())
	if err != nil || marked {
		t.Fatalf("MarkFirstPasswordStillInUse = %v, %v; want false, nil", marked, err)
	}
	if st.MustChangePassword("admin") || markIn(srv.secretData(t), "admin") {
		t.Error("asked for a new password although each start puts the installer's back")
	}
}

func TestDOCS2_NoSecretIsFine(t *testing.T) {
	srv, st := docs2Server(t, docs2FirstPassword, true)
	if err := srv.cs.CoreV1().Secrets(rvNS).Delete(context.Background(), InitialAdminSecretName, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	marked, err := st.MarkFirstPasswordStillInUse(context.Background())
	if err != nil || marked {
		t.Fatalf("MarkFirstPasswordStillInUse = %v, %v; want false, nil", marked, err)
	}
}

func TestDOCS2_MarkHoldsThroughTheFirstLoginWhenTheSaveFails(t *testing.T) {
	srv, st := docs2Server(t, docs2FirstPassword, true)
	forbidden := apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, rvSecret, errors.New("no"))
	for n := 1; n <= 10; n++ {
		srv.failCall("update", "secrets", n, forbidden)
	}
	marked, err := st.MarkFirstPasswordStillInUse(context.Background())
	if !marked || err == nil {
		t.Fatalf("MarkFirstPasswordStillInUse = %v, %v; want true and the save error", marked, err)
	}
	if !st.ValidateCredentials("admin", docs2FirstPassword) {
		t.Fatal("the first password does not work")
	}
	if !st.MustChangePassword("admin") {
		t.Error("the first login wiped a mark that could not be saved")
	}
}

func TestDOCS2_MarkSaveRetriesOnAConflict(t *testing.T) {
	srv, st := docs2Server(t, docs2FirstPassword, true)
	srv.failCall("update", "secrets", 1, apierrors.NewConflict(
		schema.GroupResource{Resource: "secrets"}, rvSecret, errors.New("moved on")))
	if marked, err := st.MarkFirstPasswordStillInUse(context.Background()); !marked || err != nil {
		t.Fatalf("MarkFirstPasswordStillInUse = %v, %v; want true, nil", marked, err)
	}
	if !markIn(srv.secretData(t), "admin") {
		t.Errorf("one conflict lost the mark: the Secret has %v", keysOf(srv.secretData(t)))
	}
}
