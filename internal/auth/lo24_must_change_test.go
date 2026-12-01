package auth

// lo24_must_change_test.go — leftover LO-24. A user whose password someone
// else knows must pick a new one before Sharko does anything else for them.
// The mark is saved as `<user>.mustChangePassword` = "true" in the auth
// Secret, so it lasts across a restart. These tests check who gets the mark,
// who does not, and what takes it away.

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// markIn reports whether the Secret data holds the mark for username.
func markIn(data map[string][]byte, username string) bool {
	return string(data[username+".mustChangePassword"]) == "true"
}

func TestLO24_TheMarkKeyIsWhatResetAdminWrites(t *testing.T) {
	// cmd/sharko/reset_admin.go writes this key by its literal name.
	if got := MustChangePasswordKey("admin"); got != "admin.mustChangePassword" {
		t.Fatalf("MustChangePasswordKey(admin) = %q, want admin.mustChangePassword", got)
	}
}

func TestLO24_CreateUserK8s_SavesTheMark(t *testing.T) {
	srv := newRVServer(t, delAccounts, map[string][]byte{"alice.password": []byte("alice-hash")})
	st := srv.store()
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, err := st.CreateUser("erin", "viewer"); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if !markIn(srv.secretData(t), "erin") {
		t.Errorf("the Secret has no mark for the new user: %v", keysOf(srv.secretData(t)))
	}
	if !st.MustChangePassword("erin") {
		t.Error("MustChangePassword(erin) = false right after the create")
	}
	if st.MustChangePassword("alice") {
		t.Error("a user who was already there got the mark")
	}

	// A restart reads it back from the Secret.
	fresh := srv.store()
	if err := fresh.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !fresh.MustChangePassword("erin") {
		t.Error("after a restart the mark is gone; it must come back from the Secret")
	}
}

func TestLO24_CreateUserK8s_UndoTakesTheMarkOut(t *testing.T) {
	srv := newRVServer(t, delAccounts, map[string][]byte{"alice.password": []byte("alice-hash")})
	srv.failCall("update", "configmaps", 1, errBoom)
	st := srv.store()
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, err := st.CreateUser("erin", "viewer"); err == nil {
		t.Fatal("CreateUser worked, want the ConfigMap write to fail")
	}
	if _, ok := srv.secretData(t)["erin.mustChangePassword"]; ok {
		t.Error("the create failed, but its mark is still in the Secret")
	}
	if st.MustChangePassword("erin") {
		t.Error("the create failed, but the mark is in memory")
	}
}

func TestLO24_CreateUserK8s_UndoPutsBackAnOldMark(t *testing.T) {
	// An old password entry with no user entry, and an old mark next to it.
	// A failed create puts both back the way they were.
	srv := newRVServer(t, delAccounts, map[string][]byte{
		"alice.password":          []byte("alice-hash"),
		"erin.password":           []byte("orphan-hash"),
		"erin.mustChangePassword": []byte("true"),
	})
	srv.failCall("update", "configmaps", 1, errBoom)
	st := srv.store()
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, err := st.CreateUser("erin", "viewer"); err == nil {
		t.Fatal("CreateUser worked, want the ConfigMap write to fail")
	}
	data := srv.secretData(t)
	if string(data["erin.password"]) != "orphan-hash" || !markIn(data, "erin") {
		t.Errorf("the old entries were not put back: password %q, mark %q", data["erin.password"], data["erin.mustChangePassword"])
	}
}

func TestLO24_ResetPasswordK8s_SavesTheMark(t *testing.T) {
	srv, st := newPasswordServer(t)
	if st.MustChangePassword("dana") {
		t.Fatal("dana has the mark before any reset")
	}
	if _, err := st.ResetPassword("dana"); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}
	if !markIn(srv.secretData(t), "dana") {
		t.Errorf("the Secret has no mark after a reset: %v", keysOf(srv.secretData(t)))
	}
	if !st.MustChangePassword("dana") {
		t.Error("MustChangePassword(dana) = false after a reset")
	}
}

func TestLO24_UpdatePasswordK8s_TakesTheMarkAway(t *testing.T) {
	srv, st := newPasswordServer(t)
	putSecretKey(t, srv, "dana.mustChangePassword", "true")
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !st.MustChangePassword("dana") {
		t.Fatal("the mark written into the Secret was not read")
	}
	if err := st.UpdatePassword("dana", pwOld, pwNew); err != nil {
		t.Fatalf("UpdatePassword: %v", err)
	}
	if _, ok := srv.secretData(t)["dana.mustChangePassword"]; ok {
		t.Error("the user picked a new password, but the mark is still in the Secret")
	}
	if st.MustChangePassword("dana") {
		t.Error("the user picked a new password, but the mark is still in memory")
	}
}

