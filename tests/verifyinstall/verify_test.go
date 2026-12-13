package verifyinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// world is a small pretend Sharko: an HTTP side and a CLI side that share one
// state, so the check can be run end to end without a cluster.
type world struct {
	mu            sync.Mutex
	autoMerge     bool
	inCatalog     bool
	enabled       bool
	neverHealthy  bool
	clusterStatus string // STATUS of cluster "c1"
	baseAddons    int
	cliVersion    string
	srvVersion    string
	failRemove    bool
	failDisable   bool
	holdRemove    bool // review mode: the pull request that removes the add-on is opened and never merged
	log           []string
	stdins        []string
	onPoll        func() // called on every cluster read

	// Review mode (autoMerge false): the CLI returns when a pull request is
	// opened. The change shows on main only after "the person" merged it,
	// which the pretend does after mergeAfter looks at the Sharko.
	pending    []func()
	looks      int
	mergeAfter int
	prs        int
}

// look is called with the lock held on every read of the pretend Sharko. In
// review mode it merges the waiting pull requests after mergeAfter looks.
func (w *world) look() {
	if len(w.pending) == 0 {
		return
	}
	w.looks++
	if w.looks >= w.mergeAfter {
		for _, f := range w.pending {
			f()
		}
		w.pending, w.looks = nil, 0
	}
}

// change applies f at once (auto-merge) or when merged (review) and gives the
// CLI line that names the pull request in review mode.
func (w *world) change(f func(), line string) string {
	if w.autoMerge {
		f()
		return ""
	}
	w.prs++
	w.pending = append(w.pending, f)
	return fmt.Sprintf(line, w.prs)
}

func newWorld() *world {
	return &world{mergeAfter: 2, autoMerge: true, clusterStatus: "Successful", baseAddons: 2, cliVersion: "v4.1.2", srvVersion: "v4.1.2"}
}

func (w *world) addons() int {
	n := w.baseAddons
	if w.enabled {
		n++
	}
	return n
}

func (w *world) exec(_ context.Context, _ time.Duration, stdin string, env []string, name string, args ...string) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.log = append(w.log, name+" "+strings.Join(args, " "))
	if stdin != "" {
		w.stdins = append(w.stdins, stdin)
	}
	if name == "kubectl" {
		if w.enabled {
			return "NAME READY STATUS RESTARTS AGE\npodinfo-abc 1/1 Running 0 1m\n", nil
		}
		return "No resources found in sharko-verify namespace.\n", nil
	}
	// The CLI must always get a login folder of its own.
	hasDir := false
	for _, e := range env {
		if strings.HasPrefix(e, "SHARKO_CONFIG_DIR=") && !strings.HasSuffix(e, "=") {
			hasDir = true
		}
	}
	if !hasDir {
		return "", fmt.Errorf("the CLI ran without SHARKO_CONFIG_DIR")
	}
	switch args[0] {
	case "version":
		return "Sharko CLI: " + w.cliVersion + "\nServer: x\n", nil
	case "login":
		return "Logged in as admin. Token saved to /tmp/x\n", nil
	case "list-clusters":
		w.look()
		return fmt.Sprintf("NAME  STATUS  REGION  ADDONS\nc1    %s  -  %d\n", w.clusterStatus, w.addons()), nil
	case "list-addons":
		w.look()
		out := "NAME  CHART  VERSION\ncert-manager  cert-manager  1.14.5\n"
		if w.inCatalog {
			out += "sharko-verify  podinfo  6.9.0\n"
		}
		return out, nil
	case "add-to-catalog":
		// The real CLI refuses --enable-on without --yes (cmd/sharko/catalog_add.go).
		if hasArg(args, "--enable-on") && !hasArg(args, "--yes") && !hasArg(args, "-y") {
			return "", fmt.Errorf(confirmNoteFormat, argAfter(args, "--enable-on"))
		}
		extra := w.change(func() { w.inCatalog, w.enabled = true, true }, "  Review and merge: https://git.example/pr/%d\n")
		return "Adding sharko-verify to your catalog... done\nsharko-verify added to catalog.yaml and switched on for c1.\n" + extra, nil
	case "disable-addon":
		if w.failDisable {
			return "Disabling sharko-verify on c1... failed\n", fmt.Errorf("exit status 1")
		}
		extra := w.change(func() { w.enabled = false }, "\n  PR: https://git.example/pr/%d (open — merge manually)\n")
		return "Disabling sharko-verify on c1... done\n" + extra, nil
	case "remove-addon":
		if w.failRemove {
			return "Removing addon sharko-verify... failed\n", fmt.Errorf("exit status 1")
		}
		if w.enabled {
			// The server refuses while the add-on is on anywhere (HTTP 409).
			return "Removing addon sharko-verify... failed\n", fmt.Errorf("addon_enabled_on_clusters: HTTP 409")
		}
		if w.holdRemove && !w.autoMerge {
			w.prs++
			return "Removing addon sharko-verify... done\n" + fmt.Sprintf("\n  PR: https://git.example/pr/%d (open — merge manually)\n", w.prs), nil
		}
		extra := w.change(func() { w.inCatalog = false }, "\n  PR: https://git.example/pr/%d (open — merge manually)\n")
		return "Removing addon sharko-verify... done\nAddon sharko-verify removed from the catalog.\n" + extra, nil
	}
	return "", fmt.Errorf("the fake CLI does not know %q", args[0])
}

