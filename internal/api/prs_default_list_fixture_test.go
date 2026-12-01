package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MoranWeissman/sharko/internal/prtracker"
)

// SERVER-3 and I2-A: the page test in ui/ loads this file, so the page is
// tested against what the handler really sends for the default list, not
// against a row typed by hand. Run with UPDATE_PR_FIXTURE=1 to rewrite it.
const prDefaultListFixture = "../../ui/src/components/__tests__/fixtures/prs-default-list.json"

func TestDefaultPRList_MatchesTheFixtureThePageTestLoads_SERVER3(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	srv := newPrsFilterTestServer(t, []prtracker.PRInfo{
		{PRID: 21, PRUrl: "https://git.example.test/org/repo/pull/21", PRBranch: "sharko/register-gave-up-one", PRTitle: "sharko: register cluster gave-up-one", Operation: "register-cluster", Cluster: "gave-up-one", User: "admin", Source: "api", LastStatus: "merged", GaveUp: true, GaveUpAt: now, CreatedAt: now, LastPolled: now},
		{PRID: 22, PRUrl: "https://git.example.test/org/repo/pull/22", PRBranch: "sharko/remove-closed-one", PRTitle: "sharko: remove cluster closed-one", Operation: "remove-cluster", Cluster: "closed-one", User: "admin", Source: "api", LastStatus: "closed", GaveUp: true, GaveUpAt: now, CreatedAt: now.Add(-time.Minute), LastPolled: now},
		{PRID: 23, PRUrl: "https://git.example.test/org/repo/pull/23", PRBranch: "sharko/register-fine-one", PRTitle: "sharko: register cluster fine-one", Operation: "register-cluster", Cluster: "fine-one", User: "admin", Source: "api", LastStatus: "open", CreatedAt: now.Add(-2 * time.Minute), LastPolled: now},
	})
	rr := httptest.NewRecorder()
	srv.handleListPRs(rr, httptest.NewRequest(http.MethodGet, "/api/v1/prs", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d body=%s", rr.Code, rr.Body.String())
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, rr.Body.Bytes(), "", "  "); err != nil {
		t.Fatal(err)
	}
	pretty.WriteByte('\n')
	path := filepath.FromSlash(prDefaultListFixture)
	if os.Getenv("UPDATE_PR_FIXTURE") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, pretty.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	have, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v (run with UPDATE_PR_FIXTURE=1)", err)
	}
	if !bytes.Equal(have, pretty.Bytes()) {
		t.Fatalf("the default list answer changed; the page test fixture is stale. Run with UPDATE_PR_FIXTURE=1 and look at the diff.\nwant:\n%s\nhave:\n%s", pretty.String(), have)
	}
}
