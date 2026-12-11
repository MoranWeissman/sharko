package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/MoranWeissman/sharko/internal/ai"
	"github.com/MoranWeissman/sharko/internal/appsets"
	"github.com/MoranWeissman/sharko/internal/argosecrets"
	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/service"
	"github.com/MoranWeissman/sharko/internal/takeover"
)

// clusters_takeover_test.go — handler-level contract for the four brownfield
// takeover endpoints (v4 Wave 2, Epic 6; added by the Wave 2 review fix lane).
//
// What these pin, in the order the gates actually run:
//
//  1. Role. The two reads are operator+, the two writes are admin-only, and
//     a viewer gets 403 on all four.
//  2. Blocked before acknowledged before yes. A blocking finding 409s no
//     matter what else is in the body; an unacknowledged warning 409s and
//     names the finding it is waiting on; a missing "yes" is a 400.
//  3. Acknowledgement is bound to findings by id. Acking one warning does
//     not cover a different one, so a warning that appeared after the caller
//     last looked cannot be waved through.
//  4. A dry run writes nothing at all — no branch, no pull request, and the
//     cluster Secret's owner is untouched.
//  5. The drop-labels call only ever removes labels the takeover recorded as
//     carried over.

// ─────────────────────────────────────────────────────────────────────────
// Fixtures
// ─────────────────────────────────────────────────────────────────────────

// takeoverFakeGP is a git provider with an in-memory file set. Writes are
// recorded rather than applied, so a test can assert "nothing was written"
// as precisely as "this was written".
type takeoverFakeGP struct {
	mu    sync.Mutex
	files map[string][]byte
	// readErr, when non-nil, is returned for this exact path instead of its
	// content — the transient-git-failure case.
	readErr map[string]error

	branches []string
	written  map[string][]byte
	prs      int
	// open is every pull request CreatePullRequest made, listed back by
	// ListPullRequests, so a second take over can find the first one.
	open []gitprovider.PullRequest
}

func newTakeoverFakeGP() *takeoverFakeGP {
	return &takeoverFakeGP{
		files: map[string][]byte{
			// A non-empty engine pin is what makes this a v4 repo, for both
			// the v3-write gate and the takeover's own format check.
			orchestrator.BootstrapRootAppPath:  []byte("kind: Application\n"),
			orchestrator.V4ManagedClustersPath: []byte("clusters:\n  - name: other-cluster\n"),
		},
		readErr: map[string]error{},
		written: map[string][]byte{},
	}
}

func (f *takeoverFakeGP) GetFileContent(_ context.Context, path, _ string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err, ok := f.readErr[path]; ok {
		return nil, err
	}
	if body, ok := f.files[path]; ok {
		return body, nil
	}
	return nil, fmt.Errorf("takeoverFakeGP: %s: %w", path, gitprovider.ErrFileNotFound)
}

func (f *takeoverFakeGP) ListDirectory(_ context.Context, dir, _ string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for p := range f.files {
		if rest, ok := strings.CutPrefix(p, dir+"/"); ok && !strings.Contains(rest, "/") {
			out = append(out, rest)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("takeoverFakeGP: %s: %w", dir, gitprovider.ErrFileNotFound)
	}
	sort.Strings(out)
	return out, nil
}
func (f *takeoverFakeGP) ListPullRequests(_ context.Context, _ string) ([]gitprovider.PullRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]gitprovider.PullRequest(nil), f.open...), nil
}
func (f *takeoverFakeGP) TestConnection(_ context.Context) error { return nil }
func (f *takeoverFakeGP) CreateBranch(_ context.Context, name, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.branches = append(f.branches, name)
	return nil
}
func (f *takeoverFakeGP) CreateOrUpdateFile(_ context.Context, path string, body []byte, _, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.written[path] = body
	return nil
}
func (f *takeoverFakeGP) BatchCreateFiles(_ context.Context, files map[string][]byte, _, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for p, b := range files {
		f.written[p] = b
	}
	return nil
}
func (f *takeoverFakeGP) DeleteFile(_ context.Context, _, _, _ string) error { return nil }
func (f *takeoverFakeGP) CreatePullRequest(_ context.Context, title, _, head, _ string) (*gitprovider.PullRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prs++
	pr := gitprovider.PullRequest{ID: f.prs, Title: title, SourceBranch: head, URL: fmt.Sprintf("https://example.invalid/pr/%d", f.prs)}
	f.open = append(f.open, pr)
	return &pr, nil
}
func (f *takeoverFakeGP) MergePullRequest(_ context.Context, _ int) error { return nil }
func (f *takeoverFakeGP) GetPullRequestStatus(_ context.Context, _ int) (string, error) {
	return "open", nil
}
func (f *takeoverFakeGP) DeleteBranch(_ context.Context, _ string) error { return nil }

func (f *takeoverFakeGP) wroteAnything() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.branches) > 0 || len(f.written) > 0 || f.prs > 0
}

// fakeAppSetReader serves a fixed ApplicationSet list, or an error.
type fakeAppSetReader struct {
	list []appsets.ApplicationSetInfo
	err  error
}

func (f fakeAppSetReader) List(context.Context) ([]appsets.ApplicationSetInfo, error) {
	return f.list, f.err
}

// unsafeAppSet is an ApplicationSet that deletes what it installed when a
// cluster stops matching it — the thing the deletion-safety warning is about.
func unsafeAppSet(name string, selectorKeys ...string) appsets.ApplicationSetInfo {
	return appsets.ApplicationSetInfo{
		Name:                        name,
		Namespace:                   "argocd",
		PreserveResourcesOnDeletion: false,
		ApplicationsSync:            "",
		ClusterSelectorLabels:       selectorKeys,
	}
}