func (w *world) server(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/health", func(rw http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(rw).Encode(map[string]string{"status": "healthy", "version": w.srvVersion})
	})
	mux.HandleFunc("/api/v1/auth/login", func(rw http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(rw).Encode(map[string]string{"token": "tok-secret-1234567890"})
	})
	mux.HandleFunc("/api/v1/config", func(rw http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer tok-secret-1234567890" {
			rw.WriteHeader(401)
			return
		}
		w.mu.Lock()
		am := w.autoMerge
		w.mu.Unlock()
		json.NewEncoder(rw).Encode(map[string]any{"gitops": map[string]any{"pr_auto_merge": am}})
	})
	mux.HandleFunc("/api/v1/connections", func(rw http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer tok-secret-1234567890" {
			rw.WriteHeader(401)
			return
		}
		w.mu.Lock()
		am := w.autoMerge
		w.mu.Unlock()
		json.NewEncoder(rw).Encode(map[string]any{"active_connection": "main",
			"connections": []map[string]any{{"name": "main", "is_active": true, "gitops": map[string]any{"pr_auto_merge": am}}}})
	})
	mux.HandleFunc("/api/v1/clusters/c1", func(rw http.ResponseWriter, _ *http.Request) {
		if w.onPoll != nil {
			w.onPoll()
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		w.look()
		var addons []map[string]any
		if w.enabled {
			h := "Healthy"
			if w.neverHealthy {
				h = "Progressing"
			}
			addons = append(addons, map[string]any{"addon_name": "sharko-verify", "enabled": true, "argocd_health_status": h})
		}
		json.NewEncoder(rw).Encode(map[string]any{"cluster": map[string]any{"name": "c1"}, "addons": addons})
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func (w *world) config(t *testing.T, ts *httptest.Server) Config {
	return Config{URL: ts.URL, Cluster: "c1", User: "admin", Password: "pa55-w0rd-SECRET", CLI: "sharko",
		DocsRoot: "../../docs/site", WorkDir: t.TempDir(), Exec: w.exec,
		Timeout: 30 * time.Second, ReviewWait: 100 * time.Millisecond,
		Limits: Limits{Preflight: time.Second, Add: time.Second, Runs: 300 * time.Millisecond,
			Remove: time.Second, Gone: 300 * time.Millisecond, Poll: 5 * time.Millisecond}}
}

func (w *world) ran(sub string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, l := range w.log {
		if strings.Contains(l, sub) {
			n++
		}
	}
	return n
}

func TestHappyPath(t *testing.T) {
	w := newWorld()
	ts := w.server(t)
	var out bytes.Buffer
	cfg := w.config(t, ts)
	if err := Run(context.Background(), cfg, &out); err != nil {
		t.Fatalf("Run: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "Your Sharko install works: it added a test add-on to c1, saw it run, and removed it.\n") {
		t.Fatalf("the one-line result is missing:\n%s", out.String())
	}
	if w.inCatalog || w.enabled {
		t.Fatalf("something is left: inCatalog=%v enabled=%v", w.inCatalog, w.enabled)
	}
	// The password goes to the login on stdin, never on a command line, never in the output.
	for _, l := range w.log {
		if strings.Contains(l, cfg.Password) {
			t.Fatalf("the password is on a command line: %s", l)
		}
	}
	if len(w.stdins) != 1 || w.stdins[0] != cfg.Password+"\n" {
		t.Fatalf("the password should be typed once on stdin, got %d stdin(s)", len(w.stdins))
	}
	if strings.Contains(out.String(), cfg.Password) || strings.Contains(out.String(), "tok-secret") {
		t.Fatalf("a secret is in the output:\n%s", out.String())
	}
	// No kube settings given: kubectl is never run.
	if w.ran("kubectl") != 0 {
		t.Fatal("kubectl ran without a kube context")
	}
	// The add-on is added and removed once each, from the docs block's words.
	if w.ran("add-to-catalog sharko-verify --chart podinfo --repo https://stefanprodan.github.io/podinfo --version") != 1 {
		t.Fatalf("add-to-catalog did not run once with the docs' words:\n%s", strings.Join(w.log, "\n"))
	}
	// No clean-up run after a clean pass: one disable, one remove.
	if w.ran("disable-addon") != 1 || w.ran("remove-addon") != 1 {
		t.Fatalf("disable/remove should run once each:\n%s", strings.Join(w.log, "\n"))
	}
}

func TestInputsAreRequired(t *testing.T) {
	cases := []struct {
		name string
		mod  func(*Config)
		want string
	}{
		{"url", func(c *Config) { c.URL = "" }, "Set SHARKO_URL to your Sharko address."},
		{"cluster", func(c *Config) { c.Cluster = "" }, "Set VERIFY_CLUSTER"},
		{"user", func(c *Config) { c.User = "" }, "Set SHARKO_VERIFY_USER and SHARKO_VERIFY_PASSWORD"},
		{"password", func(c *Config) { c.Password = "" }, "Set SHARKO_VERIFY_USER and SHARKO_VERIFY_PASSWORD"},
	}
	for _, c := range cases {
		w := newWorld()
		ts := w.server(t)
		cfg := w.config(t, ts)
		c.mod(&cfg)
		err := Run(context.Background(), cfg, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
		if len(w.log) != 0 {
			t.Errorf("%s: something ran before the inputs were checked: %v", c.name, w.log)
		}
	}
}

func TestUnknownClusterStopsBeforeAddingAnything(t *testing.T) {
	w := newWorld()
	w.clusterStatus = "Failed"
	ts := w.server(t)
	cfg := w.config(t, ts)
	var out bytes.Buffer
	err := Run(context.Background(), cfg, &out)
	if err == nil || !strings.Contains(err.Error(), "Cluster c1 is not connected in Sharko. Fix that first (see Clusters), then run this again.") {
		t.Fatalf("wrong error: %v", err)
	}
	if w.ran("add-to-catalog") != 0 || w.ran("disable-addon") != 0 || w.ran("remove-addon") != 0 {
		t.Fatalf("preflight failed but something was changed:\n%s", strings.Join(w.log, "\n"))
	}
	cfg.Cluster = "nope"
	err = Run(context.Background(), cfg, &out)
	if err == nil || !strings.Contains(err.Error(), "the cluster is not in the list") {
		t.Fatalf("wrong error for an unknown name: %v", err)
	}
}

func TestOldEntryIsRefusedOrCleaned(t *testing.T) {
	w := newWorld()
	w.inCatalog = true
	ts := w.server(t)
	cfg := w.config(t, ts)
	err := Run(context.Background(), cfg, &bytes.Buffer{})
	want := "An add-on called sharko-verify is already in your catalog. An earlier check did not finish. Remove it with: sharko remove-addon sharko-verify --confirm"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("wrong error: %v", err)
	}
	if w.ran("add-to-catalog") != 0 || w.ran("remove-addon") != 0 {
		t.Fatalf("the old entry was touched without VERIFY_CLEAN_OLD:\n%s", strings.Join(w.log, "\n"))
	}
	cfg.CleanOld = true
	var out bytes.Buffer
	if err := Run(context.Background(), cfg, &out); err != nil {
		t.Fatalf("with VERIFY_CLEAN_OLD: %v\n%s", err, out.String())
	}
	if w.inCatalog {
		t.Fatal("something is left")
	}
}

func TestNeverHealthyFailsAndStillCleansUp(t *testing.T) {
	w := newWorld()
	w.neverHealthy = true
	ts := w.server(t)
	cfg := w.config(t, ts)
	var out bytes.Buffer
	err := Run(context.Background(), cfg, &out)
	var se *StepError
	if err == nil || !strings.Contains(err.Error(), "Step 4 (It runs) failed.") || !strings.Contains(err.Error(), `health is "Progressing"`) {
		t.Fatalf("wrong error: %v", err)
	}
	_ = se
	if w.inCatalog || w.enabled {
		t.Fatalf("clean-up did not run: inCatalog=%v enabled=%v\n%s", w.inCatalog, w.enabled, out.String())
	}
	if strings.Contains(out.String(), "by hand") {
		t.Fatalf("clean-up worked, so no by-hand text is expected:\n%s", out.String())
	}
}

func TestCleanupThatFailsPrintsTheTwoCommands(t *testing.T) {
	w := newWorld()
	w.neverHealthy = true
	w.failRemove = true
	ts := w.server(t)
	var out bytes.Buffer
	err := Run(context.Background(), w.config(t, ts), &out)
	if err == nil {
		t.Fatal("expected a failure")
	}
	for _, want := range []string{"sharko disable-addon c1 sharko-verify --yes", "sharko remove-addon sharko-verify --confirm"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	// Each is tried once in clean-up.
	if w.ran("disable-addon") != 1 || w.ran("remove-addon") != 1 {
		t.Fatalf("clean-up should try each once:\n%s", strings.Join(w.log, "\n"))
	}
}

func TestStoppedRunStillCleansUp(t *testing.T) {
	w := newWorld()
	w.neverHealthy = true
	ts := w.server(t)
	cfg := w.config(t, ts)
	cfg.Limits.Runs = 10 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	w.onPoll = func() { cancel() } // the person presses Ctrl-C while step 4 waits
	var out bytes.Buffer
	err := Run(ctx, cfg, &out)
	if err == nil {
		t.Fatal("expected a failure")
	}
	if w.inCatalog || w.enabled {
		t.Fatalf("a stopped run left the add-on: inCatalog=%v enabled=%v\n%s", w.inCatalog, w.enabled, out.String())
	}
}

func TestAutoMergeOffSaysSoOnce(t *testing.T) {
	w := newWorld()
	w.autoMerge = false
	ts := w.server(t)
	var out bytes.Buffer
	if err := Run(context.Background(), w.config(t, ts), &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if n := strings.Count(out.String(), "Your Sharko asks for a review of every change. This check opens pull requests; merge each one in your Git host. It waits up to "); n != 1 {
		t.Fatalf("the review sentence should show once, shows %d times:\n%s", n, out.String())
	}
	w2 := newWorld()
	ts2 := w2.server(t)
	out.Reset()
	_ = Run(context.Background(), w2.config(t, ts2), &out)
	if strings.Contains(out.String(), "asks for a review") {
		t.Fatal("the review sentence shows although auto-merge is on")
	}
}

// With a review, the CLI returns when the pull request is opened. The check
// must wait for the merge before it removes the add-on (the server answers 409
// while the add-on is still on), and it must show each pull request link.
func TestReviewModeWaitsForTheMergeAndShowsTheLinks(t *testing.T) {
	w := newWorld()
	w.autoMerge = false
	ts := w.server(t)
	var out bytes.Buffer
	cfg := w.config(t, ts)
	cfg.ReviewWait = 5 * time.Second
	cfg.Limits.Remove, cfg.Limits.Runs, cfg.Limits.Gone = 5*time.Second, 5*time.Second, 5*time.Second
	if err := Run(context.Background(), cfg, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if w.inCatalog || w.enabled {
		t.Fatalf("something is left: inCatalog=%v enabled=%v", w.inCatalog, w.enabled)
	}
	if w.ran("remove-addon") != 1 || w.ran("disable-addon") != 1 {
		t.Fatalf("each should run once (no clean-up needed):\n%s", strings.Join(w.log, "\n"))
	}
	for _, link := range []string{"https://git.example/pr/1", "https://git.example/pr/2", "https://git.example/pr/3"} {
		if !strings.Contains(out.String(), link) {
			t.Fatalf("the output does not show %s:\n%s", link, out.String())
		}
	}
}

// A review that nobody merges: the check says so, and the clean-up does not
// pretend. The add-on stays switched on, so remove is refused (409).
func TestReviewNeverMergedFailsWithASentence(t *testing.T) {
	w := newWorld()
	w.autoMerge = false
	w.mergeAfter = 1 << 30
	ts := w.server(t)
	var out bytes.Buffer
	err := Run(context.Background(), w.config(t, ts), &out)
	if err == nil {
		t.Fatal("expected a failure when nobody merges")
	}
	if !strings.Contains(out.String(), "https://git.example/pr/1") {
		t.Fatalf("the open pull request is not shown:\n%s", out.String())
	}
}

func TestVersionMismatchWarnsButGoesOn(t *testing.T) {
	w := newWorld()
	w.cliVersion = "v4.0.9"
	ts := w.server(t)
	var out bytes.Buffer
	if err := Run(context.Background(), w.config(t, ts), &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "Warning: the CLI is version v4.0.9 and your Sharko is version v4.1.2.") {
		t.Fatalf("no warning:\n%s", out.String())
	}
}

func TestKubectlOnlyWithAContextAndNeverTheDefault(t *testing.T) {
	w := newWorld()
	ts := w.server(t)
	cfg := w.config(t, ts)
	cfg.KubeContext = "kind-x"
	if err := Run(context.Background(), cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if w.ran("kubectl --context kind-x --request-timeout 30s get pods -n sharko-verify") == 0 {
		t.Fatalf("kubectl did not run with the context:\n%s", strings.Join(w.log, "\n"))
	}
	for _, l := range w.log {
		if strings.HasPrefix(l, "kubectl") && !strings.Contains(l, "--context kind-x") {
			t.Fatalf("a kubectl call without the named context: %s", l)
		}
		if strings.HasPrefix(l, "kubectl") && !strings.Contains(l, " get pods ") {
			t.Fatalf("kubectl may only read pods: %s", l)
		}
	}
}

func TestStepTimesOut(t *testing.T) {
	w := newWorld()
	w.neverHealthy = true
	ts := w.server(t)
	cfg := w.config(t, ts)
	t0 := time.Now()
	err := Run(context.Background(), cfg, &bytes.Buffer{})
	if err == nil || time.Since(t0) > 5*time.Second {
		t.Fatalf("expected a quick failure, got %v after %s", err, time.Since(t0))
	}
}

// confirmNoteFormat is the sentence the real CLI gives when --enable-on has no
// --yes. TestSentencesAreTheCLIs pins it to cmd/sharko/catalog_add.go.
const confirmNoteFormat = "this also switches the addon on for %s, which changes what runs on a real cluster. Run it again with --yes to confirm."

func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func argAfter(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// The sentences the check looks for are the ones the CLI prints. If the CLI
// changes one, this fails and someone looks at it on purpose.
func TestSentencesAreTheCLIs(t *testing.T) {
	pins := map[string][]string{
		"../../cmd/sharko/catalog_add.go": {addedFormat + `\n`, confirmNoteFormat},
		"../../cmd/sharko/addon_v4.go":    {strings.Replace(disablingStart, "...", "... ", 1), strings.Replace(removingStart, "...", "... ", 1)},
		"../../cmd/sharko/login.go":       {"Logged in as %s."},
	}
	for file, words := range pins {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range words {
			if !strings.Contains(string(b), w) {
				t.Errorf("%s no longer holds %q. The check looks for it word for word.", file, w)
			}
		}
	}
}

func TestParseClustersAndPods(t *testing.T) {
	rows := parseClusters("NAME     STATUS           REGION  ADDONS\nprod  not managed yet  -  0\nc1  Successful  eu-west-1  3\n")
	if rows["c1"].Status != "Successful" || rows["c1"].Addons != 3 || rows["prod"].Status != "not managed yet" {
		t.Fatalf("parse: %+v", rows)
	}
	if podsReady("NAME READY STATUS\na 0/1 Running\n") == "" || podsReady("NAME READY STATUS\na 1/1 Pending\n") == "" {
		t.Fatal("a pod that is not ready passed")
	}
	if podsReady("NAME READY STATUS\na 1/1 Running\n") != "" {
		t.Fatal("a ready pod failed")
	}
}

// The main run stops while the add-on is still on (it never became healthy),
// in review mode. Clean-up opens the pull request that switches it off, and
// must wait for the merge before it removes the add-on: the server answers 409
// while the add-on is on. Without the wait the add-on stays in the catalog.
func TestReviewCleanupWaitsForTheMergeAndThenRemoves(t *testing.T) {
	w := newWorld()
	w.autoMerge = false
	w.neverHealthy = true
	ts := w.server(t)
	var out bytes.Buffer
	err := Run(context.Background(), w.config(t, ts), &out)
	if err == nil || !strings.Contains(err.Error(), "Step 4 (It runs) failed.") {
		t.Fatalf("wrong error: %v", err)
	}
	if w.inCatalog || w.enabled {
		t.Fatalf("clean-up did not wait for the merge and remove: inCatalog=%v enabled=%v\n%s", w.inCatalog, w.enabled, out.String())
	}
	if !strings.Contains(out.String(), "Clean-up: waiting for the pull request that switches sharko-verify off to be merged") {
		t.Fatalf("clean-up did not say it is waiting for a merge:\n%s", out.String())
	}
	if strings.Contains(out.String(), "by hand") {
		t.Fatalf("clean-up worked, so no by-hand text is expected:\n%s", out.String())
	}
}

// When clean-up opened the remove pull request and nobody merged it, the user
// is told to merge it, not to run the two commands again.
func TestReviewCleanupWithAnUnmergedRemovePRSaysMergeIt(t *testing.T) {
	w := newWorld()
	w.autoMerge = false
	w.neverHealthy = true
	w.holdRemove = true
	ts := w.server(t)
	var out bytes.Buffer
	if err := Run(context.Background(), w.config(t, ts), &out); err == nil {
		t.Fatal("expected a failure")
	}
	if !strings.Contains(out.String(), "Merge this pull request: https://git.example/pr/") {
		t.Fatalf("no merge-this-pull-request line:\n%s", out.String())
	}
	if strings.Contains(out.String(), "Run these two commands by hand") {
		t.Fatalf("the two commands are shown although a pull request waits:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "waiting for the pull request that removes sharko-verify to be merged") {
		t.Fatalf("clean-up did not say it waits for the remove merge:\n%s", out.String())
	}
}
