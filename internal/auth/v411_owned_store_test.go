package auth

import (
	"context"
	"errors"
	"testing"

	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// V411 Story U: Sharko owns the users store. These tests cover the one-time
// copy from the old chart-rendered objects and the first-admin path.

const (
	v411NS     = "sharko-gap"
	v411Legacy = "sharko-gap"
	v411Owned  = "sharko-gap-auth"
)

func v411Store(objs ...runtime.Object) (*Store, *fake.Clientset) {
	cs := fake.NewSimpleClientset(objs...)
	s := &Store{users: map[string]*UserAccount{}, passHash: map[string]string{}, mustChange: map[string]bool{},
		userTokens: map[string]string{}, tokens: map[string]*APIToken{}}
	s.SetClientForTest(cs, v411NS, v411Owned)
	return s, cs
}

func mustHash(t *testing.T, pw string) []byte {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// An existing 4.1.0 install: every user, role and hash is kept exactly, and
// chart-only keys (encryption key, bootstrap plaintext) are NOT copied.
func TestV411MigrationKeepsUsersRolesAndHashesExactly(t *testing.T) {
	adminHash, userHash := mustHash(t, "admin-pw-1"), mustHash(t, "user-pw-1")
	accounts := "admin:\n  enabled: true\n  role: admin\nb1user:\n  enabled: true\n  role: operator\n"
	s, cs := v411Store(
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: v411Legacy, Namespace: v411NS}, Data: map[string][]byte{
			"admin.password":          adminHash,
			"b1user.password":         userHash,
			"SHARKO_ENCRYPTION_KEY":   []byte("enc"),
			"admin.bootstrapPassword": []byte("plain"),
		}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: v411Legacy + "-users", Namespace: v411NS},
			Data: map[string]string{"accounts": accounts}},
	)
	if err := s.EnsureOwnedStore(context.Background(), v411Legacy); err != nil {
		t.Fatalf("EnsureOwnedStore: %v", err)
	}
	sec, err := cs.CoreV1().Secrets(v411NS).Get(context.Background(), v411Owned, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("owned Secret not made: %v", err)
	}
	if string(sec.Data["admin.password"]) != string(adminHash) || string(sec.Data["b1user.password"]) != string(userHash) {
		t.Error("the hashes were not copied byte for byte")
	}
	for _, k := range []string{"SHARKO_ENCRYPTION_KEY", "admin.bootstrapPassword", "admin.initialPassword"} {
		if _, ok := sec.Data[k]; ok {
			t.Errorf("key %q must not be in the users store Secret", k)
		}
	}
	if sec.Labels["app.kubernetes.io/managed-by"] != OwnedByLabelValue {
		t.Errorf("owned Secret managed-by = %q, want %q", sec.Labels["app.kubernetes.io/managed-by"], OwnedByLabelValue)
	}
	cm, err := cs.CoreV1().ConfigMaps(v411NS).Get(context.Background(), v411Owned+"-users", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("owned ConfigMap not made: %v", err)
	}
	if cm.Data["accounts"] != accounts {
		t.Errorf("users not copied exactly:\n%s", cm.Data["accounts"])
	}
	if err := s.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !s.ValidateCredentials("admin", "admin-pw-1") || !s.ValidateCredentials("b1user", "user-pw-1") {
		t.Error("an existing user can no longer log in after the copy")
	}
	if u := s.GetUser("b1user"); u == nil || u.Role != "operator" {
		t.Errorf("b1user role not kept: %+v", u)
	}
}