// brownfieldSecret is a live ArgoCD cluster Secret somebody else set up:
// no Sharko ownership label, one label of their own.
func brownfieldSecret(name string, labels, annotations map[string]string) *corev1.Secret {
	base := map[string]string{"argocd.argoproj.io/secret-type": "cluster"}
	for k, v := range labels {
		base[k] = v
	}
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			Namespace:   "argocd",
			Labels:      base,
			Annotations: annotations,
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			"name":   []byte(name),
			"server": []byte("https://" + name + ".example.invalid"),
			"config": []byte(`{"execProviderConfig":{}}`),
		},
	}
}

// takeoverTestServer wires a real Server + router against the supplied git
// provider, cluster Secrets and ApplicationSet list.
func takeoverTestServer(t *testing.T, gp gitprovider.GitProvider, secrets []*corev1.Secret, reader appsets.Reader) (*Server, http.Handler, *fake.Clientset) {
	t.Helper()

	f, err := os.CreateTemp("", "sharko-takeover-test-*.yaml")
	if err != nil {
		t.Fatalf("create temp config file: %v", err)
	}
	f.Close()
	t.Cleanup(func() { os.Remove(f.Name()) })

	store := config.NewFileStore(f.Name())
	connSvc := service.NewConnectionService(store)
	clusterSvc := service.NewClusterService("")
	addonSvc := service.NewAddonService("")
	dashboardSvc := service.NewDashboardService(connSvc, "")
	observabilitySvc := service.NewObservabilityService(clusterSvc)
	upgradeSvc := service.NewUpgradeService(ai.NewClient(ai.Config{}), nil, "")
	srv := withLegacyOpenAuthForTests(NewServer(connSvc, clusterSvc, addonSvc, dashboardSvc, observabilitySvc, upgradeSvc, ai.NewClient(ai.Config{})))

	if err := connSvc.Create(models.CreateConnectionRequest{
		Name:   "takeover-test",
		Git:    models.GitRepoConfig{Provider: models.GitProviderGitHub, Owner: "o", Repo: "r"},
		Argocd: models.ArgocdConfig{ServerURL: "https://argocd.invalid", Token: "t", Insecure: true},
	}); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	if err := connSvc.SetActive("takeover-test"); err != nil {
		t.Fatalf("activate connection: %v", err)
	}
	connSvc.SetGitProviderOverride(gp)

	objs := make([]interface{}, 0, len(secrets))
	for _, s := range secrets {
		objs = append(objs, s)
	}
	k8s := fake.NewSimpleClientset()
	for _, s := range secrets {
		if _, err := k8s.CoreV1().Secrets("argocd").Create(context.Background(), s, metav1.CreateOptions{}); err != nil {
			t.Fatalf("seed cluster secret %q: %v", s.Name, err)
		}
	}
	_ = objs

	srv.SetArgoSecretManager(argosecrets.NewManager(k8s, "argocd"))
	if reader != nil {
		srv.SetApplicationSetReader(reader)
	}
	return srv, NewRouter(srv, nil), k8s
}

// roleReq builds an authenticated request at the given role.
func roleReq(method, path, role string, body interface{}) *http.Request {
	var r *http.Request
	if body == nil {
		r = httptest.NewRequest(method, path, nil)
	} else {
		raw, _ := json.Marshal(body)
		r = httptest.NewRequest(method, path, strings.NewReader(string(raw)))
		r.Header.Set("Content-Type", "application/json")
		r.ContentLength = int64(len(raw))
	}
	r.Header.Set("X-Sharko-User", role+"-user")
	r.Header.Set("X-Sharko-Role", role)
	return r
}

func decodeMap(t *testing.T, w *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal(attributionInner(w.Body.Bytes()), &m); err != nil {
		t.Fatalf("decode body %q: %v", w.Body.String(), err)
	}
	return m
}

// ─────────────────────────────────────────────────────────────────────────
// Role enforcement — all four endpoints
// ─────────────────────────────────────────────────────────────────────────

func TestTakeoverEndpoints_ViewerIsRefusedOnAllFour(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, _ := takeoverTestServer(t, gp, []*corev1.Secret{brownfieldSecret("prod-eu", nil, nil)}, fakeAppSetReader{})

	cases := []struct {
		name   string
		method string
		path   string
		body   interface{}
	}{
		{"preflight", http.MethodGet, "/api/v1/clusters/prod-eu/takeover/preflight", nil},
		{"takeover", http.MethodPost, "/api/v1/clusters/prod-eu/takeover", TakeoverRequest{Yes: true}},
		{"drop-labels", http.MethodPost, "/api/v1/clusters/prod-eu/takeover/legacy-labels/drop", DropLegacyLabelsRequest{Yes: true}},
		{"consequences", http.MethodGet, "/api/v1/clusters/prod-eu/unregister/consequences", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, roleReq(tc.method, tc.path, "viewer", tc.body))
			if w.Code != http.StatusForbidden {
				t.Fatalf("viewer on %s: got %d, want 403 (body=%s)", tc.name, w.Code, w.Body.String())
			}
		})
	}
	if gp.wroteAnything() {
		t.Fatalf("a refused viewer request still touched git: branches=%v written=%v prs=%d", gp.branches, gp.written, gp.prs)
	}
}

