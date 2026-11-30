package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// EP3-DRYRUN-FIXES call 11 (findings 10 and 28): the unregister-consequences
// words. Proper singular and plural, never owned by "", the CLI command
// instead of an HTTP call, and only files that are really in the repo.

func getConsequences(t *testing.T, gp *takeoverFakeGP, secrets []*corev1.Secret) (UnregisterConsequencesResponse, string) {
	t.Helper()
	_, router, _ := takeoverTestServer(t, gp, secrets, fakeAppSetReader{})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodGet, "/api/v1/clusters/prod-eu/unregister/consequences", "operator", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("consequences: got %d (body=%s)", w.Code, w.Body.String())
	}
	var resp UnregisterConsequencesResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return resp, w.Body.String()
}

func consequenceByID(resp UnregisterConsequencesResponse, id string) *UnregisterConsequence {
	for i := range resp.Consequences {
		if resp.Consequences[i].ID == id {
			return &resp.Consequences[i]
		}
	}
	return nil
}

// bannedUnregisterWording is wording the page must never show again.
var bannedUnregisterWording = []string{
	"thing(s)",
	"Application(s)",
	`owned by ""`,
	`owned by \"\"`,
	"send DELETE",
	"cannot be undone",
	"stays exactly as it is",
}

func assertNoBannedUnregisterWording(t *testing.T, body string) {
	t.Helper()
	for _, bad := range bannedUnregisterWording {
		if strings.Contains(body, bad) {
			t.Errorf("the consequences page still says %q: %s", bad, body)
		}
	}
}

func TestUnregisterConsequences_ConfirmationNamesTheCLICommand(t *testing.T) {
	resp, body := getConsequences(t, newTakeoverFakeGP(), []*corev1.Secret{takenOverSecret()})
	if want := "Nothing here has happened yet. To go ahead, run: sharko remove-cluster prod-eu --yes. To take the cluster out of Sharko but keep its ArgoCD connection, add --cleanup=git."; resp.ConfirmationRequired != want {
		t.Errorf("confirmation_required:\n got %q\nwant %q", resp.ConfirmationRequired, want)
	}
	if want := `DELETE /api/v1/clusters/prod-eu with "yes": true in the body. Add "cleanup": "git" to keep its ArgoCD connection.`; resp.ConfirmationAPI != want {
		t.Errorf("confirmation_api:\n got %q\nwant %q", resp.ConfirmationAPI, want)
	}
	c := consequenceByID(resp, "argocd-connection")
	// The exact sentences, written out here. Comparing to the constants let
	// a changed constant pass; this does not.
	wantDetail := "Sharko owns this cluster's connection, so a full removal deletes it from ArgoCD once the pull request is merged. Nothing changes on the connection before that."
	wantMeans := "ArgoCD stops being able to reach the cluster. Anything ArgoCD is deploying there goes to an unknown state, and other tools that rely on that same connection lose it too. " +
		"If you only want the cluster out of Sharko, keep the connection. ArgoCD keeps it, and Sharko only takes its own label off it."
	if c == nil {
		t.Fatal("no argocd-connection consequence")
	}
	if c.Detail != wantDetail {
		t.Errorf("argocd-connection detail:\n got %q\nwant %q", c.Detail, wantDetail)
	}
	if c.WhatItMeans != wantMeans {
		t.Errorf("argocd-connection what_it_means:\n got %q\nwant %q", c.WhatItMeans, wantMeans)
	}
	// UI-3: the web page shows this sentence too, where keeping the
	// connection is a box to tick, not a CLI flag.
	if strings.Contains(c.WhatItMeans, "in the CLI") {
		t.Errorf("argocd-connection what_it_means names a CLI flag: %q", c.WhatItMeans)
	}
	assertNoBannedUnregisterWording(t, body)
}

