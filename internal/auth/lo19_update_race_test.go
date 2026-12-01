package auth

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Leftover LO-19: a disable and a role change at the same instant. Each used
// to read the old user, and the one that wrote last undid the other. This
// forces the worst order: the disable has read the user and is paused before
// its write while the role change runs.
func TestLO19_DisableAndRoleChangeAtTheSameTimeKeepBoth(t *testing.T) {
	s := walkCStore(t) // alice: enabled operator

	paused := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	s.afterUserFieldsRead = func() {
		// Only the first change (the disable) is paused.
		if calls.Add(1) == 1 {
			close(paused)
			<-release
		}
	}

	off := false
	var wg sync.WaitGroup
	var errDisable, errRole error
	wg.Add(1)
	go func() {
		defer wg.Done()
		errDisable = s.UpdateUserFields("alice", &off, "")
	}()
	<-paused

	roleDone := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		errRole = s.UpdateUserFields("alice", nil, "admin")
		close(roleDone)
	}()
	// Give the role change every chance to run while the disable is paused.
	select {
	case <-roleDone:
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	wg.Wait()

	if errDisable != nil || errRole != nil {
		t.Fatalf("errors: disable %v, role %v", errDisable, errRole)
	}
	u := s.GetUser("alice")
	if u.Enabled || u.Role != "admin" {
		t.Fatalf("after a disable and a role change at once: enabled=%t role=%q, want enabled=false role=admin", u.Enabled, u.Role)
	}
}

// In Kubernetes the left-out parts come from the saved ConfigMap entry read
// inside the write, not from the copy in memory, which can be behind.
func TestLO19_K8sLeftOutPartsComeFromTheSavedEntry(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.CreateUser("bob", "operator"); err != nil {
		t.Fatal(err)
	}
	// Another write switched bob off a moment ago; memory has not caught up.
	cms := s.clientset.CoreV1().ConfigMaps("default")
	cm, err := cms.Get(context.Background(), "sharko-auth-users", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cm.Data["accounts"] = "bob:\n  enabled: false\n  role: operator\n"
	if _, err := cms.Update(context.Background(), cm, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if u := s.GetUser("bob"); !u.Enabled {
		t.Fatal("test setup: memory should still say enabled")
	}

	if err := s.UpdateUserFields("bob", nil, "viewer"); err != nil {
		t.Fatal(err)
	}
	cm, _ = cms.Get(context.Background(), "sharko-auth-users", metav1.GetOptions{})
	entry, ok := accountsEntry(cm.Data["accounts"], "bob")
	if !ok || entry.Enabled || entry.Role != "viewer" {
		t.Fatalf("saved entry = %+v (found %t), want enabled=false role=viewer", entry, ok)
	}
	if u := s.GetUser("bob"); u.Enabled || u.Role != "viewer" {
		t.Errorf("memory = %+v, want enabled=false role=viewer", u)
	}

	// A user deleted from the ConfigMap is not written back by a change.
	cm.Data["accounts"] = ""
	if _, err := cms.Update(context.Background(), cm, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateUserFields("bob", nil, "admin"); !IsNotFoundError(err) {
		t.Errorf("change of a user that is gone: got %v, want not found", err)
	}
	cm, _ = cms.Get(context.Background(), "sharko-auth-users", metav1.GetOptions{})
	if _, ok := accountsEntry(cm.Data["accounts"], "bob"); ok {
		t.Error("the change wrote a deleted user back")
	}
}