func TestTakeoverPreflight_OperatorMayRead(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, _ := takeoverTestServer(t, gp, []*corev1.Secret{brownfieldSecret("prod-eu", nil, nil)}, fakeAppSetReader{})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodGet, "/api/v1/clusters/prod-eu/takeover/preflight", "operator", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("operator preflight: got %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	if gp.wroteAnything() {
		t.Fatalf("the preflight wrote something: branches=%v written=%v prs=%d", gp.branches, gp.written, gp.prs)
	}
}

func TestTakeover_OperatorIsRefusedOnTheWrite(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, _ := takeoverTestServer(t, gp, []*corev1.Secret{brownfieldSecret("prod-eu", nil, nil)}, fakeAppSetReader{})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover", "operator", TakeoverRequest{Yes: true}))
	if w.Code != http.StatusForbidden {
		t.Fatalf("operator takeover: got %d, want 403 (body=%s)", w.Code, w.Body.String())
	}
}

// ─────────────────────────────────────────────────────────────────────────
// Gate ordering: blocked → acknowledged → yes
// ─────────────────────────────────────────────────────────────────────────

func TestTakeover_409_WhenAFindingIsBlocking(t *testing.T) {
	// No cluster Secret at all — the owner check blocks ("there is nothing
	// to take over"). "yes" in the body must not get past it.
	gp := newTakeoverFakeGP()
	_, router, _ := takeoverTestServer(t, gp, nil, fakeAppSetReader{})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover", "admin",
		TakeoverRequest{Yes: true, AcknowledgedFindings: []string{takeover.FindingSecretOwner}}))

	if w.Code != http.StatusConflict {
		t.Fatalf("blocked takeover: got %d, want 409 (body=%s)", w.Code, w.Body.String())
	}
	if gp.wroteAnything() {
		t.Fatalf("a blocked takeover still touched git: branches=%v written=%v prs=%d", gp.branches, gp.written, gp.prs)
	}
	body := decodeMap(t, w)
	if _, ok := body["preflight"]; !ok {
		t.Errorf("the 409 does not carry the preflight report the caller has to read: %s", w.Body.String())
	}
}

func TestTakeover_409_NamesTheWarningItIsWaitingOn(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, _ := takeoverTestServer(t, gp,
		[]*corev1.Secret{brownfieldSecret("prod-eu", map[string]string{"env": "prod"}, nil)},
		fakeAppSetReader{list: []appsets.ApplicationSetInfo{unsafeAppSet("legacy-addons", "env")}})

	// The no-marker owner warning is acknowledged; the appset-safety one is
	// deliberately not — the 409 must name exactly the outstanding one.
	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover", "admin",
		TakeoverRequest{Yes: true, AcknowledgedFindings: []string{takeover.FindingSecretOwner}}))

	if w.Code != http.StatusConflict {
		t.Fatalf("unacknowledged warning: got %d, want 409 (body=%s)", w.Code, w.Body.String())
	}
	body := decodeMap(t, w)
	raw, ok := body["unacknowledged_findings"].([]interface{})
	if !ok || len(raw) != 1 || raw[0] != takeover.FindingAppSetSafety {
		t.Fatalf("the 409 does not name the finding it is waiting on: %s", w.Body.String())
	}
	if gp.wroteAnything() {
		t.Fatalf("an unacknowledged takeover still touched git: branches=%v written=%v prs=%d", gp.branches, gp.written, gp.prs)
	}
}

func TestTakeover_409_AckingADifferentFindingDoesNotCoverThisOne(t *testing.T) {
	// This is the whole reason the ack is a list of ids and not a flag: a
	// confirmation given against one warning must not silently cover a
	// different warning that turned up since.
	gp := newTakeoverFakeGP()
	_, router, _ := takeoverTestServer(t, gp,
		[]*corev1.Secret{brownfieldSecret("prod-eu", map[string]string{"env": "prod"}, nil)},
		fakeAppSetReader{list: []appsets.ApplicationSetInfo{unsafeAppSet("legacy-addons", "env")}})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover", "admin",
		TakeoverRequest{Yes: true, AcknowledgedFindings: []string{takeover.FindingApplications, takeover.FindingSecretOwner}}))

	if w.Code != http.StatusConflict {
		t.Fatalf("ack of the wrong finding: got %d, want 409 (body=%s)", w.Code, w.Body.String())
	}
	body := decodeMap(t, w)
	raw, _ := body["unacknowledged_findings"].([]interface{})
	if len(raw) != 1 || raw[0] != takeover.FindingAppSetSafety {
		t.Fatalf("expected the appset-safety warning to still be outstanding, got: %s", w.Body.String())
	}
}

func TestTakeover_400_WhenTheConfirmationIsMissing(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, _ := takeoverTestServer(t, gp,
		[]*corev1.Secret{brownfieldSecret("prod-eu", nil, nil)}, fakeAppSetReader{})

	// The owner warning (no ownership marker on the brownfield Secret) is
	// acknowledged so the request reaches the confirmation gate — the thing
	// this test pins is that a missing "yes" is still a 400.
	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover", "admin",
		TakeoverRequest{AcknowledgedFindings: []string{takeover.FindingSecretOwner}}))

	if w.Code != http.StatusBadRequest {
		t.Fatalf("missing confirmation: got %d, want 400 (body=%s)", w.Code, w.Body.String())
	}
	if gp.wroteAnything() {
		t.Fatalf("an unconfirmed takeover still touched git: branches=%v written=%v prs=%d", gp.branches, gp.written, gp.prs)
	}
}

