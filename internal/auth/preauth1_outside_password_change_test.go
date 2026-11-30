package auth

// preauth1_outside_password_change_test.go — PRE-AUTH-1. `sharko reset-admin`
// writes the admin's new password into the auth Secret from outside the
// server, so the server never ended the admin's open logins: someone who had
// the old password and was logged in stayed logged in. The store now tells a
// change it made itself from one made outside it, and calls a hook for the
// outside ones; the server's hook logs that user out everywhere.

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
)

type preauth1Calls struct {
	mu    sync.Mutex
	users []string
}

func (c *preauth1Calls) add(u string) {
	c.mu.Lock()
	c.users = append(c.users, u)
	c.mu.Unlock()
}

func (c *preauth1Calls) list() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.users...)
}

func preauth1Hash(t *testing.T, pw string) []byte {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func preauth1Store(t *testing.T) (*rvServer, *Store, *preauth1Calls) {
	t.Helper()
	t.Setenv(EnvBootstrapAdminPassword, "")
	srv := newRVServer(t,
		"admin:\n  enabled: true\n  role: admin\nbob:\n  enabled: true\n  role: viewer\n",
		map[string][]byte{
			"admin.password": preauth1Hash(t, "admin-old-password-1"),
			"bob.password":   preauth1Hash(t, "bob-old-password-12"),
		})
	st := srv.store()
	calls := &preauth1Calls{}
	st.SetOutsidePasswordChangeHook(calls.add)
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	return srv, st, calls
}

// preauth1WriteOutside writes the Secret the way `sharko reset-admin` does:
// straight to the API, not through this store. A nil value removes the key.
func preauth1WriteOutside(t *testing.T, srv *rvServer, data map[string][]byte) {
	t.Helper()
	gvr := corev1.SchemeGroupVersion.WithResource("secrets")
	obj, err := srv.cs.Tracker().Get(gvr, rvNS, rvSecret)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	sec := obj.(*corev1.Secret).DeepCopy()
	n, _ := strconv.Atoi(sec.ResourceVersion)
	sec.ResourceVersion = strconv.Itoa(n + 1)
	for k, v := range data {
		if v == nil {
			delete(sec.Data, k)
			continue
		}
		sec.Data[k] = v
	}
	if err := srv.cs.Tracker().Update(gvr, sec, rvNS); err != nil {
		t.Fatalf("update: %v", err)
	}
}

func TestPREAUTH1_ResetAdminFromOutsideCallsTheHook(t *testing.T) {
	srv, st, calls := preauth1Store(t)

	preauth1WriteOutside(t, srv, map[string][]byte{
		"admin.password":               preauth1Hash(t, "reset-admin-made-1"),
		MustChangePasswordKey("admin"): []byte("true"),
	})
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := calls.list(); len(got) != 1 || got[0] != "admin" {
		t.Fatalf("after an outside password change the hook got %v, want [admin]", got)
	}

	// The next read sees the same hash: nothing new happened.
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := calls.list(); len(got) != 1 {
		t.Errorf("a second read of the same Secret called the hook again: %v", got)
	}
}

func TestPREAUTH1_OwnChangesDoNotCallTheHook(t *testing.T) {
	_, st, calls := preauth1Store(t)

	if err := st.UpdatePassword("admin", "admin-old-password-1", "admin-new-password-1"); err != nil {
		t.Fatalf("UpdatePassword: %v", err)
	}
	if _, err := st.ResetPassword("bob"); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}
	if _, err := st.CreateUser("carol", "viewer"); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := calls.list(); len(got) != 0 {
		t.Fatalf("changes this server made itself called the hook: %v", got)
	}
}

func TestPREAUTH1_ReloadInTheMiddleOfOwnChangeIsNotOutside(t *testing.T) {
	srv, st, calls := preauth1Store(t)

	// UpdatePassword writes the Secret first and the memory after. A read
	// in between sees the new hash before memory has it. The store has to
	// know that hash is its own BEFORE the write lands.
	var noted string
	srv.beforeUpdate["secrets"] = func(int) {
		st.mu.RLock()
		noted = st.ownHashes["admin"]
		st.mu.RUnlock()
	}
	if err := st.UpdatePassword("admin", "admin-old-password-1", "admin-new-password-1"); err != nil {
		t.Fatalf("UpdatePassword: %v", err)
	}
	if noted == "" || bcrypt.CompareHashAndPassword([]byte(noted), []byte("admin-new-password-1")) != nil {
		t.Fatal("the store did not know its own new hash before the Secret write")
	}
	srv.beforeUpdate["secrets"] = nil

	// The read in that gap: the Secret has the store's own new hash, memory
	// still has the old one.
	own := preauth1Hash(t, "admin-newer-password")
	st.noteOwnHash("admin", string(own))
	preauth1WriteOutside(t, srv, map[string][]byte{"admin.password": own})
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := calls.list(); len(got) != 0 {
		t.Fatalf("a read between the store's own write and its memory update called the hook: %v", got)
	}
}

func TestPREAUTH1_NewOrRemovedUserIsNotAPasswordChange(t *testing.T) {
	srv, st, calls := preauth1Store(t)

	preauth1WriteOutside(t, srv, map[string][]byte{
		"dave.password": preauth1Hash(t, "dave-password-1234"),
		"bob.password":  nil,
	})
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := calls.list(); len(got) != 0 {
		t.Fatalf("a new user or a removed password called the hook: %v", got)
	}
}

func TestPREAUTH1_WatchSeesAnOutsideChangeWithoutALogin(t *testing.T) {
	srv, st, calls := preauth1Store(t)
	ctx, cancel := context.WithCancel(context.Background())
	st.WatchOutsideChanges(ctx, 10*time.Millisecond)

	preauth1WriteOutside(t, srv, map[string][]byte{"admin.password": preauth1Hash(t, "reset-admin-made-1")})
	deadline := time.Now().Add(5 * time.Second)
	for len(calls.list()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := calls.list(); len(got) != 1 || got[0] != "admin" {
		t.Fatalf("the watch did not see the outside change: hook got %v", got)
	}

	// After the context ends, the watch stops reading.
	cancel()
	time.Sleep(50 * time.Millisecond)
	preauth1WriteOutside(t, srv, map[string][]byte{"bob.password": preauth1Hash(t, "reset-bob-outside")})
	time.Sleep(100 * time.Millisecond)
	if got := calls.list(); len(got) != 1 {
		t.Errorf("the watch went on after its context ended: hook got %v", got)
	}
}

func TestPREAUTH1_WatchDoesNothingOutsideKubernetes(t *testing.T) {
	st := &Store{mode: ModeLocal, users: map[string]*UserAccount{}, passHash: map[string]string{}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st.WatchOutsideChanges(ctx, time.Millisecond) // must not panic on a nil client
	time.Sleep(20 * time.Millisecond)
}