// UI-3: a removal that keeps the connection (the web page's "Keep this
// cluster's connection in ArgoCD" box sends cleanup=git) must not be told
// the connection gets deleted.
func TestUnregisterConsequences_KeepTheConnection_SaysItStays_UI3(t *testing.T) {
	for _, cleanup := range []string{"git", "none"} {
		t.Run(cleanup, func(t *testing.T) {
			_, router, _ := takeoverTestServer(t, newTakeoverFakeGP(), []*corev1.Secret{takenOverSecret()}, fakeAppSetReader{})
			w := httptest.NewRecorder()
			router.ServeHTTP(w, roleReq(http.MethodGet, "/api/v1/clusters/prod-eu/unregister/consequences?cleanup="+cleanup, "operator", nil))
			if w.Code != http.StatusOK {
				t.Fatalf("consequences: got %d (body=%s)", w.Code, w.Body.String())
			}
			var resp UnregisterConsequencesResponse
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode: %v", err)
			}
			c := consequenceByID(resp, "argocd-connection")
			if c == nil {
				t.Fatal("no argocd-connection consequence")
			}
			if want := "Its ArgoCD connection stays"; c.Title != want {
				t.Errorf("title = %q, want %q", c.Title, want)
			}
			if want := "You chose to keep this cluster's connection, so ArgoCD keeps it. Once the pull request is merged, Sharko only takes its own label off it."; c.Detail != want {
				t.Errorf("detail:\n got %q\nwant %q", c.Detail, want)
			}
			if want := "ArgoCD keeps reaching the cluster, and what it runs there keeps running. Sharko stops managing the cluster."; c.WhatItMeans != want {
				t.Errorf("what_it_means:\n got %q\nwant %q", c.WhatItMeans, want)
			}
			if c.Severity != "info" {
				t.Errorf("severity = %q, want info", c.Severity)
			}
			carried := consequenceByID(resp, "carried-over-labels")
			if carried == nil {
				t.Fatal("no carried-over-labels consequence")
			}
			if want := "The labels carried over from the previous owner stay"; carried.Title != want {
				t.Errorf("carried title = %q, want %q", carried.Title, want)
			}
			if want := "The connection is kept, so these labels stay on it, and anything that picks clusters using them keeps finding this cluster."; carried.WhatItMeans != want {
				t.Errorf("carried what_it_means:\n got %q\nwant %q", carried.WhatItMeans, want)
			}
			body := w.Body.String()
			for _, bad := range []string{"gets deleted", "deletes it from ArgoCD", "go with it", "If the connection is deleted", "will stop finding this cluster"} {
				if strings.Contains(body, bad) {
					t.Errorf("a removal that keeps the connection is told %q: %s", bad, body)
				}
			}
			if cleanup == "none" {
				if g := consequenceByID(resp, "git-record"); g == nil || g.Detail != "A pull request removes this cluster from the fleet record. Any other files of its own stay in the repo." {
					t.Errorf("git-record for cleanup=none: %+v", g)
				}
			}
		})
	}
}

func TestUnregisterConsequences_UnknownCleanupIsRefused_UI3(t *testing.T) {
	_, router, _ := takeoverTestServer(t, newTakeoverFakeGP(), []*corev1.Secret{takenOverSecret()}, fakeAppSetReader{})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodGet, "/api/v1/clusters/prod-eu/unregister/consequences?cleanup=some", "operator", nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("got %d, want 400 (body=%s)", w.Code, w.Body.String())
	}
	if want := `cleanup must be all, git or none, not \"some\".`; !strings.Contains(w.Body.String(), want) {
		t.Errorf("body = %s, want it to carry %s", w.Body.String(), want)
	}
}

func TestUnregisterConsequences_ConnectionWithNoOwnerLabel(t *testing.T) {
	plain := brownfieldSecret("prod-eu", map[string]string{"env": "prod"}, nil)
	resp, body := getConsequences(t, newTakeoverFakeGP(), []*corev1.Secret{plain})
	c := consequenceByID(resp, "argocd-connection")
	if c == nil || c.Detail != "This cluster's connection has no owner label, so it does not belong to Sharko." {
		t.Fatalf("argocd-connection consequence: %+v", c)
	}
	assertNoBannedUnregisterWording(t, body)
}

func TestUnregisterConsequences_NamesOnlyFilesThatExist(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"no files of its own", nil,
			"A pull request removes this cluster from the fleet record. It has no other files of its own in the repo."},
		{"only the addon-assignment file", map[string]string{orchestrator.V4ClustersDir + "/prod-eu.yaml": "addons: {}\n"},
			"A pull request removes this cluster from the fleet record and deletes its addon-assignment file."},
		{"one values file, no addon-assignment file", map[string]string{orchestrator.V4ClusterValuesDir + "/prod-eu/logging.yaml": "a: 1\n"},
			"A pull request removes this cluster from the fleet record and deletes its 1 per-cluster Helm values file."},
		{"both", map[string]string{
			orchestrator.V4ClustersDir + "/prod-eu.yaml":                 "addons: {}\n",
			orchestrator.V4ClusterValuesDir + "/prod-eu/logging.yaml":    "a: 1\n",
			orchestrator.V4ClusterValuesDir + "/prod-eu/monitoring.yaml": "a: 1\n",
			orchestrator.V4ClusterValuesDir + "/other/logging.yaml":      "a: 1\n",
		}, "A pull request removes this cluster from the fleet record and deletes its addon-assignment file and its 2 per-cluster Helm values files."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gp := newTakeoverFakeGP()
			for p, b := range tc.files {
				gp.files[p] = []byte(b)
			}
			resp, _ := getConsequences(t, gp, []*corev1.Secret{takenOverSecret()})
			c := consequenceByID(resp, "git-record")
			if c == nil || c.Detail != tc.want {
				t.Fatalf("git-record:\n got %+v\nwant %q", c, tc.want)
			}
		})
	}
}