// TestTakeover_200_AckedWarningGoesThroughAndSwapsTheOwner — the pull
// request merges at once (auto-merge), so the swap happens on this call.
// Without auto-merge the take over waits; see
// TestTakeover_OpenPR_WaitsAndChangesNothingButTheMark.
func TestTakeover_200_AckedWarningGoesThroughAndSwapsTheOwner(t *testing.T) {
	gp := newTakeoverFakeGP()
	autoMerge := true
	_, router, k8s := takeoverTestServer(t, gp,
		[]*corev1.Secret{brownfieldSecret("prod-eu", map[string]string{"env": "prod"}, nil)},
		fakeAppSetReader{list: []appsets.ApplicationSetInfo{unsafeAppSet("legacy-addons", "env")}})

	// Both warnings on this cluster are still-acknowledgeable ones: the
	// unsafe ApplicationSet, and the no-marker owner state (nobody claims
	// the connection — the human confirms). A rival ownership marker would
	// NOT be acknowledgeable; that case is pinned as a 409 below.
	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover", "admin",
		TakeoverRequest{Yes: true, AutoMerge: &autoMerge, AcknowledgedFindings: []string{takeover.FindingAppSetSafety, takeover.FindingSecretOwner}}))

	if w.Code != http.StatusOK {
		t.Fatalf("acked takeover: got %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	var resp TakeoverResponse
	if err := json.Unmarshal(attributionInner(w.Body.Bytes()), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !resp.SecretSwapped {
		t.Errorf("secret_swapped is false on a successful takeover: %s", w.Body.String())
	}
	if resp.PreservedLabels["env"] != "prod" {
		t.Errorf("the previous owner's label was not reported as carried over: %+v", resp.PreservedLabels)
	}

	secret, err := k8s.CoreV1().Secrets("argocd").Get(context.Background(), "prod-eu", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get cluster secret: %v", err)
	}
	if secret.Labels[argosecrets.LabelManagedBy] != argosecrets.ManagedByValue {
		t.Errorf("Sharko's ownership label was not stamped: %v", secret.Labels)
	}
	if secret.Labels["env"] != "prod" {
		t.Errorf("the previous owner's label was removed: %v", secret.Labels)
	}
	if got := secret.Annotations[argosecrets.AnnotationTakeoverPreservedLabels]; got != "env" {
		t.Errorf("preserved-labels record = %q, want %q", got, "env")
	}
	if string(secret.Data["server"]) != "https://prod-eu.example.invalid" {
		t.Errorf("the connection address changed: %q", secret.Data["server"])
	}
	if gp.prs != 1 {
		t.Errorf("expected exactly one pull request, got %d", gp.prs)
	}
}

// TestTakeover_409_RivalManagedByBlocksEvenWhenAcked pins the server-side
// takeover block (task #150): a connection whose ownership marker names
// another tool is BLOCKED, and no combination of "yes" and acknowledgments
// gets past it. The only path through is stopping the old manager, removing
// its marker, and re-running the preflight.
func TestTakeover_409_RivalManagedByBlocksEvenWhenAcked(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, k8s := takeoverTestServer(t, gp,
		[]*corev1.Secret{brownfieldSecret("prod-eu", map[string]string{"app.kubernetes.io/managed-by": "terraform"}, nil)},
		fakeAppSetReader{})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover", "admin",
		TakeoverRequest{Yes: true, AcknowledgedFindings: []string{
			takeover.FindingSecretOwner, takeover.FindingAppSetSafety,
			takeover.FindingApplications, takeover.FindingNameCollision,
		}}))

	if w.Code != http.StatusConflict {
		t.Fatalf("rival-owned takeover: got %d, want 409 (body=%s)", w.Code, w.Body.String())
	}
	if gp.wroteAnything() {
		t.Fatalf("a blocked takeover still touched git: branches=%v written=%v prs=%d", gp.branches, gp.written, gp.prs)
	}
	secret, err := k8s.CoreV1().Secrets("argocd").Get(context.Background(), "prod-eu", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get cluster secret: %v", err)
	}
	if secret.Labels["app.kubernetes.io/managed-by"] != "terraform" {
		t.Errorf("the rival's ownership marker was touched: %v", secret.Labels)
	}
	body := decodeMap(t, w)
	if _, ok := body["preflight"]; !ok {
		t.Errorf("the 409 does not carry the preflight report the caller has to read: %s", w.Body.String())
	}
}

// ─────────────────────────────────────────────────────────────────────────
// Dry run writes nothing
// ─────────────────────────────────────────────────────────────────────────

