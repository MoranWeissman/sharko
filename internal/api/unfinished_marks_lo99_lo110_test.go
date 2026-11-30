package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/prtracker"
)

// LO-110: a take over cut off after its pull request merged leaves the
// cluster in Git while its ArgoCD connection never became Sharko's, the same
// as a cut-off adopt. The answers now say takeover_unfinished for it.
//
// LO-99: an adopt or take over cut off in an older version wrote an entry
// with no addedBy mark and no login. Running it again is refused as a name
// clash. The answers now say connection_not_owned for such an entry on a v4
// repo, so the page can show the way out.

const lo99ManagedYAML = `clusters:
- name: half
  addedBy: adopt
- name: taken
  addedBy: takeover
- name: old
- name: owned-old
- name: registered
  credsSource: secret-kubeconfig
- name: with-path
  secretPath: clusters/with-path
- name: yours
  connectionManagedBy: user
- name: in-cluster
`

type lo99Marks struct {
	Name     string `json:"name"`
	Adopt    bool   `json:"adopt_unfinished"`
	Takeover bool   `json:"takeover_unfinished"`
	NotOwned bool   `json:"connection_not_owned"`
}

// lo99GP is a v4 repo: the engine pin is there, and the fleet record is at
// the v4 place.
type lo99GP struct {
	*reconcileFakeGP
	files map[string][]byte
}

func (f *lo99GP) GetFileContent(_ context.Context, path, _ string) ([]byte, error) {
	if b, ok := f.files[path]; ok {
		return b, nil
	}
	return nil, gitprovider.ErrFileNotFound
}

