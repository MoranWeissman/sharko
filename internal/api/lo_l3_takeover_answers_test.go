package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stesting "k8s.io/client-go/testing"

	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// LO L3, the API side. The take over checks, the drop-labels warning and an
// un-adopt's "detail" carried Kubernetes' or the Git host's own words. Now
// they say what kind of failure it was, in Sharko's own words. Each test
// pins the exact whole sentence and bans the raw words.

const lol3APIRaw = "RAW-K8S-WORDS"

func lol3APIForbidden(resource, name string) error {
	return apierrors.NewForbidden(schema.GroupResource{Resource: resource}, name, errors.New(lol3APIRaw))
}

func lol3APINoRaw(t *testing.T, body string, old ...string) {
	t.Helper()
	for _, banned := range append([]string{lol3APIRaw, "is forbidden"}, old...) {
		if strings.Contains(body, banned) {
			t.Errorf("the answer still carries %q:\n%s", banned, body)
		}
	}
}

// lol3FindingDetails is every finding detail of a take over check answer.
func lol3FindingDetails(t *testing.T, w *httptest.ResponseRecorder) []string {
	t.Helper()
	var body struct {
		Findings []struct {
			Detail string `json:"detail"`
		} `json:"findings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, w.Body.String())
	}
	out := make([]string, 0, len(body.Findings))
	for _, f := range body.Findings {
		out = append(out, f.Detail)
	}
	return out
}

func lol3Has(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestLOL3_TakeoverCheck_ApplicationSetsUnreadable_SaysKind(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, _ := takeoverTestServer(t, gp, []*corev1.Secret{brownfieldSecret("prod-eu", nil, nil)},
		fakeAppSetReader{err: lol3APIForbidden("applicationsets", "")})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodGet, "/api/v1/clusters/prod-eu/takeover/preflight", "operator", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("got %d (body=%s)", w.Code, w.Body.String())
	}
	want := "Sharko could not read the ApplicationSets in the argocd namespace: Kubernetes did not let Sharko read them"
	if details := lol3FindingDetails(t, w); !lol3Has(details, want) {
		t.Fatalf("no finding says %q; got %q", want, details)
	}
	lol3APINoRaw(t, w.Body.String())
}

func TestLOL3_TakeoverCheck_ClusterListNotValid_SaysSo(t *testing.T) {
	gp := newTakeoverFakeGP()
	gp.files[orchestrator.V4ManagedClustersPath] = []byte("clusters: [" + lol3APIRaw + "\n")
	_, router, _ := takeoverTestServer(t, gp, []*corev1.Secret{brownfieldSecret("prod-eu", nil, nil)}, fakeAppSetReader{})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodGet, "/api/v1/clusters/prod-eu/takeover/preflight", "operator", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("got %d (body=%s)", w.Code, w.Body.String())
	}
	want := "Sharko could not read its own list of clusters: managed-clusters.yaml in Git is not a valid list of clusters."
	if details := lol3FindingDetails(t, w); !lol3Has(details, want) {
		t.Fatalf("no finding says %q; got %q", want, details)
	}
	lol3APINoRaw(t, w.Body.String(), "could not make sense of", "yaml:")
}

func TestLOL3_TakeoverCheck_ConnectionUnreadable_SaysKind(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, k8s := takeoverTestServer(t, gp, []*corev1.Secret{brownfieldSecret("prod-eu", nil, nil)}, fakeAppSetReader{})
	refuse := func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, lol3APIForbidden("secrets", "prod-eu")
	}
	k8s.PrependReactor("get", "secrets", refuse)
	k8s.PrependReactor("list", "secrets", refuse)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodGet, "/api/v1/clusters/prod-eu/takeover/preflight", "operator", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503 (body=%s)", w.Code, w.Body.String())
	}
	body := decodeMap(t, w)
	want := "Kubernetes did not let Sharko read the cluster's ArgoCD connection. Check that Sharko is allowed to read Secrets in the ArgoCD namespace."
	if body["error"] != want {
		t.Fatalf("error:\n got %q\nwant %q", body["error"], want)
	}
	lol3APINoRaw(t, w.Body.String(), "getting secret")
}

func TestLOL3_DropLabels_ApplicationSetsUnreadable_SaysKind(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, _ := takeoverTestServer(t, gp, []*corev1.Secret{takenOverSecret()},
		fakeAppSetReader{err: lol3APIForbidden("applicationsets", "")})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover/legacy-labels/drop", "admin",
		DropLegacyLabelsRequest{DryRun: true}))
	if w.Code != http.StatusOK {
		t.Fatalf("got %d (body=%s)", w.Code, w.Body.String())
	}
	var body struct {
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	want := "Sharko could not read the ApplicationSets (Kubernetes did not let Sharko read them), so it cannot tell you whether anything still selects these labels. Check by hand before you go ahead."
	if !lol3Has(body.Warnings, want) {
		t.Fatalf("no warning says %q; got %q", want, body.Warnings)
	}
	lol3APINoRaw(t, w.Body.String())
}

// The un-adopt "detail" names the step and the kind of Git failure, never
// the Git host's own words.
func TestLOL3_Unadopt_GitFails_DetailSaysStepAndKind(t *testing.T) {
	gp := newTakeoverFakeGP()
	gp.files[orchestrator.V4ManagedClustersPath] = []byte("clusters:\n  - name: prod-eu\n")
	_, router, _ := takeoverTestServer(t, failingBranchGP{gp}, []*corev1.Secret{adoptedSecretForUnadopt("prod-eu")}, fakeAppSetReader{})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/unadopt", "admin",
		map[string]interface{}{"yes": true}))
	if w.Code != http.StatusBadGateway {
		t.Fatalf("got %d, want 502 (body=%s)", w.Code, w.Body.String())
	}
	var body unadoptFailedResponse
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`^Sharko could not create the branch (\S+) in Git`).FindStringSubmatch(body.Detail)
	if m == nil {
		t.Fatalf("detail does not name the branch step: %q", body.Detail)
	}
	want := "Sharko could not create the branch " + m[1] + " in Git, so it opened no pull request. The server log has more detail."
	if body.Detail != want {
		t.Fatalf("detail:\n got %q\nwant %q", body.Detail, want)
	}
	if strings.Contains(body.Detail, "git host refused the branch") || strings.Contains(body.Detail, "creating branch") {
		t.Fatalf("the Git host's own words are back: %q", body.Detail)
	}
}