func TestTakeover_DryRun_WritesNothingAnywhere(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, k8s := takeoverTestServer(t, gp,
		[]*corev1.Secret{brownfieldSecret("prod-eu", map[string]string{"env": "prod"}, nil)},
		fakeAppSetReader{list: []appsets.ApplicationSetInfo{unsafeAppSet("legacy-addons", "env")}})

	w := httptest.NewRecorder()
	// No confirmation and no acknowledgement — a dry run needs neither.
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover", "admin",
		TakeoverRequest{DryRun: true}))

	if w.Code != http.StatusOK {
		t.Fatalf("dry run: got %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	var resp TakeoverResponse
	if err := json.Unmarshal(attributionInner(w.Body.Bytes()), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Status != "planned" {
		t.Errorf("status = %q, want %q", resp.Status, "planned")
	}
	if resp.DryRun == nil || len(resp.DryRun.FilesToWrite) == 0 {
		t.Errorf("a dry run returned no plan: %s", w.Body.String())
	}

	if gp.wroteAnything() {
		t.Fatalf("a dry run touched git: branches=%v written=%v prs=%d", gp.branches, gp.written, gp.prs)
	}
	secret, err := k8s.CoreV1().Secrets("argocd").Get(context.Background(), "prod-eu", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get cluster secret: %v", err)
	}
	if _, owned := secret.Labels[argosecrets.LabelManagedBy]; owned {
		t.Errorf("a dry run stamped ownership on the cluster Secret: %v", secret.Labels)
	}
}

// ─────────────────────────────────────────────────────────────────────────
// H-1 / M-6 — a transient git failure must not look like an empty fleet
// ─────────────────────────────────────────────────────────────────────────

func TestTakeoverPreflight_BlocksWhenTheClusterListCannotBeRead(t *testing.T) {
	gp := newTakeoverFakeGP()
	gp.readErr[orchestrator.V4ManagedClustersPath] = fmt.Errorf("403 rate limit exceeded")
	_, router, _ := takeoverTestServer(t, gp,
		[]*corev1.Secret{brownfieldSecret("prod-eu", nil, nil)}, fakeAppSetReader{})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodGet, "/api/v1/clusters/prod-eu/takeover/preflight", "operator", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("preflight: got %d, want 200 (body=%s)", w.Code, w.Body.String())
	}

	var report takeover.Report
	if err := json.Unmarshal(attributionInner(w.Body.Bytes()), &report); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if report.Ready {
		t.Errorf("the preflight says ready even though it could not read the cluster list: %s", w.Body.String())
	}
	for _, f := range report.Findings {
		if f.ID != takeover.FindingNameCollision {
			continue
		}
		if f.Status != takeover.StatusBlocked {
			t.Errorf("name check status = %q, want %q", f.Status, takeover.StatusBlocked)
		}
		if !strings.Contains(f.Detail, "could not read") {
			t.Errorf("name check does not say it could not look: %q", f.Detail)
		}
		return
	}
	t.Fatalf("no name-collision finding in the report: %s", w.Body.String())
}

func TestTakeover_RefusedWhenTheFleetRecordCannotBeRead(t *testing.T) {
	// The fleet record is read, edited and written back. A read error that
	// became "empty fleet" would open a pull request dropping every other
	// cluster — so the whole takeover is refused and no branch is created.
	gp := newTakeoverFakeGP()
	gp.readErr[orchestrator.V4ManagedClustersPath] = fmt.Errorf("502 bad gateway")
	_, router, k8s := takeoverTestServer(t, gp,
		[]*corev1.Secret{brownfieldSecret("prod-eu", nil, nil)}, fakeAppSetReader{})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover", "admin",
		TakeoverRequest{Yes: true, AcknowledgedFindings: []string{
			takeover.FindingSecretOwner, takeover.FindingAppSetSafety,
			takeover.FindingApplications, takeover.FindingNameCollision,
		}}))

	if w.Code == http.StatusOK || w.Code == http.StatusMultiStatus {
		t.Fatalf("a takeover went ahead on an unreadable fleet record: %d (body=%s)", w.Code, w.Body.String())
	}
	if len(gp.branches) != 0 || gp.prs != 0 {
		t.Fatalf("a refused takeover still created a branch or pull request: branches=%v prs=%d", gp.branches, gp.prs)
	}
	secret, err := k8s.CoreV1().Secrets("argocd").Get(context.Background(), "prod-eu", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get cluster secret: %v", err)
	}
	if _, owned := secret.Labels[argosecrets.LabelManagedBy]; owned {
		t.Errorf("a refused takeover still stamped ownership: %v", secret.Labels)
	}
}

func TestTakeover_ProceedsWhenTheFleetRecordIsSimplyAbsent(t *testing.T) {
	// The other half of the same distinction: a repo with no fleet record
	// yet is an ordinary first takeover, not a failure.
	gp := newTakeoverFakeGP()
	delete(gp.files, orchestrator.V4ManagedClustersPath)
	_, router, _ := takeoverTestServer(t, gp,
		[]*corev1.Secret{brownfieldSecret("prod-eu", nil, nil)}, fakeAppSetReader{})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover", "admin",
		TakeoverRequest{Yes: true, AcknowledgedFindings: []string{takeover.FindingSecretOwner}}))

	if w.Code != http.StatusOK {
		t.Fatalf("first takeover on an empty repo: got %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	if gp.prs != 1 {
		t.Errorf("expected one pull request, got %d", gp.prs)
	}
}

// ─────────────────────────────────────────────────────────────────────────
// 6.4 — dropping the carried-over labels
// ─────────────────────────────────────────────────────────────────────────

// takenOverSecret is a connection Sharko owns, with one label recorded as
// carried over from the previous owner and one addon label of Sharko's own.
func takenOverSecret() *corev1.Secret {
	s := brownfieldSecret("prod-eu", map[string]string{
		"env":                       "prod",
		argosecrets.LabelManagedBy:  argosecrets.ManagedByValue,
		"addons.sharko.dev/logging": "enabled",
	}, map[string]string{
		argosecrets.AnnotationAdopted:                 "true",
		argosecrets.AnnotationTakeoverPreservedLabels: "env",
	})
	return s
}