func lo99ArgoServer(t *testing.T) string {
	t.Helper()
	ok := map[string]interface{}{"connectionState": map[string]string{"status": "Successful"}}
	sharko := map[string]string{"app.kubernetes.io/managed-by": "sharko"}
	items := []map[string]interface{}{
		{"name": "half", "server": "https://half.example.invalid", "info": ok},
		{"name": "taken", "server": "https://taken.example.invalid", "info": ok, "labels": map[string]string{"app.kubernetes.io/managed-by": "other-tool"}},
		{"name": "old", "server": "https://old.example.invalid", "info": ok, "labels": map[string]string{"team": "a"}},
		{"name": "owned-old", "server": "https://owned-old.example.invalid", "info": ok, "labels": sharko},
		{"name": "registered", "server": "https://registered.example.invalid", "info": ok},
		{"name": "with-path", "server": "https://with-path.example.invalid", "info": ok},
		{"name": "yours", "server": "https://yours.example.invalid", "info": ok},
		{"name": "in-cluster", "server": "https://kubernetes.default.svc", "info": ok},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/clusters", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"items": items})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"items": []interface{}{}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

func lo99Server(t *testing.T, v4 bool) (*Server, http.Handler) {
	t.Helper()
	gp := &lo99GP{reconcileFakeGP: &reconcileFakeGP{}, files: map[string][]byte{}}
	if v4 {
		gp.files[orchestrator.EnginePinPath] = []byte("apiVersion: argoproj.io/v1alpha1\nkind: Application\n")
		gp.files[orchestrator.V4ManagedClustersPath] = []byte(lo99ManagedYAML)
	} else {
		gp.files["configuration/managed-clusters.yaml"] = []byte(lo99ManagedYAML)
	}
	return reconcileTestServer(t, gp, lo99ArgoServer(t))
}

func lo99List(t *testing.T, h http.Handler) map[string]lo99Marks {
	t.Helper()
	var body struct {
		Clusters []lo99Marks `json:"clusters"`
	}
	if err := json.Unmarshal(lo110Get(t, h, "/api/v1/clusters"), &body); err != nil {
		t.Fatal(err)
	}
	out := map[string]lo99Marks{}
	for _, c := range body.Clusters {
		out[c.Name] = c
	}
	return out
}

func lo99One(t *testing.T, h http.Handler, path string) lo99Marks {
	t.Helper()
	var body struct {
		Cluster lo99Marks `json:"cluster"`
	}
	if err := json.Unmarshal(lo110Get(t, h, path), &body); err != nil {
		t.Fatal(err)
	}
	return body.Cluster
}

var lo99Want = map[string]lo99Marks{
	"half":       {Adopt: true},
	"taken":      {Takeover: true},
	"old":        {NotOwned: true},
	"owned-old":  {},
	"registered": {},
	"with-path":  {},
	"yours":      {},
	"in-cluster": {},
}

func lo99Same(a, b lo99Marks) bool {
	return a.Adopt == b.Adopt && a.Takeover == b.Takeover && a.NotOwned == b.NotOwned
}

func TestClusters_SayWhichJoinDidNotFinish_LO99_LO110(t *testing.T) {
	_, h := lo99Server(t, true)

	got := lo99List(t, h)
	for name, w := range lo99Want {
		if !lo99Same(got[name], w) {
			t.Errorf("list: %s = %+v, want %+v", name, got[name], w)
		}
	}
	for name, w := range lo99Want {
		if g := lo99One(t, h, "/api/v1/clusters/"+name); !lo99Same(g, w) {
			t.Errorf("detail: %s = %+v, want %+v", name, g, w)
		}
		if g := lo99One(t, h, "/api/v1/clusters/"+name+"/comparison"); !lo99Same(g, w) {
			t.Errorf("comparison: %s = %+v, want %+v", name, g, w)
		}
	}
}

// On a v3 repo no older adopt or take over wrote the file, so an entry with
// no login is not marked: there it is a cluster added by hand.
func TestClusters_OlderJoinMarkIsForV4Only_LO99(t *testing.T) {
	_, h := lo99Server(t, false)
	got := lo99List(t, h)
	if got["old"].NotOwned {
		t.Errorf("v3 repo: old = %+v, want no connection_not_owned", got["old"])
	}
	if !got["taken"].Takeover || !got["half"].Adopt {
		t.Errorf("v3 repo: the addedBy marks still count: half %+v, taken %+v", got["half"], got["taken"])
	}
}

// An adopt or take over pull request Sharko is still working on takes every
// mark off: that is Sharko's own work, not a cut-off one.
func TestClusters_AJoinSharkoIsStillFinishing_TakesEveryMarkOff_LO99_LO110(t *testing.T) {
	srv, h := lo99Server(t, true)
	srv.SetPRTracker(lo110Tracker(t,
		prtracker.PRInfo{PRID: 11, Cluster: "taken", Operation: prtracker.OpAdoptCluster, LastStatus: "merged", FinishAttempts: 1},
		prtracker.PRInfo{PRID: 12, Cluster: "old", Operation: prtracker.OpAdoptCluster, LastStatus: "open"},
	))
	got := lo99List(t, h)
	if got["taken"].Takeover || got["old"].NotOwned {
		t.Errorf("a join Sharko is still finishing kept its mark: taken %+v, old %+v", got["taken"], got["old"])
	}
	if !got["half"].Adopt {
		t.Errorf("a cluster with no tracked pull request lost its mark: half %+v", got["half"])
	}
	if g := lo99One(t, h, "/api/v1/clusters/taken/comparison"); g.Takeover {
		t.Errorf("comparison: taken kept takeover_unfinished while Sharko finishes it")
	}
}

func TestSettleAdoptUnfinished_ClearsEveryMark_LO99_LO110(t *testing.T) {
	c := &models.Cluster{Name: "x", AdoptUnfinished: true, TakeoverUnfinished: true, ConnectionNotOwned: true}
	if !hasUnfinishedMark(&models.Cluster{TakeoverUnfinished: true}) || !hasUnfinishedMark(&models.Cluster{ConnectionNotOwned: true}) {
		t.Fatal("a take over or older join mark alone does not count as a mark")
	}
	clearUnfinishedMarks(c)
	if hasUnfinishedMark(c) {
		t.Errorf("marks left after clearing: %+v", c)
	}
}
