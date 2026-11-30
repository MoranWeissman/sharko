package auth

// auth7_first_mark_save_test.go — AUTH-7 (same as BLIND-3). At the first
// start Sharko prints the chart-made first password, takes it out of the
// auth Secret and saves the "must pick a new password" mark, in one write.
// That write was tried once. When it failed (a conflict, or any error), the
// mark was only in memory, and the first login reloads the Secret, so the
// mark was gone and the admin was never asked for a new password.

import (
	"errors"
	"testing"

	"golang.org/x/crypto/bcrypt"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const auth7FirstPassword = "chart-made-first-pw"

func auth7Server(t *testing.T) (*rvServer, *Store) {
	t.Helper()
	t.Setenv(EnvBootstrapAdminPassword, "")
	t.Setenv(EnvWriteInitialAdminSecret, "false")
	hash, err := bcrypt.GenerateFromPassword([]byte(auth7FirstPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	srv := newRVServer(t, "admin:\n  enabled: true\n  role: admin\n", map[string][]byte{
		"admin.password":        hash,
		"admin.initialPassword": []byte(auth7FirstPassword),
	})
	st := srv.store()
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	return srv, st
}

func TestAUTH7_MarkSaveRetriesOnAConflict(t *testing.T) {
	srv, st := auth7Server(t)
	srv.failCall("update", "secrets", 1, apierrors.NewConflict(
		schema.GroupResource{Resource: "secrets"}, rvSecret, errors.New("moved on")))

	st.MaybeLogBootstrapCredential()

	data := srv.secretData(t)
	if !markIn(data, "admin") {
		t.Errorf("one conflict lost the mark: the Secret has %v", keysOf(data))
	}
	if _, ok := data["admin.initialPassword"]; ok {
		t.Error("one conflict left the first password in the Secret")
	}
	// The first login reloads the Secret; the mark must still be there.
	if !st.ValidateCredentials("admin", auth7FirstPassword) {
		t.Fatal("the first password does not work")
	}
	if !st.MustChangePassword("admin") {
		t.Error("the first login wiped the mark after a conflict on the first start")
	}
}

func TestAUTH7_MarkSurvivesTheFirstLoginWhenTheWriteKeepsFailing(t *testing.T) {
	srv, st := auth7Server(t)
	forbidden := apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, rvSecret, errors.New("no"))
	for n := 1; n <= 10; n++ {
		srv.failCall("update", "secrets", n, forbidden)
	}

	st.MaybeLogBootstrapCredential()
	if !st.MustChangePassword("admin") {
		t.Fatal("no mark in memory after the first start")
	}

	if !st.ValidateCredentials("admin", auth7FirstPassword) {
		t.Fatal("the first password does not work")
	}
	if !st.MustChangePassword("admin") {
		t.Error("the first login wiped the mark: the write failed, and the Secret read back has no mark")
	}

	// A restart reads the same Secret: still marked.
	fresh := srv.store()
	if err := fresh.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !fresh.MustChangePassword("admin") {
		t.Error("after a restart the admin is no longer asked for a new password")
	}
}

func TestAUTH7_OwnPasswordChangeEndsTheMarkFromTheFirstPassword(t *testing.T) {
	// The other half of the pair: the first password left in the Secret
	// counts as the mark only until the admin picks their own password.
	srv, st := auth7Server(t)
	forbidden := apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, rvSecret, errors.New("no"))
	// Only the first-start write fails; the admin's own change goes through.
	srv.failCall("update", "secrets", 1, forbidden)
	st.MaybeLogBootstrapCredential()
	if !markIn(srv.secretData(t), "admin") && !st.MustChangePassword("admin") {
		t.Fatal("no mark at all after the first start")
	}

	if err := st.UpdatePassword("admin", auth7FirstPassword, "my-own-new-password-123"); err != nil {
		t.Fatalf("UpdatePassword: %v", err)
	}
	if !st.ValidateCredentials("admin", "my-own-new-password-123") {
		t.Fatal("the new password does not work")
	}
	if st.MustChangePassword("admin") {
		t.Error("the admin picked their own password and is still asked for a new one")
	}
	if _, ok := srv.secretData(t)["admin.initialPassword"]; ok {
		t.Error("the first password is still in the Secret after the admin's own change")
	}
}
