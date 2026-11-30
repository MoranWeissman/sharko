package api

// docs2_upgraded_admin_test.go — DOCS-2 through the server start. An install
// upgraded from 4.0.x has the admin's generated password in
// sharko-initial-admin-secret and no "must pick a new password" mark, because
// 4.0.x saved none. The start (Server.EnsureInitialAdmin, which serve.go
// calls) must put the mark on, so the next login asks for a new password.

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/MoranWeissman/sharko/internal/auth"
)

func TestDOCS2_StartAsksAnUpgradedAdminForANewPassword(t *testing.T) {
	_, _, cs, first := lo24FirstStartServer(t)

	// Make it look like 4.0.x: take the mark out of the auth Secret.
	ctx := context.Background()
	sec, err := cs.CoreV1().Secrets(lo24SecretNS).Get(ctx, "sharko", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	delete(sec.Data, auth.MustChangePasswordKey("admin"))
	if _, err := cs.CoreV1().Secrets(lo24SecretNS).Update(ctx, sec, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}

	// The upgrade: a new server on the same cluster, started the way
	// serve.go starts it.
	srv := newTestServer()
	srv.authStore.SetClientForTest(cs, lo24SecretNS, "sharko")
	if err := srv.EnsureInitialAdmin(ctx); err != nil {
		t.Fatalf("EnsureInitialAdmin: %v", err)
	}
	h := NewRouter(srv, nil)

	if _, mustChange := lo24Login(t, h, "admin", first); !mustChange {
		t.Error("an admin upgraded from 4.0.x, still on the generated password, was not asked for a new one")
	}
}
