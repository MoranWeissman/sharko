package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

// LO-101: Settings now has a field for the default AWS role. That field must
// be able to clear a saved role, so the server reads a role_arn that is SENT
// (even an empty one) as the new value, and keeps the saved role only when the
// request leaves the key out (older clients, other screens).

func lo101Env(t *testing.T) {
	t.Helper()
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_CONFIG_FILE", "/dev/null")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/dev/null")
	t.Setenv("AWS_REGION", "eu-west-1")
	t.Setenv("AWS_PROFILE", "")
}

func TestUpdateConnection_EmptyRoleARNClearsTheSavedRole_LO101(t *testing.T) {
	lo101Env(t)
	srv := newIsolatedTestServer(t)
	argoStub := startArgocdStub(t, nil)
	seedActiveConnectionWithArgo(t, srv, argoStub.URL)
	router := NewRouter(srv, nil)

	const role = "arn:aws:iam::111122223333:role/sharko-eks"
	putConnectionWith(t, router, argoStub.URL, map[string]interface{}{
		"provider": map[string]interface{}{"type": "aws-sm", "region": "eu-west-1", "role_arn": role},
	})
	conn, err := srv.connSvc.GetConnection("patch-handler-test")
	if err != nil || conn == nil || conn.Provider == nil || conn.Provider.RoleARN != role {
		t.Fatalf("setup: the role should be saved, got %+v (err %v)", conn, err)
	}

	// The key left out: the saved role stays.
	putConnectionWith(t, router, argoStub.URL, map[string]interface{}{
		"provider": map[string]interface{}{"type": "aws-sm", "region": "eu-west-1"},
	})
	conn, _ = srv.connSvc.GetConnection("patch-handler-test")
	if conn.Provider == nil || conn.Provider.RoleARN != role {
		t.Fatalf("a save that leaves role_arn out must keep the saved role, got %+v", conn.Provider)
	}

	// The key sent empty: the role is cleared.
	putConnectionWith(t, router, argoStub.URL, map[string]interface{}{
		"provider": map[string]interface{}{"type": "aws-sm", "region": "eu-west-1", "role_arn": ""},
	})
	conn, _ = srv.connSvc.GetConnection("patch-handler-test")
	if conn.Provider == nil {
		t.Fatalf("clearing the role must not clear the backend")
	}
	if conn.Provider.RoleARN != "" {
		t.Errorf("an empty role_arn that is sent must clear the saved role, still %q", conn.Provider.RoleARN)
	}
	if conn.Provider.Region != "eu-west-1" {
		t.Errorf("the region must stay, got %q", conn.Provider.Region)
	}
}

// A role that is not an AWS role ARN would only fail much later, when Sharko
// first makes a token for a cluster. Say so when it is saved.
func TestUpdateConnection_RefusesARoleThatIsNotARoleARN_LO101(t *testing.T) {
	lo101Env(t)
	srv := newIsolatedTestServer(t)
	argoStub := startArgocdStub(t, nil)
	seedActiveConnectionWithArgo(t, srv, argoStub.URL)
	router := NewRouter(srv, nil)

	for _, bad := range []string{"sharko-eks", "arn:aws:iam::111122223333:user/sharko", "arn:aws:iam::1234:role/x", " arn:aws:iam::111122223333:role/x"} {
		payload := map[string]interface{}{
			"git": map[string]interface{}{"provider": "github", "owner": "sharko-test", "repo": "sharko-addons"},
			"argocd": map[string]interface{}{
				"server_url": argoStub.URL,
				"token":      "stub-token-not-validated-by-httptest",
				"insecure":   true,
			},
			"provider": map[string]interface{}{"type": "aws-sm", "region": "eu-west-1", "role_arn": bad},
		}
		body, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPut, "/api/v1/connections/patch-handler-test", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("role %q: status = %d, want 400 (body=%s)", bad, w.Code, w.Body.String())
			continue
		}
		var resp map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		want := "The default AWS role must be the role's full ARN, like arn:aws:iam::111122223333:role/sharko. Sharko got " + strconv.Quote(bad) + "."
		if resp["error"] != want {
			t.Errorf("role %q: error =\n  %q\nwant\n  %q", bad, resp["error"], want)
		}
	}

	// A real role ARN, also in another AWS partition, is saved.
	for _, good := range []string{"arn:aws:iam::111122223333:role/sharko", "arn:aws-us-gov:iam::111122223333:role/path/sharko"} {
		putConnectionWith(t, router, argoStub.URL, map[string]interface{}{
			"provider": map[string]interface{}{"type": "aws-sm", "region": "eu-west-1", "role_arn": good},
		})
	}
}