func TestLO24_UpdatePasswordFails_KeepsTheMark(t *testing.T) {
	srv, st := newPasswordServer(t)
	putSecretKey(t, srv, "dana.mustChangePassword", "true")
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if err := st.UpdatePassword("dana", "not-the-password", pwNew); err == nil {
		t.Fatal("UpdatePassword with a wrong current password worked")
	}
	if !st.MustChangePassword("dana") || !markIn(srv.secretData(t), "dana") {
		t.Error("a refused change took the mark away")
	}
}

func TestLO24_DeleteUserK8s_TakesTheMarkOut(t *testing.T) {
	srv, st := newPasswordServer(t)
	putSecretKey(t, srv, "dana.mustChangePassword", "true")
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if err := st.DeleteUser("dana"); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
	if _, ok := srv.secretData(t)["dana.mustChangePassword"]; ok {
		t.Error("the user is deleted, but the mark is still in the Secret")
	}
	if st.MustChangePassword("dana") {
		t.Error("the user is deleted, but the mark is still in memory")
	}
}

func TestLO24_OnlyTrueCounts(t *testing.T) {
	srv, st := newPasswordServer(t)
	putSecretKey(t, srv, "dana.mustChangePassword", "false")
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if st.MustChangePassword("dana") {
		t.Error(`a mark that says "false" counted`)
	}
}

