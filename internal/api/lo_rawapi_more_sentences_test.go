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
	"fmt"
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
	return lorawResourceExclusionsIn(t, "", client)
}

// lorawResourceExclusionsIn is lorawResourceExclusions with ArgoCD in the
// namespace argoNS ("" means the default, argocd).
func lorawResourceExclusionsIn(t *testing.T, argoNS string, client func() (kubernetes.Interface, error)) string {
	t.Helper()
	old := resourceExclusionsClient
	resourceExclusionsClient = client
	t.Cleanup(func() { resourceExclusionsClient = old })
	t.Setenv("ARGOCD_NAMESPACE", argoNS)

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
	// ArgoCD runs in its own namespace, not Sharko's. The hint must point
	// there (MF review 2, finding 6): the general Kubernetes hint said "in
	// its namespace", which is Sharko's.
	got := lorawResourceExclusionsIn(t, "argo-x", func() (kubernetes.Interface, error) { return client, nil })
	want := "could not read argocd-cm in namespace argo-x. Kubernetes did not let Sharko read it. " +
		"Check that Sharko's service account is allowed to read ConfigMaps in the argo-x namespace."
	if got != want {
		t.Fatalf("detail:\n got %q\nwant %q", got, want)
	}
	if want != fmt.Sprintf(ResourceExclusionsReadNotAllowedFmt, "argo-x", "argo-x") {
		t.Fatalf("the sentence itself changed: %q", ResourceExclusionsReadNotAllowedFmt)
	}
	for _, b := range []string{"forbidden", "system:serviceaccount", `configmaps "argocd-cm"`, "cannot get resource", "in its namespace", orchestrator.KubernetesNotAllowedReason} {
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

// A 401 from Kubernetes gets the same sentence as a 403 (MF review 2,
// finding 6), and a read that failed another way keeps the general reason.
func TestMFReview2_ResourceExclusions_Unauthorized_PointsAtArgoCDNamespace(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("get", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewUnauthorized(lorawWords + " token expired")
	})
	got := lorawResourceExclusionsIn(t, "argo-x", func() (kubernetes.Interface, error) { return client, nil })
	if want := fmt.Sprintf(ResourceExclusionsReadNotAllowedFmt, "argo-x", "argo-x"); got != want {
		t.Fatalf("detail:\n got %q\nwant %q", got, want)
	}

	other := fake.NewSimpleClientset()
	other.PrependReactor("get", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewTimeoutError(lorawWords, 1)
	})
	got = lorawResourceExclusionsIn(t, "argo-x", func() (kubernetes.Interface, error) { return other, nil })
	if want := "could not read argocd-cm in namespace argo-x. " + orchestrator.KubernetesTimeoutReason; got != want {
		t.Fatalf("detail:\n got %q\nwant %q", got, want)
	}
}
