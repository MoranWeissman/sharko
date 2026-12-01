package api

// lo24_initial_secret_delete_test.go — leftover LO-24, the Secret part, end
// to end through the router. The first admin picks a new password, and the
// Secret with the old generated password goes. A refused delete is logged and
// recorded, and the password change still answers 200.

import (
	"context"
	"net/http"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/auth"
)

const lo24SecretNS = "sharko"

// lo24FirstStartServer starts a server whose auth store lives in a fake
// cluster with no users, so the first start makes the admin and the Secret,
// the way a real install does.
func lo24FirstStartServer(t *testing.T) (*Server, http.Handler, *fake.Clientset, string) {
	t.Helper()
	t.Setenv(auth.EnvBootstrapAdminPassword, "")
	t.Setenv(auth.EnvWriteInitialAdminSecret, "")
	srv := newTestServer()
	cs := fake.NewSimpleClientset()
	srv.authStore.SetClientForTest(cs, lo24SecretNS, "sharko")
	if created, err := srv.authStore.EnsureInitialAdmin(context.Background()); err != nil || !created {
		t.Fatalf("EnsureInitialAdmin: created=%v err=%v", created, err)
	}
	sec, err := cs.CoreV1().Secrets(lo24SecretNS).Get(context.Background(), auth.InitialAdminSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("the first start did not write %s: %v", auth.InitialAdminSecretName, err)
	}
	return srv, NewRouter(srv, nil), cs, string(sec.Data["password"])
}

func lo24SecretThere(t *testing.T, cs *fake.Clientset) bool {
	t.Helper()
	_, err := cs.CoreV1().Secrets(lo24SecretNS).Get(context.Background(), auth.InitialAdminSecretName, metav1.GetOptions{})
	if err == nil {
		return true
	}
	if !apierrors.IsNotFound(err) {
		t.Fatalf("reading %s: %v", auth.InitialAdminSecretName, err)
	}
	return false
}

func lo24SecretRows(srv *Server) []audit.Entry {
	var rows []audit.Entry
	for _, e := range srv.auditLog.List(200) {
		if e.Event == eventInitialAdminSecretDeleted || e.Event == eventInitialAdminSecretDeleteFailed {
			rows = append(rows, e)
		}
	}
	return rows
}

func lo24ChangeFirstPassword(t *testing.T, h http.Handler, first string) {
	t.Helper()
	token, mustChange := lo24Login(t, h, "admin", first)
	if !mustChange {
		t.Fatal("the first admin was not asked to pick a new password")
	}
	rw := walkCCall(t, h, token, http.MethodPost, "/api/v1/auth/update-password",
		map[string]string{"current_password": first, "new_password": "my-own-new-password"})
	if rw.Code != http.StatusOK {
		t.Fatalf("update-password: %d %s, want 200", rw.Code, rw.Body.String())
	}
}

func TestLO24_FirstPasswordChangeDeletesSharkosSecret(t *testing.T) {
	srv, h, cs, first := lo24FirstStartServer(t)
	lo24ChangeFirstPassword(t, h, first)

	if lo24SecretThere(t, cs) {
		t.Fatal("the Secret with the old first password is still there after the change")
	}
	rows := lo24SecretRows(srv)
	if len(rows) != 1 {
		t.Fatalf("audit rows for the Secret = %d, want 1: %+v", len(rows), rows)
	}
	r := rows[0]
	if r.Event != "initial_admin_secret_deleted" || r.Result != "success" || r.User != "sharko" ||
		r.Action != "delete" || r.Resource != "secret:sharko-initial-admin-secret" ||
		r.Detail != "after admin picked a new password" {
		t.Errorf("audit row = %+v", r)
	}
}

func TestLO24_ARefusedSecretDeleteDoesNotFailTheChange(t *testing.T) {
	srv, h, cs, first := lo24FirstStartServer(t)
	cs.PrependReactor("delete", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, auth.InitialAdminSecretName, nil)
	})
	lo24ChangeFirstPassword(t, h, first)

	if !lo24SecretThere(t, cs) {
		t.Fatal("the refused delete still removed the Secret")
	}
	// The new password works: log in again with it.
	if _, mustChange := lo24Login(t, h, "admin", "my-own-new-password"); mustChange {
		t.Error("after the change the admin is still asked for a new password")
	}
	rows := lo24SecretRows(srv)
	if len(rows) != 1 {
		t.Fatalf("audit rows for the Secret = %d, want 1: %+v", len(rows), rows)
	}
	r := rows[0]
	if r.Event != "initial_admin_secret_delete_failed" || r.Result != "failure" || r.Level != "warn" ||
		r.Reason != audit.ReasonPermission {
		t.Errorf("audit row = %+v, want a failure with the permission reason", r)
	}
}

func TestLO24_AnInstallersSecretWithThatNameStays(t *testing.T) {
	srv, h, cs, first := lo24FirstStartServer(t)
	// Swap Sharko's Secret for one the installer made by hand.
	if err := cs.CoreV1().Secrets(lo24SecretNS).Delete(context.Background(), auth.InitialAdminSecretName, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.CoreV1().Secrets(lo24SecretNS).Create(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: auth.InitialAdminSecretName, Namespace: lo24SecretNS},
		Data:       map[string][]byte{"username": []byte("admin"), "password": []byte("the-installers-own")},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	lo24ChangeFirstPassword(t, h, first)

	if !lo24SecretThere(t, cs) {
		t.Fatal("the installer's own Secret was deleted")
	}
	if rows := lo24SecretRows(srv); len(rows) != 0 {
		t.Errorf("an audit row was written although nothing was deleted: %+v", rows)
	}
}