func TestLO24_ChartFirstAdmin_GetsTheMark(t *testing.T) {
	t.Setenv(EnvBootstrapAdminPassword, "")
	t.Setenv(EnvWriteInitialAdminSecret, "false")
	st := newBootstrapStore(t, map[string][]byte{
		"admin.password":        []byte("hash"),
		"admin.initialPassword": []byte("chart-made-password"),
	})
	st.MaybeLogBootstrapCredential()
	sec, err := st.clientset.CoreV1().Secrets(testBootstrapNS).Get(context.Background(), testBootstrapSecret, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !markIn(sec.Data, "admin") {
		t.Errorf("the first admin from the chart has no mark in the Secret: %v", keysOf(sec.Data))
	}
	if _, ok := sec.Data["admin.initialPassword"]; ok {
		t.Error("the first password is still in the Secret")
	}
	if !st.MustChangePassword("admin") {
		t.Error("the first admin from the chart has no mark in memory")
	}
}

func TestLO24_ChartFirstAdmin_AlreadyShown_NoNewMark(t *testing.T) {
	// No first password left in the Secret: it was shown and taken out
	// before (an install from before this change, or a restart). Nothing is
	// marked then.
	t.Setenv(EnvBootstrapAdminPassword, "")
	st := newBootstrapStore(t, map[string][]byte{"admin.password": []byte("hash")})
	st.MaybeLogBootstrapCredential()
	if st.MustChangePassword("admin") {
		t.Error("an admin whose first password was already shown got the mark")
	}
}

func TestLO24_GeneratedFirstAdminK8s_GetsTheMark(t *testing.T) {
	t.Setenv(EnvBootstrapAdminPassword, "")
	t.Setenv(EnvWriteInitialAdminSecret, "false")

	t.Run("no Secret yet", func(t *testing.T) {
		st := newEmptyK8sStore(t)
		if _, err := st.EnsureInitialAdmin(context.Background()); err != nil {
			t.Fatalf("EnsureInitialAdmin: %v", err)
		}
		assertAdminMarked(t, st)
	})
	t.Run("Secret already there", func(t *testing.T) {
		st := newBootstrapStore(t, map[string][]byte{"SHARKO_ENCRYPTION_KEY": []byte("k")})
		if _, err := st.EnsureInitialAdmin(context.Background()); err != nil {
			t.Fatalf("EnsureInitialAdmin: %v", err)
		}
		assertAdminMarked(t, st)
	})
}

func assertAdminMarked(t *testing.T, st *Store) {
	t.Helper()
	sec, err := st.clientset.CoreV1().Secrets(st.namespace).Get(context.Background(), st.secretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !markIn(sec.Data, "admin") {
		t.Errorf("the generated first admin has no mark in the Secret: %v", keysOf(sec.Data))
	}
	if !st.MustChangePassword("admin") {
		t.Error("the generated first admin has no mark in memory")
	}
}

func TestLO24_OperatorPickedAdminPassword_NoMark(t *testing.T) {
	// SHARKO_BOOTSTRAP_ADMIN_PASSWORD is put back on every start, so a
	// change would not last. The mark is taken away on this path.
	t.Setenv(EnvBootstrapAdminPassword, "operator-picked-password")
	st := newBootstrapStore(t, map[string][]byte{
		"admin.password":           []byte("old"),
		"admin.mustChangePassword": []byte("true"),
	})
	st.mu.Lock()
	st.setMustChangeLocked("admin", true)
	st.mu.Unlock()
	if err := st.SeedBootstrapAdminFromEnv(); err != nil {
		t.Fatalf("SeedBootstrapAdminFromEnv: %v", err)
	}
	sec, err := st.clientset.CoreV1().Secrets(testBootstrapNS).Get(context.Background(), testBootstrapSecret, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if _, ok := sec.Data["admin.mustChangePassword"]; ok {
		t.Error("the operator picked the password, but the mark is still in the Secret")
	}
	if st.MustChangePassword("admin") {
		t.Error("the operator picked the password, but the mark is still in memory")
	}
}

func TestLO24_LocalModeFirstAdmin_NoMark(t *testing.T) {
	// Local mode reads the same password from the file on every start, so a
	// change would not last. No mark.
	t.Setenv(EnvInitialAdminFile, filepath.Join(t.TempDir(), "initial-admin.json"))
	st := newLocalStore(t)
	if _, err := st.EnsureInitialAdmin(context.Background()); err != nil {
		t.Fatalf("EnsureInitialAdmin: %v", err)
	}
	if st.MustChangePassword("admin") {
		t.Error("the local-mode first admin got the mark")
	}
	if _, err := os.Stat(os.Getenv(EnvInitialAdminFile)); err != nil {
		t.Fatalf("no file written: %v", err)
	}
}

func TestLO24_LocalMode_CreateResetChange(t *testing.T) {
	st := newLocalStore(t)
	hash, _ := bcrypt.GenerateFromPassword([]byte("root-password-12"), bcrypt.MinCost)
	st.users["root"] = &UserAccount{Username: "root", Enabled: true, Role: "admin"}
	st.passHash["root"] = string(hash)

	temp, err := st.CreateUser("erin", "viewer")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if !st.MustChangePassword("erin") {
		t.Error("a new user in local mode has no mark")
	}
	if err := st.UpdatePassword("erin", temp, "erin-own-password"); err != nil {
		t.Fatalf("UpdatePassword: %v", err)
	}
	if st.MustChangePassword("erin") {
		t.Error("the mark stayed after the user picked a password")
	}
	if _, err := st.ResetPassword("erin"); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}
	if !st.MustChangePassword("erin") {
		t.Error("a reset in local mode did not put the mark back")
	}
	if err := st.DeleteUser("erin"); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
	if st.MustChangePassword("erin") {
		t.Error("the mark stayed after the user was deleted")
	}
}

func TestLO24_DemoUsers_NoMark(t *testing.T) {
	st := newLocalStore(t)
	if err := st.AddUser("demo", "demo", "admin"); err != nil {
		t.Fatalf("AddUser: %v", err)
	}
	if st.MustChangePassword("demo") {
		t.Error("a demo user got the mark")
	}
}

// putSecretKey writes key=val straight into the fake's Secret, the way
// another writer would, and moves the resourceVersion on.
func putSecretKey(t *testing.T, srv *rvServer, key, val string) {
	t.Helper()
	gvr := corev1.SchemeGroupVersion.WithResource("secrets")
	obj, err := srv.cs.Tracker().Get(gvr, rvNS, rvSecret)
	if err != nil {
		t.Fatalf("putSecretKey get: %v", err)
	}
	sec := obj.(*corev1.Secret)
	n, _ := strconv.Atoi(sec.ResourceVersion)
	sec.ResourceVersion = strconv.Itoa(n + 1)
	if sec.Data == nil {
		sec.Data = map[string][]byte{}
	}
	sec.Data[key] = []byte(val)
	if err := srv.cs.Tracker().Update(gvr, sec, rvNS); err != nil {
		t.Fatalf("putSecretKey update: %v", err)
	}
}

func keysOf(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
