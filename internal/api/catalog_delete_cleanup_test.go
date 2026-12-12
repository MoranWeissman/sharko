package api

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

// F10: removing an add-on from the catalog first asks the secrets engine to
// take away the Secrets it delivered for that add-on, before the removal is
// committed — and never lets a failure there block the removal.

type cleanerStub struct {
	SecretReconciler
	calls       []string
	prsAtCall   int
	err         error
	gitPRsCount func() int
}

func (c *cleanerStub) CleanUpSwitchedOffAddon(_ context.Context, addon string) error {
	c.calls = append(c.calls, addon)
	c.prsAtCall = c.gitPRsCount()
	return c.err
}

func TestDeleteFromCatalog_CleansUpSecretsBeforeCommit(t *testing.T) {
	srv, git := mfr2DeleteServer(t)
	stub := &cleanerStub{gitPRsCount: func() int { return len(git.prs) }}
	srv.SetSecretReconciler(stub)

	code, _, raw := mfr2Delete(t, srv, `{"yes":true}`)
	if code != http.StatusOK {
		t.Fatalf("status = %d: %s", code, raw)
	}
	if len(stub.calls) != 1 || stub.calls[0] != "keda" {
		t.Fatalf("clean-up calls = %v, want [keda]", stub.calls)
	}
	if stub.prsAtCall != 0 {
		t.Errorf("clean-up ran after the pull request was opened (%d PRs)", stub.prsAtCall)
	}
	if len(git.prs) != 1 {
		t.Errorf("removal PRs = %d, want 1", len(git.prs))
	}
}

func TestDeleteFromCatalog_CleanupFailureNeverBlocksRemoval(t *testing.T) {
	srv, git := mfr2DeleteServer(t)
	srv.SetSecretReconciler(&cleanerStub{err: errors.New("cluster spoke-1 could not be reached"), gitPRsCount: func() int { return len(git.prs) }})

	code, _, raw := mfr2Delete(t, srv, `{"yes":true}`)
	if code != http.StatusOK || len(git.prs) != 1 {
		t.Fatalf("removal blocked: status %d, PRs %d: %s", code, len(git.prs), raw)
	}
}

func TestDeleteFromCatalog_PreviewAndUnconfirmedNeverCleanUp(t *testing.T) {
	for _, body := range []string{`{"dry_run":true}`, `{}`} {
		srv, git := mfr2DeleteServer(t)
		stub := &cleanerStub{gitPRsCount: func() int { return len(git.prs) }}
		srv.SetSecretReconciler(stub)
		mfr2Delete(t, srv, body)
		if len(stub.calls) != 0 {
			t.Errorf("body %s: clean-up ran (%v) but nothing was removed", body, stub.calls)
		}
	}
}
