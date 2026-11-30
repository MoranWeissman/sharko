package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"k8s.io/client-go/kubernetes/fake"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/cmstore"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/prtracker"
)

// LO-110: an adopt that was cut off after its pull request merged leaves the
// cluster in Git, while its ArgoCD connection never became Sharko's. Running
// adopt again finishes it, but the cluster page did not say so and had no
// button for it. The cluster answers now say adopt_unfinished for such a
// cluster.

const lo110ManagedYAML = `clusters:
- name: half
  addedBy: adopt
  labels: {}
- name: done
  addedBy: adopt
  labels: {}
- name: plain
  labels: {}
- name: taken
  addedBy: takeover
  labels: {}
`

// lo110Argo serves ArgoCD's cluster list: every cluster has a connection,
// and only "done" carries Sharko's managed-by label.
func lo110Argo(t *testing.T) *httptest.Server {
	t.Helper()
	ok := map[string]interface{}{"connectionState": map[string]string{"status": "Successful"}}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/clusters", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"items": []map[string]interface{}{
			{"name": "half", "server": "https://half.example.invalid", "info": ok, "labels": map[string]string{"team": "a"}},
			{"name": "done", "server": "https://done.example.invalid", "info": ok, "labels": map[string]string{"app.kubernetes.io/managed-by": "sharko"}},
			{"name": "plain", "server": "https://plain.example.invalid", "info": ok},
			{"name": "taken", "server": "https://taken.example.invalid", "info": ok},
		}})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"items": []interface{}{}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func lo110Server(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	return reconcileTestServer(t, &reconcileFakeGP{managedYAML: []byte(lo110ManagedYAML)}, lo110Argo(t).URL)
}

func lo110Get(t *testing.T, h http.Handler, path string) []byte {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("X-Sharko-User", "viewer")
	req.Header.Set("X-Sharko-Role", "viewer")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", path, w.Code, w.Body.String())
	}
	return w.Body.Bytes()
}

func lo110ListMarks(t *testing.T, h http.Handler) map[string]bool {
	t.Helper()
	var body struct {
		Clusters []struct {
			Name            string `json:"name"`
			AdoptUnfinished bool   `json:"adopt_unfinished"`
		} `json:"clusters"`
	}
	if err := json.Unmarshal(lo110Get(t, h, "/api/v1/clusters"), &body); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, c := range body.Clusters {
		out[c.Name] = c.AdoptUnfinished
	}
	return out
}

func lo110OneMark(t *testing.T, h http.Handler, path string) bool {
	t.Helper()
	var body struct {
		Cluster struct {
			AdoptUnfinished bool `json:"adopt_unfinished"`
		} `json:"cluster"`
	}
	if err := json.Unmarshal(lo110Get(t, h, path), &body); err != nil {
		t.Fatal(err)
	}
	return body.Cluster.AdoptUnfinished
}

func TestClusters_SayWhenAnAdoptDidNotFinish_LO110(t *testing.T) {
	_, h := lo110Server(t)

	want := map[string]bool{"half": true, "done": false, "plain": false, "taken": false}
	got := lo110ListMarks(t, h)
	for name, w := range want {
		if got[name] != w {
			t.Errorf("list: %s adopt_unfinished = %v, want %v", name, got[name], w)
		}
	}

	for name, w := range want {
		if g := lo110OneMark(t, h, "/api/v1/clusters/"+name+"/comparison"); g != w {
			t.Errorf("comparison: %s adopt_unfinished = %v, want %v", name, g, w)
		}
		if g := lo110OneMark(t, h, "/api/v1/clusters/"+name); g != w {
			t.Errorf("detail: %s adopt_unfinished = %v, want %v", name, g, w)
		}
	}
}

func lo110Tracker(t *testing.T, prs ...prtracker.PRInfo) *prtracker.Tracker {
	t.Helper()
	tracker := prtracker.NewTracker(cmstore.NewStore(fake.NewSimpleClientset(), "default", "sharko-pending-prs"),
		func() prtracker.GitProvider { return nil }, func(audit.Entry) {})
	for _, pr := range prs {
		if err := tracker.TrackPR(context.Background(), pr); err != nil {
			t.Fatal(err)
		}
	}
	return tracker
}

// An adopt pull request Sharko is still finishing (merged, finish not run
// yet) is Sharko's own work, not a cut-off adopt: the page must not offer to
// finish it as well.
func TestClusters_AnAdoptSharkoIsStillFinishing_IsNotMarked_LO110(t *testing.T) {
	srv, h := lo110Server(t)
	srv.SetPRTracker(lo110Tracker(t, prtracker.PRInfo{PRID: 7, Cluster: "half", Operation: prtracker.OpAdoptCluster, LastStatus: "merged", FinishAttempts: 1}))

	if got := lo110ListMarks(t, h); got["half"] {
		t.Error("list: an adopt Sharko is still finishing was marked as one that did not finish")
	}
	if lo110OneMark(t, h, "/api/v1/clusters/half/comparison") {
		t.Error("comparison: an adopt Sharko is still finishing was marked as one that did not finish")
	}
}

// A finish Sharko gave up on keeps the mark: only another adopt finishes it.
// A tracked pull request for another cluster or another kind of change does
// not take it off either.
func TestClusters_AGivenUpFinishKeepsTheMark_LO110(t *testing.T) {
	srv, h := lo110Server(t)
	srv.SetPRTracker(lo110Tracker(t,
		prtracker.PRInfo{PRID: 7, Cluster: "half", Operation: prtracker.OpAdoptCluster, LastStatus: "merged", FinishAttempts: 5, GaveUp: true},
		prtracker.PRInfo{PRID: 8, Cluster: "half", Operation: prtracker.OpRegisterCluster, LastStatus: "open"},
		prtracker.PRInfo{PRID: 9, Cluster: "done", Operation: prtracker.OpAdoptCluster, LastStatus: "open"},
	))

	if got := lo110ListMarks(t, h); !got["half"] {
		t.Error("list: an adopt whose finish Sharko gave up on lost its mark")
	}
	if !lo110OneMark(t, h, "/api/v1/clusters/half/comparison") {
		t.Error("comparison: an adopt whose finish Sharko gave up on lost its mark")
	}
}

func TestSettleAdoptUnfinished_NoTrackerKeepsTheMark_LO110(t *testing.T) {
	srv := &Server{}
	c := &models.Cluster{Name: "half", AdoptUnfinished: true}
	srv.settleAdoptUnfinished(context.Background(), c)
	if !c.AdoptUnfinished {
		t.Error("with no tracked pull requests the mark was taken off")
	}
}