func TestDropLegacyLabels_400_OnALabelTheTakeoverNeverCarried(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, k8s := takeoverTestServer(t, gp, []*corev1.Secret{takenOverSecret()}, fakeAppSetReader{})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover/legacy-labels/drop", "admin",
		DropLegacyLabelsRequest{Yes: true, Labels: []string{"addons.sharko.dev/logging"}}))

	if w.Code != http.StatusBadRequest {
		t.Fatalf("drop of a non-carried label: got %d, want 400 (body=%s)", w.Code, w.Body.String())
	}
	secret, err := k8s.CoreV1().Secrets("argocd").Get(context.Background(), "prod-eu", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get cluster secret: %v", err)
	}
	if secret.Labels["addons.sharko.dev/logging"] != "enabled" {
		t.Errorf("Sharko's own addon label was removed by the drop action: %v", secret.Labels)
	}
}

func TestDropLegacyLabels_409_NamesTheWarningItIsWaitingOn(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, _ := takeoverTestServer(t, gp, []*corev1.Secret{takenOverSecret()},
		fakeAppSetReader{list: []appsets.ApplicationSetInfo{unsafeAppSet("legacy-addons", "env")}})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover/legacy-labels/drop", "admin",
		DropLegacyLabelsRequest{Yes: true}))

	if w.Code != http.StatusConflict {
		t.Fatalf("unacknowledged drop: got %d, want 409 (body=%s)", w.Code, w.Body.String())
	}
	body := decodeMap(t, w)
	raw, ok := body["unacknowledged_findings"].([]interface{})
	if !ok || len(raw) != 1 || raw[0] != "appset:legacy-addons" {
		t.Fatalf("the 409 does not name the warning it is waiting on: %s", w.Body.String())
	}
}

func TestDropLegacyLabels_DryRun_RemovesNothingAndPublishesTheWarningIDs(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, k8s := takeoverTestServer(t, gp, []*corev1.Secret{takenOverSecret()},
		fakeAppSetReader{list: []appsets.ApplicationSetInfo{unsafeAppSet("legacy-addons", "env")}})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover/legacy-labels/drop", "admin",
		DropLegacyLabelsRequest{DryRun: true}))

	if w.Code != http.StatusOK {
		t.Fatalf("drop dry run: got %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	var resp DropLegacyLabelsResponse
	if err := json.Unmarshal(attributionInner(w.Body.Bytes()), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.WarningIDs) != 1 || resp.WarningIDs[0] != "appset:legacy-addons" {
		t.Errorf("warning_ids = %v, want [appset:legacy-addons]", resp.WarningIDs)
	}
	if len(resp.WarningIDs) != len(resp.Warnings) {
		t.Errorf("warning_ids and warnings are different lengths: %v vs %v", resp.WarningIDs, resp.Warnings)
	}

	secret, err := k8s.CoreV1().Secrets("argocd").Get(context.Background(), "prod-eu", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get cluster secret: %v", err)
	}
	if secret.Labels["env"] != "prod" {
		t.Errorf("a dry run removed the label: %v", secret.Labels)
	}
}

func TestDropLegacyLabels_200_RemovesOnlyTheCarriedLabel(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, k8s := takeoverTestServer(t, gp, []*corev1.Secret{takenOverSecret()},
		fakeAppSetReader{list: []appsets.ApplicationSetInfo{unsafeAppSet("legacy-addons", "env")}})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover/legacy-labels/drop", "admin",
		DropLegacyLabelsRequest{Yes: true, AcknowledgedFindings: []string{"appset:legacy-addons"}}))

	if w.Code != http.StatusOK {
		t.Fatalf("acked drop: got %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	secret, err := k8s.CoreV1().Secrets("argocd").Get(context.Background(), "prod-eu", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get cluster secret: %v", err)
	}
	if _, still := secret.Labels["env"]; still {
		t.Errorf("the carried-over label was not removed: %v", secret.Labels)
	}
	if secret.Labels["addons.sharko.dev/logging"] != "enabled" {
		t.Errorf("Sharko's own addon label was removed too: %v", secret.Labels)
	}
	if secret.Labels[argosecrets.LabelManagedBy] != argosecrets.ManagedByValue {
		t.Errorf("the ownership label was removed: %v", secret.Labels)
	}
	if _, still := secret.Annotations[argosecrets.AnnotationTakeoverPreservedLabels]; still {
		t.Errorf("the preserved-labels record survived an empty list: %v", secret.Annotations)
	}
}

// ─────────────────────────────────────────────────────────────────────────
// 6.5 — the consequences read tells the truth about v4 repos
//
// v4-coherence-closure lane K: removal now works on a v4 repo the same way
// adopt/unadopt/the label-patch already did (RemoveCluster grew its own v4
// branch — remove.go, remove_v4_test.go). The page used to say removal was
// refused on a v4 repo (the "removal-not-available" consequence); that is
// no longer true anywhere, on either layout, so the two tests below flip
// the old pin: same real DELETE instructions on both layouts, and the
// "removal-not-available" id never appears again. A third test pins the
// one piece of wording that DOES still differ by layout: how many files
// leave the repo.
// ─────────────────────────────────────────────────────────────────────────

