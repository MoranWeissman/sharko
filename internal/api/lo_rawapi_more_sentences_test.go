package api

// LO raw API answers, the last three sentences: the credentials provider's
// status, the ArgoCD resource-exclusions check, and unlocking a saved
// personal Git token. Each one used to carry the failed call's own text.
// These tests drive the real handler with a realistic outside error, pin the
// whole new sentence, and ban the old wording and the other side's words.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/providers"
)

// ── the credentials provider's status ──────────────────────────────────

// lorawSickProvider is a credentials provider whose health check fails with
// the secrets store's own words.
type lorawSickProvider struct {
	recordingCredProvider
	err error
}

func (p *lorawSickProvider) HealthCheck(context.Context) error { return p.err }

var _ providers.ClusterCredentialsProvider = (*lorawSickProvider)(nil)

func TestLORawAPI_Providers_HealthCheckFailed_SaysStep(t *testing.T) {
	if ProviderHealthCheckFailedSentence != "Sharko could not reach the credentials provider. The server log has more detail." {
		t.Fatalf("the sentence itself changed: %q", ProviderHealthCheckFailedSentence)
	}
	srv := newIsolatedTestServer(t)
	srv.publishProviders(&lorawSickProvider{err: errors.New("operation error Secrets Manager: ListSecrets, https response error " +
		"StatusCode: 400, RequestID: 1f2e, api error AccessDeniedException: " + lorawWords + " https://" + lorawAddress)}, nil, nil)

	w := getJSON(t, srv, http.MethodGet, "/api/v1/providers", "admin")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var body struct {
		Configured map[string]interface{} `json:"configured_provider"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("answer is not JSON: %v\n%s", err, w.Body.String())
	}
	if body.Configured["status"] != "error" {
		t.Fatalf("status field %v: %s", body.Configured["status"], w.Body.String())
	}
	if got := body.Configured["error"]; got != ProviderHealthCheckFailedSentence {
		t.Fatalf("error:\n got %q\nwant %q", got, ProviderHealthCheckFailedSentence)
	}
	lorawNoRaw(t, w.Body.String(), "AccessDenied", "Secrets Manager", "RequestID", "StatusCode")
}

// ── the ArgoCD resource-exclusions check ───────────────────────────────

func lorawResourceExclusions(t *testing.T, client func() (kubernetes.Interface, error)) string {
	t.Helper()
	old := resourceExclusionsClient
	resourceExclusionsClient = client
	t.Cleanup(func() { resourceExclusionsClient = old })
	t.Setenv("ARGOCD_NAMESPACE", "")

	w := getJSON(t, newIsolatedTestServer(t), http.MethodGet, "/api/v1/argocd/resource-exclusions", "admin")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("answer is not JSON: %v\n%s", err, w.Body.String())
	}
	if body["configured"] != false {
		t.Fatalf("configured %v: %s", body["configured"], w.Body.String())
	}
	lorawNoRaw(t, w.Body.String())
	detail, _ := body["detail"].(string)
	return detail
}

func TestLORawAPI_ResourceExclusions_ClientFailed_SaysStep(t *testing.T) {
	want := "could not create Kubernetes client. The server log has more detail."
	if ResourceExclusionsClientFailedDetail != want {
		t.Fatalf("the sentence itself changed: %q", ResourceExclusionsClientFailedDetail)
	}
	got := lorawResourceExclusions(t, func() (kubernetes.Interface, error) {
		return nil, errors.New("unable to load in-cluster configuration: " + lorawWords + " open /var/run/secrets/kubernetes.io/serviceaccount/token")
	})
	if got != want {
		t.Fatalf("detail:\n got %q\nwant %q", got, want)
	}
	for _, b := range []string{"could not create Kubernetes client:", "serviceaccount", "in-cluster configuration"} {
		if strings.Contains(got, b) {
			t.Errorf("the detail still carries %q: %q", b, got)
		}
	}
}

func TestLORawAPI_ResourceExclusions_ReadRefused_SaysKind(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("get", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "configmaps"}, "argocd-cm",
			errors.New(lorawWords+` User "system:serviceaccount:sharko:sharko" cannot get resource`))
	})
	got := lorawResourceExclusions(t, func() (kubernetes.Interface, error) { return client, nil })
	want := "could not read argocd-cm in namespace argocd. Kubernetes did not let Sharko do this. " +
		"Check what Sharko's service account is allowed to do in its namespace."
	if got != want {
		t.Fatalf("detail:\n got %q\nwant %q", got, want)
	}
	if want != "could not read argocd-cm in namespace argocd. "+orchestrator.KubernetesNotAllowedReason {
		t.Fatalf("the reason itself changed: %q", orchestrator.KubernetesNotAllowedReason)
	}
	for _, b := range []string{"forbidden", "system:serviceaccount", `configmaps "argocd-cm"`, "cannot get resource"} {
		if strings.Contains(got, b) {
			t.Errorf("the detail still carries %q: %q", b, got)
		}
	}
}

// ── unlocking a saved personal Git token ───────────────────────────────

// The token was saved under one encryption key and the server now runs with
// another: decrypting it fails inside Go's cipher package.
func TestLORawAPI_PersonalToken_WrongKey_SaysWhatToDo(t *testing.T) {
	want := "Sharko could not unlock your saved personal Git token with this server's encryption key. " +
		"The key may have changed since you saved it. Save the token again."
	if PersonalTokenUnlockFailedSentence != want {
		t.Fatalf("the sentence itself changed: %q", PersonalTokenUnlockFailedSentence)
	}

	srv := newTestServer()
	saved := "0123456789abcdef0123456789abcdef"
	if err := srv.authStore.AddUser("alice", "correct-horse-battery-staple", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := srv.authStore.SetUserGitHubToken("alice", lorawSecret, saved); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.authStore.GetUserGitHubToken("alice", "fedcba9876543210fedcba9876543210"); err == nil {
		t.Fatal("the token unlocked with another key; this test proves nothing")
	}
	t.Setenv("SHARKO_ENCRYPTION_KEY", "fedcba9876543210fedcba9876543210")

	req := httptest.NewRequest(http.MethodPost, "/api/v1/users/me/github-token/test", nil)
	req.Header.Set("X-Sharko-User", "alice")
	req.Header.Set("X-Sharko-Role", "admin")
	w := httptest.NewRecorder()
	srv.handleTestMyGitHubToken(w, req)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if got := lorawErrorField(t, w); got != want {
		t.Fatalf("error:\n got %q\nwant %q", got, want)
	}
	lorawNoRaw(t, w.Body.String(), "decryption failed", "cipher", "authentication failed")
}
