package api

// PRE-UP-5: the all-clusters upgrade with a broken catalog.yaml answers 502
// catalog_unreadable with one plain sentence, like the one-cluster upgrade.
// It used to answer 502 with no code and the raw
// "reading catalog.yaml: <parser error>".
//
// PRE-UP-6: anything writeUpgradeError does not know goes through the
// cleaned 502 (the raw text goes to the log). A cluster file that does not
// parse, which used to reach that raw path, now has its own 422
// cluster_file_invalid that names the file.

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
)

func TestUpgradeAddonRoute_V4_AllClusters_BrokenCatalog_Is502CatalogUnreadable(t *testing.T) {
	srv, git := newUpgradeWalkServer(t)
	git.files[config.AddonCatalogPath] = []byte("addons: [\n")
	w := postUpgrade(t, srv, "/api/v1/addons/podinfo/upgrade", "operator", map[string]interface{}{"version": "6.8.0"})
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (body=%s)", w.Code, w.Body.String())
	}
	msg, code, _ := decodeErrorBody(t, w)
	if code != CodeCatalogUnreadable {
		t.Errorf("code = %q, want %q", code, CodeCatalogUnreadable)
	}
	want := "Sharko could not read catalog.yaml, so it did not upgrade podinfo to 6.8.0. Nothing was changed. Check that catalog.yaml is in Git and is valid, and that Sharko can reach your Git host, then try again."
	if msg != want {
		t.Errorf("message =\n  %q\nwant\n  %q", msg, want)
	}
	if body := w.Body.String(); strings.Contains(body, "reading catalog.yaml:") || strings.Contains(body, "yaml:") {
		t.Errorf("the parser's words must stay in the log: %s", body)
	}
	if len(git.prs) != 0 {
		t.Errorf("no pull request may be opened, got %v", git.prs)
	}
}

func TestUpgradeAddonRoute_V4_BrokenClusterFile_Is422ClusterFileInvalid(t *testing.T) {
	for _, tc := range []struct {
		name string
		path string
		body map[string]interface{}
	}{
		{"all clusters", "/api/v1/addons/podinfo/upgrade", map[string]interface{}{"version": "6.8.0"}},
		{"one cluster", "/api/v1/addons/podinfo/upgrade", map[string]interface{}{"version": "6.8.0", "cluster": "spoke-2"}},
		{"chosen clusters", "/api/v1/addons/podinfo/upgrade-clusters", map[string]interface{}{"version": "6.8.0", "clusters": []string{"spoke-2"}, "yes": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, git := newUpgradeWalkServer(t)
			git.files["cluster-addons/spoke-2.yaml"] = []byte("addons: [\n")
			w := postUpgrade(t, srv, tc.path, "operator", tc.body)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body=%s)", w.Code, w.Body.String())
			}
			msg, code, _ := decodeErrorBody(t, w)
			if code != CodeClusterFileInvalid {
				t.Errorf("code = %q, want %q", code, CodeClusterFileInvalid)
			}
			want := "cluster-addons/spoke-2.yaml is not a valid cluster file, so Sharko did not upgrade podinfo. Nothing was changed. Fix that file in Git, then try again."
			if msg != want {
				t.Errorf("message =\n  %q\nwant\n  %q", msg, want)
			}
			if body := w.Body.String(); strings.Contains(body, "reading cluster-addons/") || strings.Contains(body, "yaml:") {
				t.Errorf("the parser's words must stay in the log: %s", body)
			}
			if len(git.prs) != 0 {
				t.Errorf("no pull request may be opened, got %v", git.prs)
			}
		})
	}
}

// An error writeUpgradeError does not know is a cleaned 502: the raw text,
// which can carry what the Git host sent back, never reaches the body.
func TestWriteUpgradeError_UnknownError_IsCleaned502(t *testing.T) {
	raw := "committing the upgrade to Git: push to https://x-access-token:not-a-real-token@git.example.com/org/repo.git refused: protected branch"
	rw := httptest.NewRecorder()
	writeUpgradeError(rw, errors.New(raw))
	if rw.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rw.Code)
	}
	body := rw.Body.String()
	for _, leak := range []string{"x-access-token", "not-a-real-token", "git.example.com", "protected branch", "committing the upgrade"} {
		if strings.Contains(body, leak) {
			t.Errorf("the raw error text %q reached the answer: %s", leak, body)
		}
	}
	var got map[string]string
	if err := json.Unmarshal(rw.Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding: %v (%s)", err, body)
	}
	if got["error"] != "Bad Gateway" || got["op"] != "upgrade_addon" {
		t.Errorf("want the cleaned 502 shape (error Bad Gateway, op upgrade_addon), got %v", got)
	}
}