func TestUnregisterConsequences_GivesRealInstructionsOnAV4Repo(t *testing.T) {
	gp := newTakeoverFakeGP() // has an engine pin → v4
	_, router, _ := takeoverTestServer(t, gp, []*corev1.Secret{takenOverSecret()}, fakeAppSetReader{})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodGet, "/api/v1/clusters/prod-eu/unregister/consequences", "operator", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("consequences: got %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	var resp UnregisterConsequencesResponse
	if err := json.Unmarshal(attributionInner(w.Body.Bytes()), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !strings.Contains(resp.ConfirmationAPI, "DELETE /api/v1/clusters/prod-eu") {
		t.Errorf("a v4 repo was not given the real removal instructions: %q", resp.ConfirmationAPI)
	}
	for _, c := range resp.Consequences {
		if c.ID == "removal-not-available" {
			t.Errorf("a v4 repo was still told removal is unavailable — it is not, anymore: %+v", c)
		}
	}
	// The v4-specific wording: more than one file leaves the repo.
	found := false
	for _, c := range resp.Consequences {
		if c.ID != "git-record" {
			continue
		}
		found = true
		// The fixture has no files of prod-eu's own (finding 28: never
		// name an addon-assignment file that is not there).
		if want := "A pull request removes this cluster from the fleet record. It has no other files of its own in the repo."; c.Detail != want {
			t.Errorf("git-record detail:\n got %q\nwant %q", c.Detail, want)
		}
	}
	if !found {
		t.Error("expected a git-record consequence")
	}
}

func TestUnregisterConsequences_KeepsTheInstructionsOnAV3Repo(t *testing.T) {
	gp := newTakeoverFakeGP()
	delete(gp.files, orchestrator.BootstrapRootAppPath) // no engine pin → not v4
	_, router, _ := takeoverTestServer(t, gp, []*corev1.Secret{takenOverSecret()}, fakeAppSetReader{})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodGet, "/api/v1/clusters/prod-eu/unregister/consequences", "operator", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("consequences: got %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	var resp UnregisterConsequencesResponse
	if err := json.Unmarshal(attributionInner(w.Body.Bytes()), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !strings.Contains(resp.ConfirmationAPI, "DELETE /api/v1/clusters/prod-eu") {
		t.Errorf("the v3 instructions went missing: %q", resp.ConfirmationAPI)
	}
	for _, c := range resp.Consequences {
		if c.ID == "removal-not-available" {
			t.Errorf("a v3 repo was told removal is unavailable: %+v", c)
		}
	}
}

// TestTakeover_Twice_OpensOnePullRequestAndSaysItIsWaiting — episode 3 dry
// run, design call 8. The second take over points at the open pull request
// and never says "Its fleet record is up to date" while it is still open.
func TestTakeover_Twice_OpensOnePullRequestAndSaysItIsWaiting(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, _ := takeoverTestServer(t, gp,
		[]*corev1.Secret{brownfieldSecret("prod-eu", map[string]string{"env": "prod"}, nil)},
		fakeAppSetReader{list: []appsets.ApplicationSetInfo{unsafeAppSet("legacy-addons", "env")}})
	body := TakeoverRequest{Yes: true, AcknowledgedFindings: []string{takeover.FindingAppSetSafety, takeover.FindingSecretOwner}}

	first := httptest.NewRecorder()
	router.ServeHTTP(first, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover", "admin", body))
	if first.Code != http.StatusOK {
		t.Fatalf("first take over: %d %s", first.Code, first.Body.String())
	}
	var r1 TakeoverResponse
	_ = json.Unmarshal(attributionInner(first.Body.Bytes()), &r1)
	if r1.Message != takeoverWaitingWant || !r1.WaitingForMerge || r1.SecretSwapped {
		t.Fatalf("first take over: %s", first.Body.String())
	}

	second := httptest.NewRecorder()
	router.ServeHTTP(second, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover", "admin", body))
	if second.Code != http.StatusOK {
		t.Fatalf("second take over: %d %s", second.Code, second.Body.String())
	}
	var r2 TakeoverResponse
	if err := json.Unmarshal(attributionInner(second.Body.Bytes()), &r2); err != nil {
		t.Fatal(err)
	}
	if gp.prs != 1 {
		t.Fatalf("taking over twice opened %d pull requests, want 1", gp.prs)
	}
	if !r2.AlreadyWaiting || r2.Git == nil || r2.Git.PRID != 1 {
		t.Fatalf("second take over does not point at pull request #1: %s", second.Body.String())
	}
	want := "Taking over prod-eu is already waiting in pull request #1: https://example.invalid/pr/1. Sharko did not open a second one. Merge it to finish."
	if r2.Message != want || !r2.WaitingForMerge || r2.SecretSwapped {
		t.Fatalf("second message:\n%s\nwant:\n%s", r2.Message, want)
	}
	for _, m := range []string{r1.Message, r2.Message} {
		if strings.Contains(m, "Sharko now owns") || strings.Contains(m, "already owned") {
			t.Fatalf("a take over that is still waiting says Sharko owns the connection: %q", m)
		}
		if strings.Contains(m, "Its fleet record is up to date") {
			t.Fatalf("the old untrue sentence is back: %q", m)
		}
	}
}

// takeoverWaitingWant is what a take over says while its pull request waits.
const takeoverWaitingWant = "Pull request #1 is open: https://example.invalid/pr/1. When it is merged, Sharko takes ownership of prod-eu's ArgoCD connection and keeps the previous owner's labels on it (env). If it is closed without merging, Sharko changes nothing on the connection."

// TestTakeover_OpenPR_WaitsAndChangesNothingButTheMark — EP3 dry run round
// R, R5. While the pull request is open, the connection keeps its owner and
// its labels. Only the waiting mark with the pull request number goes on.
func TestTakeover_OpenPR_WaitsAndChangesNothingButTheMark(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, k8s := takeoverTestServer(t, gp,
		[]*corev1.Secret{brownfieldSecret("prod-eu", map[string]string{"env": "prod"}, nil)},
		fakeAppSetReader{list: []appsets.ApplicationSetInfo{unsafeAppSet("legacy-addons", "env")}})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover", "admin",
		TakeoverRequest{Yes: true, AcknowledgedFindings: []string{takeover.FindingAppSetSafety, takeover.FindingSecretOwner}}))
	if w.Code != http.StatusOK {
		t.Fatalf("got %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	var resp TakeoverResponse
	if err := json.Unmarshal(attributionInner(w.Body.Bytes()), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Status != "success" || !resp.WaitingForMerge || resp.SecretSwapped {
		t.Fatalf("status %q waiting %v swapped %v, want success/true/false", resp.Status, resp.WaitingForMerge, resp.SecretSwapped)
	}
	if resp.Message != takeoverWaitingWant {
		t.Fatalf("message:\n got %q\nwant %q", resp.Message, takeoverWaitingWant)
	}
	for _, banned := range []string{"Sharko now owns", "Merge it to finish", "is open: #1"} {
		if strings.Contains(resp.Message, banned) {
			t.Fatalf("the old wording %q is back: %q", banned, resp.Message)
		}
	}

	secret, err := k8s.CoreV1().Secrets("argocd").Get(context.Background(), "prod-eu", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if secret.Labels[argosecrets.LabelManagedBy] != "" {
		t.Fatalf("the owner changed before the merge: %v", secret.Labels)
	}
	if secret.Labels["env"] != "prod" {
		t.Fatalf("the previous owner's label changed before the merge: %v", secret.Labels)
	}
	if got := secret.Annotations[argosecrets.AnnotationTakeoverPendingPR]; !models.PendingPRMarkNames(got, 1) {
		t.Fatalf("waiting mark = %q, want one that names pull request 1", got)
	}
}

// The words say the labels go when the person asked to drop them.
func TestTakeoverWaitingMessage_DropLabels(t *testing.T) {
	got := takeoverWaitingMessage("prod-eu", 4, "https://example.invalid/pr/4", false, map[string]string{"env": "prod", "team": "a"})
	want := "Pull request #4 is open: https://example.invalid/pr/4. When it is merged, Sharko takes ownership of prod-eu's ArgoCD connection and takes the previous owner's labels off it (env and team). If it is closed without merging, Sharko changes nothing on the connection."
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if none := takeoverWaitingMessage("prod-eu", 4, "u", true, nil); none != "Pull request #4 is open: u. When it is merged, Sharko takes ownership of prod-eu's ArgoCD connection. If it is closed without merging, Sharko changes nothing on the connection." {
		t.Fatalf("no labels: %q", none)
	}
}

// R7: a register pull request still open for the cluster is a 409 with the
// plain words, and no second pull request opens.
func TestTakeover_OpenRegisterPR_Is409(t *testing.T) {
	gp := newTakeoverFakeGP()
	gp.open = append(gp.open, gitprovider.PullRequest{ID: 12, Title: "sharko: register cluster prod-eu", URL: "https://example.invalid/pr/12"})
	_, router, _ := takeoverTestServer(t, gp,
		[]*corev1.Secret{brownfieldSecret("prod-eu", nil, nil)}, fakeAppSetReader{})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover", "admin",
		TakeoverRequest{Yes: true, AcknowledgedFindings: []string{takeover.FindingSecretOwner}}))
	if w.Code != http.StatusConflict {
		t.Fatalf("got %d, want 409 (body=%s)", w.Code, w.Body.String())
	}
	want := "Cluster prod-eu is already waiting in pull request #12: https://example.invalid/pr/12. That pull request registers it. Merge it or close it first, then try again."
	if got, _ := decodeMap(t, w)["error"].(string); got != want {
		t.Fatalf("error = %q, want %q", got, want)
	}
	if gp.prs != 0 {
		t.Fatalf("a pull request was opened: %d", gp.prs)
	}
}

// LO-86: a connection test on a name Sharko has never heard of says so,
// instead of blaming the secrets provider. A real cluster still gets the
// secret-store answer.
func TestTestCluster_UnknownNameSaysSharkoHasNoSuchCluster(t *testing.T) {
	gp := newTakeoverFakeGP()
	srv, router, _ := takeoverTestServer(t, gp, []*corev1.Secret{takenOverSecret()}, fakeAppSetReader{})
	missing := credsafe.Mark(credsafe.MarkNotFound(errors.New("zz9-store-words")))
	srv.publishProviders(&recordingCredProvider{err: missing}, nil, nil)

	post := func(name string) testClusterResponse {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/"+name+"/test", "admin", nil))
		var resp testClusterResponse
		if err := json.Unmarshal(attributionInner(w.Body.Bytes()), &resp); err != nil {
			t.Fatalf("decode: %v (%s)", err, w.Body.String())
		}
		return resp
	}
	want := `Sharko has no cluster called "nosuch": it is not in the list of managed clusters and ArgoCD has no connection for it, so there is nothing to test. Check the name with: sharko list-clusters`
	got := post("nosuch")
	if got.ErrorMessage != want || got.ErrorCode != "ERR_UNKNOWN_CLUSTER" {
		t.Fatalf("unknown name: code %q message %q, want ERR_UNKNOWN_CLUSTER and %q", got.ErrorCode, got.ErrorMessage, want)
	}
	if known := post("prod-eu"); known.ErrorCode == "ERR_UNKNOWN_CLUSTER" || strings.Contains(known.ErrorMessage, "has no cluster called") {
		t.Fatalf("a real cluster was called unknown: %+v", known)
	}
}