func TestUnregisterConsequences_V3ValuesFileOnlyWhenThere(t *testing.T) {
	gp := newTakeoverFakeGP()
	delete(gp.files, orchestrator.BootstrapRootAppPath) // v3
	resp, _ := getConsequences(t, gp, []*corev1.Secret{takenOverSecret()})
	if c := consequenceByID(resp, "git-record"); c == nil || c.Detail != "A pull request removes this cluster from the fleet record. It has no other files of its own in the repo." {
		t.Fatalf("v3, no values file: %+v", c)
	}
	gp.files["configuration/addons-clusters-values/prod-eu.yaml"] = []byte("a: 1\n")
	resp, _ = getConsequences(t, gp, []*corev1.Secret{takenOverSecret()})
	if c := consequenceByID(resp, "git-record"); c == nil || c.Detail != "A pull request removes this cluster from the fleet record and deletes its values file." {
		t.Fatalf("v3, values file there: %+v", c)
	}
}

func TestUnregisterConsequences_GitUnreadable_GeneralWording(t *testing.T) {
	if got, want := unregisterGitRecordDetail(true, clusterRepoFiles{}, ""), "A pull request removes this cluster from the fleet record and deletes any files of its own it has in the repo."; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestUnregisterConsequences_SingularAndPlural(t *testing.T) {
	if got, want := unregisterRunningAppsTitle(1), "1 ArgoCD Application is deployed there right now"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	if got, want := unregisterRunningAppsTitle(3), "3 ArgoCD Applications are deployed there right now"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	// LO-96: the count names what it counts (warnings), and says how many
	// things the list holds when that is a different number.
	if got, want := unregisterSummary("prod-eu", 1, 1), "Unregistering prod-eu has 1 warning to read carefully first. Nothing has been changed yet."; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	if got, want := unregisterSummary("prod-eu", 2, 2), "Unregistering prod-eu has 2 warnings to read carefully first. Nothing has been changed yet."; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	if got, want := unregisterSummary("prod-eu", 1, 4), "Unregistering prod-eu has 1 warning to read carefully first, out of the 4 things listed below. Nothing has been changed yet."; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	if got, want := unregisterSummary("prod-eu", 0, 3), "Unregistering prod-eu looks straightforward — read the list below, then confirm."; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	for _, s := range []string{unregisterSummary("prod-eu", 1, 4), unregisterSummary("prod-eu", 2, 2)} {
		if strings.Contains(s, "worth reading") {
			t.Errorf("the old count wording is back: %q", s)
		}
	}
	if got, want := unregisterForeignConnectionDetail("argocd-cli"), `This cluster's connection is marked as owned by "argocd-cli", not by Sharko.`; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

// Walk 8, L11: a removal check on a cluster nobody has ever heard of said
// "looks straightforward" and gave a remove command for it.
func TestUnregisterConsequences_UnknownCluster_Is404WithPlainSentence(t *testing.T) {
	gp := newTakeoverFakeGP()
	_, router, _ := takeoverTestServer(t, gp, []*corev1.Secret{takenOverSecret()}, fakeAppSetReader{})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodGet, "/api/v1/clusters/ghost-cluster/unregister/consequences", "operator", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("got %d, want 404 (body=%s)", w.Code, w.Body.String())
	}
	want := UnregisterUnknownClusterMessage("ghost-cluster")
	if !strings.Contains(w.Body.String(), strings.ReplaceAll(want, `"`, `\"`)) {
		t.Fatalf("body %q does not carry the sentence %q", w.Body.String(), want)
	}
	if strings.Contains(w.Body.String(), "looks straightforward") {
		t.Fatal("the old claim is back")
	}
}

// LO-96, through the endpoint: the summary's numbers are the numbers of the
// list the same answer carries — the warnings, and every item when the list
// also holds plain notes.
func TestUnregisterConsequences_SummaryCountsMatchTheList(t *testing.T) {
	resp, _ := getConsequences(t, newTakeoverFakeGP(), []*corev1.Secret{takenOverSecret()})
	warn := 0
	for _, c := range resp.Consequences {
		if c.Severity == "warning" {
			warn++
		}
	}
	if warn == 0 || warn == len(resp.Consequences) {
		t.Fatalf("this fixture must mix warnings and notes to test the count: %d warnings of %d", warn, len(resp.Consequences))
	}
	want := fmt.Sprintf("Unregistering prod-eu has %s to read carefully first, out of the %d things listed below. Nothing has been changed yet.",
		plural(warn, "warning", "warnings"), len(resp.Consequences))
	if resp.Summary != want {
		t.Errorf("summary:\n got %q\nwant %q", resp.Summary, want)
	}
}