// Rollback-shaped: once the owned store exists, a later change to the OLD
// objects (what helm rollback to 4.1.0 writes back) never reaches it.
func TestV411OldObjectsChangedLaterNeverReachTheOwnedStore(t *testing.T) {
	newHash := mustHash(t, "new-pw")
	s, _ := v411Store(
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: v411Owned, Namespace: v411NS},
			Data: map[string][]byte{"admin.password": newHash, "b1user.password": mustHash(t, "u")}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: v411Owned + "-users", Namespace: v411NS},
			Data: map[string]string{"accounts": "admin:\n  enabled: true\n  role: admin\nb1user:\n  enabled: true\n  role: viewer\n"}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: v411Legacy, Namespace: v411NS},
			Data: map[string][]byte{"admin.password": mustHash(t, "old-retired-pw")}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: v411Legacy + "-users", Namespace: v411NS},
			Data: map[string]string{"accounts": defaultAccountsYAML}},
	)
	if err := s.EnsureOwnedStore(context.Background(), v411Legacy); err != nil {
		t.Fatal(err)
	}
	if err := s.reload(); err != nil {
		t.Fatal(err)
	}
	if s.ValidateCredentials("admin", "old-retired-pw") {
		t.Error("a retired admin password from the old chart Secret works again")
	}
	if !s.ValidateCredentials("admin", "new-pw") || s.GetUser("b1user") == nil {
		t.Error("the owned store was changed by the old objects")
	}
}

// ArgoCD-shaped / new install: nothing to copy, no operator password. Sharko
// makes the first password, keeps it for the one-time log, and the first
// login must change it.
func TestV411NewInstallMakesAFirstPasswordThatMustBeChanged(t *testing.T) {
	t.Setenv("SHARKO_BOOTSTRAP_ADMIN_PASSWORD", "")
	s, cs := v411Store()
	if err := s.EnsureOwnedStore(context.Background(), v411Legacy); err != nil {
		t.Fatal(err)
	}
	sec, err := cs.CoreV1().Secrets(v411NS).Get(context.Background(), v411Owned, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	first := string(sec.Data["admin.initialPassword"])
	if len(first) != 16 {
		t.Fatalf("first password length %d, want 16", len(first))
	}
	if bcrypt.CompareHashAndPassword(sec.Data["admin.password"], []byte(first)) != nil {
		t.Fatal("admin.password is not the hash of admin.initialPassword")
	}
	if err := s.reload(); err != nil {
		t.Fatal(err)
	}
	if !s.ValidateCredentials("admin", first) || !s.MustChangePassword("admin") {
		t.Error("the first password must log in and must have to be changed")
	}
}

// Operator password on its way (inline or existingSecret): Sharko makes no
// random password; SeedBootstrapAdminFromEnv writes the hash into the owned
// Secret.
func TestV411OperatorPasswordIsSeededIntoTheOwnedStore(t *testing.T) {
	t.Setenv("SHARKO_BOOTSTRAP_ADMIN_PASSWORD", "operator-chosen-pw")
	s, cs := v411Store()
	if err := s.EnsureOwnedStore(context.Background(), v411Legacy); err != nil {
		t.Fatal(err)
	}
	sec, _ := cs.CoreV1().Secrets(v411NS).Get(context.Background(), v411Owned, metav1.GetOptions{})
	if _, ok := sec.Data["admin.initialPassword"]; ok {
		t.Fatal("a random first password was made although the operator set one")
	}
	if err := s.SeedBootstrapAdminFromEnv(); err != nil {
		t.Fatal(err)
	}
	if err := s.reload(); err != nil {
		t.Fatal(err)
	}
	if !s.ValidateCredentials("admin", "operator-chosen-pw") {
		t.Error("the operator password does not log in")
	}
}

// A passing read error must not make a fresh store: that would hide the real
// users for good, because the old objects are never read again.
func TestV411ReadErrorMakesNothing(t *testing.T) {
	s, cs := v411Store(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: v411Legacy, Namespace: v411NS},
		Data: map[string][]byte{"admin.password": mustHash(t, "x")}})
	cs.PrependReactor("get", "secrets", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.(k8stesting.GetAction).GetName() == v411Legacy {
			return true, nil, errors.New("etcd is slow")
		}
		return false, nil, nil
	})
	if err := s.EnsureOwnedStore(context.Background(), v411Legacy); err == nil {
		t.Fatal("want an error")
	}
	if _, err := cs.CoreV1().Secrets(v411NS).Get(context.Background(), v411Owned, metav1.GetOptions{}); err == nil {
		t.Error("an owned Secret was made after a read error")
	}
}
