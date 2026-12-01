package orchestrator

// MF-REVIEW2 1/17. When ArgoCD holds two connections with the same cluster
// name, Sharko will not guess which one is meant. Before, every answer that
// read the connection said only "could not read the cluster's ArgoCD
// connection", so the person never learned the one thing that fixes it:
// rename one of them. Now the answer says so, picked by the error's type.
// It names the count and the cluster, never the Secrets (an ArgoCD-made
// Secret name carries the server address).

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/argosecrets"
)

const wantAmbiguousProd = "ArgoCD has 2 connections called \"prod\", so Sharko will not guess which one you mean. Rename the cluster in one of them (the name field inside the ArgoCD cluster Secret), then try again."

func ambiguousProdErr() error {
	return fmt.Errorf("getting secret %q in namespace %q: %w", "prod", "argocd",
		&argosecrets.AmbiguousClusterSecretError{Cluster: "prod", Namespace: "argocd", Secrets: []string{"cluster-10.0.0.7-1", "cluster-10.0.0.8-2"}})
}

func assertNoSecretNames(t *testing.T, got string) {
	t.Helper()
	for _, banned := range []string{"10.0.0.7", "10.0.0.8", "cluster-10", "namespace \"argocd\"", ConnectionReadFailedError, ConnectionWriteFailedError} {
		if strings.Contains(got, banned) {
			t.Errorf("the answer carries %q: %q", banned, got)
		}
	}
}

func TestConnectionAmbiguous_EverySentencePickerSaysRename(t *testing.T) {
	if got := ConnectionAmbiguousError("prod", 2); got != wantAmbiguousProd {
		t.Fatalf("sentence:\n got %q\nwant %q", got, wantAmbiguousProd)
	}
	err := ambiguousProdErr()
	for name, got := range map[string]string{
		"connectionReadError":          connectionReadError(err),
		"connectionReadError (marked)": connectionReadError(&connectionReadFailed{err: err}),
		"connectionWriteError":         connectionWriteError(err),
		"adoptCheckError":              adoptCheckError(&connectionReadFailed{err: err}),
		"ConnectionReadErrorSentence":  ConnectionReadErrorSentence(err),
	} {
		if got != wantAmbiguousProd {
			t.Errorf("%s:\n got %q\nwant %q", name, got, wantAmbiguousProd)
		}
		assertNoSecretNames(t, got)
	}
}

// The v4 adopt check reads the connection first; two connections with the
// same name stop that cluster with the rename advice.
func TestAdoptV4_TwoConnectionsSameName_SaysRename(t *testing.T) {
	asm := newMockArgoSecretManager()
	asm.secretDetailErr = ambiguousProdErr()
	orch := New(nil, defaultCreds(), newMockArgocd(), newMockGitProvider(), defaultGitOps(), defaultPaths(), nil)
	orch.SetArgoSecretManager(asm, "")

	cr := orch.adoptSingleClusterV4(context.Background(), "prod", "https://prod.example.invalid", AdoptClustersRequest{})
	if cr.Status != "failed" || cr.Error != wantAmbiguousProd {
		t.Fatalf("status %q, error:\n got %q\nwant %q", cr.Status, cr.Error, wantAmbiguousProd)
	}
	if len(cr.Blockers) != 1 || cr.Blockers[0].Message != wantAmbiguousProd {
		t.Errorf("blockers = %+v", cr.Blockers)
	}
	assertNoSecretNames(t, cr.Error)
}

// Registering over a same-name connection reads who owns it first.
func TestOwnershipRead_TwoConnectionsSameName_SaysRename(t *testing.T) {
	asm := newMockArgoSecretManager()
	asm.secretDetailErr = ambiguousProdErr()
	o := New(nil, defaultCreds(), newMockArgocd(), newMockGitProvider(), defaultGitOps(), defaultPaths(), nil)
	o.SetArgoSecretManager(asm, "")

	err := o.refuseWhenSecretOwnedByAnotherTool(context.Background(), "prod")
	got, ok := OwnWords(err)
	if want := ConnectionOwnerUnreadableError("prod", wantAmbiguousProd); !ok || got != want {
		t.Fatalf("answer:\n got %q\nwant %q", got, want)
	}
	assertNoSecretNames(t, got)
}
