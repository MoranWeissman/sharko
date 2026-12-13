// Package verifyinstall is the "check your install" run: it adds one small
// test add-on (sharko-verify) to a cluster of the user's own Sharko, waits
// until Sharko says it runs, and removes it again.
//
// The commands come from the marked blocks of
// docs/site/getting-started/check-your-install.md (through tests/install/docsteps),
// so the page and the check cannot drift apart. It has no build tag, so its
// unit tests run in a plain `go test ./...`. It is a separate package from
// tests/install on purpose: a user's run never pulls in kind or the harness.
package verifyinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/tests/install/docsteps"
)

// AddonName is the test add-on. A name no user has.
const AddonName = "sharko-verify"

// Sentences the check looks for. The first two are copied from cmd/sharko; a
// test in this package reads the CLI's source and fails when one changes, so
// someone looks at it on purpose.
const (
	addedFormat    = "%s added to catalog.yaml and switched on for %s."
	disablingStart = "Disabling %s on %s..."
	removingStart  = "Removing addon %s..."
	loggedInStart  = "Logged in as %s."
)

// Exec runs one program with a time limit and returns what it printed (stdout
// and stderr together). A test gives its own; the real one runs the program.
type Exec func(ctx context.Context, timeout time.Duration, stdin string, env []string, name string, args ...string) (string, error)

// Limits are the time limits of the steps.
type Limits struct {
	Preflight time.Duration
	Add       time.Duration
	Runs      time.Duration
	Remove    time.Duration
	Gone      time.Duration
	Poll      time.Duration // how often a waiting check looks again
}

// DefaultLimits are the limits the page promises.
func DefaultLimits() Limits {
	return Limits{Preflight: time.Minute, Add: 2 * time.Minute, Runs: 5 * time.Minute,
		Remove: 2 * time.Minute, Gone: 4 * time.Minute, Poll: 3 * time.Second}
}

// Config is everything a run needs. Secrets come from the environment, never
// from argv.
type Config struct {
	URL      string // SHARKO_URL
	Cluster  string // VERIFY_CLUSTER
	User     string // SHARKO_VERIFY_USER
	Password string // SHARKO_VERIFY_PASSWORD

	CLI         string // SHARKO_CLI, default "sharko"
	KubeContext string // VERIFY_KUBECONTEXT: only used when given
	Kubeconfig  string // a kubeconfig file (the suite's own); wins over KubeContext
	Timeout     time.Duration
	ReviewWait  time.Duration // how long to wait for each pull request a person must merge
	CleanOld    bool          // VERIFY_CLEAN_OLD=1

	DocsRoot string // docs/site of a checkout
	WorkDir  string // where the temporary CLI folder goes (default _dist/verify under the checkout)

	Exec   Exec
	HTTP   *http.Client
	Limits Limits
}

// env reads one name through getenv, or straight from the process
// environment when getenv is nil.
func env(getenv func(string) string, name string) string {
	if getenv == nil {
		return os.Getenv(name)
	}
	return getenv(name)
}

// ConfigFromEnv reads the settings from the environment.
func ConfigFromEnv(getenv func(string) string) Config {
	c := Config{
		URL: strings.TrimRight(strings.TrimSpace(env(getenv, "SHARKO_URL")), "/"), Cluster: strings.TrimSpace(env(getenv, "VERIFY_CLUSTER")),
		User: env(getenv, "SHARKO_VERIFY_USER"), Password: env(getenv, "SHARKO_VERIFY_PASSWORD"),
		CLI: env(getenv, "SHARKO_CLI"), KubeContext: strings.TrimSpace(env(getenv, "VERIFY_KUBECONTEXT")),
		CleanOld: env(getenv, "VERIFY_CLEAN_OLD") == "1",
	}
	if d, err := time.ParseDuration(env(getenv, "VERIFY_TIMEOUT")); err == nil && d > 0 {
		c.Timeout = d
	}
	if d, err := time.ParseDuration(env(getenv, "VERIFY_REVIEW_WAIT")); err == nil && d > 0 {
		c.ReviewWait = d
	}
	return c
}

// StepError is a failed step, in the words the user sees.
type StepError struct {
	N        int
	Step     string
	Expected string
	Seen     string
	Page     string
}

func (e *StepError) Error() string {
	return fmt.Sprintf("Step %d (%s) failed.\n  Expected: %s\n  Seen:     %s\n  Read:     %s", e.N, e.Step, e.Expected, e.Seen, e.Page)
}

// Pages a user can read for a problem.
const (
	pageClusters = "docs/site/user-guide/clusters.md (Clusters)"
	pageAddons   = "docs/site/user-guide/addons.md (Add-ons)"
	pageCLI      = "docs/site/cli/commands.md (CLI commands)"
	pageThis     = "docs/site/getting-started/check-your-install.md (Check your install)"
)

type run struct {
	cfg  Config
	out  io.Writer
	docs *docsteps.Docs
	ctx  context.Context

	cliDir   string
	token    string // API token, from a login of our own (for read-only API calls)
	started  time.Time
	deadline time.Time

	autoMerge  bool
	addonsAt1  int // ADDONS of the cluster in step 1
	added      bool
	disabled   bool
	removed    bool
	removePR   string // the link of the pull request that removes the add-on, when one was opened and shown
	hidden     []string
	manualDone bool
}

// Run does the whole check. It returns nil when every step passed and the
// test add-on is gone again. It prints one line per step, and one last line.
func Run(ctx context.Context, cfg Config, out io.Writer) (err error) {
	cfg, err = withDefaults(cfg)
	if err != nil {
		return err
	}
	r := &run{cfg: cfg, out: out, ctx: ctx, started: time.Now()}
	r.deadline = r.started.Add(cfg.Timeout)
	if cfg.Password != "" {
		r.hidden = append(r.hidden, cfg.Password)
	}
	d, probs := docsteps.Load(cfg.DocsRoot, docsteps.Manifest)
	if len(probs) > 0 {
		var b strings.Builder
		for _, p := range probs {
			b.WriteString("  " + p.Error() + "\n")
		}
		return fmt.Errorf("the docs blocks the check runs are not ready (%d problem(s)). Run it from a checkout that matches your Sharko version:\n%s", len(probs), b.String())
	}
	r.docs = d
	if err := os.MkdirAll(cfg.WorkDir, 0o750); err != nil {
		return err
	}
	r.cliDir, err = os.MkdirTemp(cfg.WorkDir, "cli-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(r.cliDir)

	defer func() {
		// Clean-up always runs, also when a step failed or the run was stopped.
		if r.added && err != nil {
			r.cleanup()
		}
		if err != nil {
			err = errors.New(r.redact(err.Error()))
		}
	}()

	steps := []struct {
		name string
		fn   func() error
	}{
		{"Preflight", r.preflight},
		{"Review setting", r.reviewSetting},
		{"Add and turn on", r.addAndEnable},
		{"It runs", r.itRuns},
		{"Turn off and remove", r.turnOffAndRemove},
		{"Nothing left", r.nothingLeft},
	}
	for i, s := range steps {
		if r.ctx.Err() != nil {
			return &StepError{N: i + 1, Step: s.name, Expected: "the check runs to the end", Seen: "the check was stopped", Page: pageThis}
		}
		t0 := time.Now()
		if err = s.fn(); err != nil {
			var se *StepError
			if errors.As(err, &se) {
				se.N, se.Step = i+1, s.name
			}
			return err
		}
		fmt.Fprintf(r.out, "[%d/%d] %s ... ok (%s)\n", i+1, len(steps), s.name, time.Since(t0).Round(time.Second))
	}
	fmt.Fprintf(r.out, "Your Sharko install works: it added a test add-on to %s, saw it run, and removed it.\n", cfg.Cluster)
	return nil
}

func withDefaults(c Config) (Config, error) {
	if c.URL == "" {
		return c, errors.New("Set SHARKO_URL to your Sharko address.")
	}
	if c.Cluster == "" {
		return c, errors.New("Set VERIFY_CLUSTER to a cluster that is already registered in your Sharko.")
	}
	if c.User == "" || c.Password == "" {
		return c, errors.New("Set SHARKO_VERIFY_USER and SHARKO_VERIFY_PASSWORD to a login with the admin or operator role.")
	}
	if c.CLI == "" {
		c.CLI = "sharko"
	}
	if c.Timeout == 0 {
		c.Timeout = 10 * time.Minute
	}
	if c.ReviewWait == 0 {
		c.ReviewWait = 10 * time.Minute
	}
	if c.Exec == nil {
		c.Exec = realExec
	}
	if c.HTTP == nil {
		c.HTTP = &http.Client{Timeout: 30 * time.Second}
	}
	if c.Limits == (Limits{}) {
		c.Limits = DefaultLimits()
	}
	if c.DocsRoot == "" {
		c.DocsRoot = filepath.Join("docs", "site")
	}
	if c.WorkDir == "" {
		c.WorkDir = filepath.Join("_dist", "verify")
	}
	return c, nil
}

func realExec(ctx context.Context, timeout time.Duration, stdin string, env []string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...) // #nosec G204 -- runs the fixed tools the check names (kubectl, helm, the sharko CLI) with an argument list, never a shell; test harness only
	cmd.Env = env
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("%s did not finish within %s", name, timeout)
	}
	return buf.String(), err
}

func (r *run) redact(s string) string {
	for _, h := range r.hidden {
		if h != "" {
			s = strings.ReplaceAll(s, h, "[hidden]")
		}
	}
	return s
}

// vals are the run's values for the docs blocks.
func (r *run) vals(kv ...string) map[string]string {
	v := map[string]string{"server": r.cfg.URL, "cluster": r.cfg.Cluster, "username": r.cfg.User}
	for i := 0; i+1 < len(kv); i += 2 {
		v[kv[i]] = kv[i+1]
	}
	return v
}

// sharko runs a docs block with the CLI. It never sees the user's own login
// file: the CLI keeps its login in a folder of ours.
func (r *run) sharko(timeout time.Duration, stdin string, id string, kv ...string) (string, error) {
	b, err := r.docs.Bind(id, "", r.vals(kv...))
	if err != nil {
		return "", err
	}
	if b.Words[0] != "sharko" {
		return "", fmt.Errorf("%s: not a sharko command", b.Source())
	}
	var env []string
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "SHARKO_") {
			continue
		}
		env = append(env, e)
	}
	env = append(env, "SHARKO_CONFIG_DIR="+r.cliDir)
	out, err := r.cfg.Exec(r.ctx, timeout, stdin, env, r.cfg.CLI, b.Args()...)
	return r.redact(out), err
}

// kubectl runs the read-only pod check, only when a context or a kubeconfig
// file was given. It is never run against the default context.
func (r *run) kubectl(timeout time.Duration) (string, error) {
	b, err := r.docs.Bind("check-pods", "", r.vals())
	if err != nil {
		return "", err
	}
	var pre []string
	switch {
	case r.cfg.Kubeconfig != "":
		pre = []string{"--kubeconfig", r.cfg.Kubeconfig}
	case r.cfg.KubeContext != "":
		pre = []string{"--context", r.cfg.KubeContext}
	default:
		return "", errors.New("no kube context given")
	}
	args := append(append(pre, "--request-timeout", "30s"), b.Args()...)
	out, err := r.cfg.Exec(r.ctx, timeout, "", os.Environ(), "kubectl", args...)
	return r.redact(out), err
}

func (r *run) haveKube() bool { return r.cfg.Kubeconfig != "" || r.cfg.KubeContext != "" }

// wait polls fn until it returns "" or the limit (and the overall deadline)
// runs out. It returns what was still wrong.
func (r *run) wait(limit time.Duration, fn func() string) string {
	end := time.Now().Add(limit)
	if end.After(r.deadline) {
		end = r.deadline
	}
	last := ""
	for {
		if last = fn(); last == "" {
			return ""
		}
		if r.ctx.Err() != nil {
			return last + " (the check was stopped)"
		}
		if time.Now().After(end) {
			return last
		}
		select {
		case <-time.After(r.cfg.Limits.Poll):
		case <-r.ctx.Done():
		}
	}
}

// ---- the API, read-only ----

func (r *run) get(path string, out any) (int, error) {
	req, err := http.NewRequestWithContext(r.ctx, "GET", r.cfg.URL+path, nil)
	if err != nil {
		return 0, err
	}
	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	resp, err := r.cfg.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if out != nil && resp.StatusCode == 200 {
		if err := json.Unmarshal(b, out); err != nil {
			return resp.StatusCode, fmt.Errorf("the answer of %s is not the JSON we expected: %v", path, err)
		}
	}
	return resp.StatusCode, nil
}

func (r *run) apiLogin() error {
	body, _ := json.Marshal(map[string]string{"username": r.cfg.User, "password": r.cfg.Password})
	req, err := http.NewRequestWithContext(r.ctx, "POST", r.cfg.URL+"/api/v1/auth/login", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.cfg.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return fmt.Errorf("login answered HTTP %d", resp.StatusCode)
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(b, &out); err != nil || out.Token == "" {
		return errors.New("login answered without a token")
	}
	r.token = out.Token
	r.hidden = append(r.hidden, out.Token)
	return nil
}

type clusterDetail struct {
	Addons []struct {
		Name    string `json:"addon_name"`
		Enabled bool   `json:"enabled"`
		Health  string `json:"argocd_health_status"`
	} `json:"addons"`
}

func (r *run) clusterDetail() (*clusterDetail, error) {
	var d clusterDetail
	st, err := r.get("/api/v1/clusters/"+url.PathEscape(r.cfg.Cluster), &d)
	if err != nil {
		return nil, err
	}
	if st != 200 {
		return nil, fmt.Errorf("GET /api/v1/clusters/%s answered HTTP %d", r.cfg.Cluster, st)
	}
	return &d, nil
}

// ---- reading the CLI's tables ----

type clusterRow struct {
	Status string
	Addons int
}

var spaces = regexp.MustCompile(`\s{2,}`)

// parseClusters reads the table of `sharko list-clusters`: NAME, STATUS, REGION, ADDONS.
// STATUS can hold a space ("not managed yet"), so columns are split on 2+ spaces.
func parseClusters(out string) map[string]clusterRow {
	rows := map[string]clusterRow{}
	for _, l := range strings.Split(out, "\n") {
		f := spaces.Split(strings.TrimSpace(l), -1)
		if len(f) < 4 || f[0] == "NAME" {
			continue
		}
		n := 0
		fmt.Sscanf(f[len(f)-1], "%d", &n)
		rows[f[0]] = clusterRow{Status: f[1], Addons: n}
	}
	return rows
}

func hasAddonLine(out, name string) bool {
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) > 0 && f[0] == name {
			return true
		}
	}
	return false
}

// ---- the steps ----

func (r *run) preflight() error {
	lim := r.cfg.Limits.Preflight
	verOut, err := r.sharko(lim, "", "check-version")
	if err != nil {
		return &StepError{Expected: "`sharko version` runs", Seen: oneLine(verOut, err), Page: pageCLI}
	}
	var h struct{ Status, Version string }
	if st, err := r.get("/api/v1/health", &h); err != nil || st != 200 || h.Status != "healthy" {
		seen := fmt.Sprintf("HTTP %d, status %q", st, h.Status)
		if err != nil {
			seen = err.Error()
		}
		return &StepError{Expected: "GET /api/v1/health says healthy", Seen: seen, Page: pageThis}
	}
	out, err := r.sharko(lim, r.cfg.Password+"\n", "check-login")
	if err != nil || !strings.Contains(out, fmt.Sprintf(loggedInStart, r.cfg.User)) {
		return &StepError{Expected: fmt.Sprintf("a login that prints %q", fmt.Sprintf(loggedInStart, r.cfg.User)), Seen: oneLine(out, err), Page: pageCLI}
	}
	if strings.Contains(out, "You must pick a new password") {
		return &StepError{Expected: "a login that can work now", Seen: "Sharko asks this user to pick a new password first (sharko user passwd)", Page: pageCLI}
	}
	if err := r.apiLogin(); err != nil {
		return &StepError{Expected: "a login through the API", Seen: err.Error(), Page: pageCLI}
	}
	if m := regexp.MustCompile(`Sharko CLI: (\S+)`).FindStringSubmatch(verOut); m != nil && h.Version != "" && m[1] != h.Version {
		fmt.Fprintf(r.out, "Warning: the CLI is version %s and your Sharko is version %s. The check goes on.\n", m[1], h.Version)
	}

	cl, err := r.sharko(lim, "", "check-list-clusters")
	if err != nil {
		return &StepError{Expected: "`sharko list-clusters` runs", Seen: oneLine(cl, err), Page: pageCLI}
	}
	row, ok := parseClusters(cl)[r.cfg.Cluster]
	if !ok || row.Status != "Successful" {
		seen := "the cluster is not in the list"
		if ok {
			seen = fmt.Sprintf("STATUS is %q", row.Status)
		}
		return &StepError{Expected: fmt.Sprintf("%s with STATUS Successful", r.cfg.Cluster),
			Seen: seen + fmt.Sprintf(". Cluster %s is not connected in Sharko. Fix that first (see Clusters), then run this again.", r.cfg.Cluster), Page: pageClusters}
	}
	r.addonsAt1 = row.Addons

	la, err := r.sharko(lim, "", "check-list-addons")
	if err != nil {
		return &StepError{Expected: "`sharko list-addons` runs", Seen: oneLine(la, err), Page: pageCLI}
	}
	if hasAddonLine(la, AddonName) {
		if !r.cfg.CleanOld {
			return &StepError{Expected: "no add-on called " + AddonName + " in the catalog",
				Seen: "An add-on called sharko-verify is already in your catalog. An earlier check did not finish. Remove it with: sharko remove-addon sharko-verify --confirm",
				Page: pageThis}
		}
		fmt.Fprintln(r.out, "An old sharko-verify entry is there. Removing it first (VERIFY_CLEAN_OLD=1).")
		_, _ = r.sharko(r.cfg.Limits.Remove, "", "check-disable")
		if o, err := r.sharko(r.cfg.Limits.Remove, "", "check-remove"); err != nil {
			return &StepError{Expected: "the old entry is removed", Seen: oneLine(o, err), Page: pageAddons}
		}
		if msg := r.wait(r.cfg.Limits.Gone, func() string { return r.addonStillListed() }); msg != "" {
			return &StepError{Expected: "the old entry is gone", Seen: msg, Page: pageAddons}
		}
	}
	return nil
}

func (r *run) addonStillListed() string {
	la, err := r.sharko(r.cfg.Limits.Preflight, "", "check-list-addons")
	if err != nil {
		return oneLine(la, err)
	}
	if hasAddonLine(la, AddonName) {
		return AddonName + " is still in `sharko list-addons`"
	}
	return ""
}

func (r *run) reviewSetting() error {
	// GET /api/v1/config is the value the server really uses for pull requests.
	var c struct {
		GitOps struct {
			PRAutoMerge bool `json:"pr_auto_merge"`
		} `json:"gitops"`
	}
	st, err := r.get("/api/v1/config", &c)
	if err != nil || st != 200 {
		seen := fmt.Sprintf("HTTP %d", st)
		if err != nil {
			seen = err.Error()
		}
		return &StepError{Expected: "the server settings can be read", Seen: seen, Page: pageThis}
	}
	r.autoMerge = c.GitOps.PRAutoMerge
	if !r.autoMerge {
		fmt.Fprintf(r.out, "Your Sharko asks for a review of every change. This check opens pull requests; merge each one in your Git host. It waits up to %d minutes for each.\n", int(r.cfg.ReviewWait.Minutes()))
		r.deadline = r.deadline.Add(3 * r.cfg.ReviewWait)
	}
	return nil
}

// showReview prints the lines of a CLI answer that name a pull request which
// waits for a person, so the person knows which one to merge. Only when the
// Sharko asks for a review.
func (r *run) showReview(out string) {
	if r.autoMerge {
		return
	}
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if strings.Contains(l, "Review and merge:") || strings.Contains(l, "merge manually") || strings.Contains(l, "waiting for merge") {
			fmt.Fprintf(r.out, "  %s\n", l)
		}
	}
}

// prLink returns the link of the pull request named in a CLI answer (the
// "Review and merge:" line, or "PR: <link> (open — merge manually)"), or "".
func prLink(out string) string {
	for _, l := range strings.Split(out, "\n") {
		if !strings.Contains(l, "Review and merge:") && !strings.Contains(l, "merge manually") && !strings.Contains(l, "waiting for merge") {
			continue
		}
		for _, f := range strings.Fields(l) {
			if strings.HasPrefix(f, "https://") || strings.HasPrefix(f, "http://") {
				return strings.TrimRight(f, ".,;)")
			}
		}
	}
	return ""
}

// switchedOff waits until the test add-on is no longer switched on for the
// cluster on the main branch. With a review, the CLI returns when the pull
// request is opened; the server refuses to remove an add-on from the catalog
// while it is still on somewhere.
func (r *run) switchedOff(limit time.Duration) string {
	return r.wait(limit, func() string {
		d, err := r.clusterDetail()
		if err != nil {
			return err.Error()
		}
		for _, a := range d.Addons {
			if a.Name == AddonName && a.Enabled {
				return AddonName + " is still switched on for " + r.cfg.Cluster
			}
		}
		return ""
	})
}

// reviewExtra is the extra time a step may take when a person must merge.
func (r *run) reviewExtra() time.Duration {
	if r.autoMerge {
		return 0
	}
	return r.cfg.ReviewWait
}

func (r *run) addAndEnable() error {
	// From here on something may be left behind, so clean-up runs.
	r.added = true
	out, err := r.sharko(r.cfg.Limits.Add+r.reviewExtra(), "", "check-add")
	r.showReview(out)
	want := fmt.Sprintf(addedFormat, AddonName, r.cfg.Cluster)
	if err != nil || !strings.Contains(out, want) {
		return &StepError{Expected: fmt.Sprintf("the CLI prints %q", want), Seen: oneLine(out, err), Page: pageAddons}
	}
	return nil
}

func (r *run) itRuns() error {
	limit := r.cfg.Limits.Runs + r.reviewExtra()
	msg := r.wait(limit, func() string {
		d, err := r.clusterDetail()
		if err != nil {
			return err.Error()
		}
		for _, a := range d.Addons {
			if a.Name == AddonName {
				if !a.Enabled {
					return AddonName + " is on the cluster page but not enabled"
				}
				if a.Health != "Healthy" {
					return fmt.Sprintf("%s health is %q", AddonName, a.Health)
				}
				return ""
			}
		}
		return AddonName + " is not in the add-on list of the cluster yet"
	})
	if msg != "" {
		return &StepError{Expected: fmt.Sprintf("%s healthy on %s within %s", AddonName, r.cfg.Cluster, limit), Seen: msg, Page: pageAddons}
	}
	msg = r.wait(r.cfg.Limits.Preflight, func() string {
		cl, err := r.sharko(r.cfg.Limits.Preflight, "", "check-list-clusters")
		if err != nil {
			return oneLine(cl, err)
		}
		if n := parseClusters(cl)[r.cfg.Cluster].Addons; n != r.addonsAt1+1 {
			return fmt.Sprintf("ADDONS is %d", n)
		}
		return ""
	})
	if msg != "" {
		return &StepError{Expected: fmt.Sprintf("ADDONS for %s goes from %d to %d", r.cfg.Cluster, r.addonsAt1, r.addonsAt1+1), Seen: msg, Page: pageClusters}
	}
	if r.haveKube() {
		msg = r.wait(r.cfg.Limits.Preflight, func() string {
			out, err := r.kubectl(r.cfg.Limits.Preflight)
			if err != nil {
				return oneLine(out, err)
			}
			return podsReady(out)
		})
		if msg != "" {
			return &StepError{Expected: "the pod in sharko-verify is Running and Ready", Seen: msg, Page: pageAddons}
		}
	}
	return nil
}

// podsReady reads the plain table of `kubectl get pods` and says what is wrong, or "".
func podsReady(out string) string {
	n := 0
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 3 || f[0] == "NAME" || strings.HasPrefix(l, "No resources") {
			continue
		}
		n++
		var a, b int
		fmt.Sscanf(f[1], "%d/%d", &a, &b)
		if f[2] != "Running" || a != b || b == 0 {
			return fmt.Sprintf("pod %s is %s (%s)", f[0], f[2], f[1])
		}
	}
	if n == 0 {
		return "no pod in sharko-verify yet"
	}
	return ""
}

func (r *run) turnOffAndRemove() error {
	out, err := r.sharko(r.cfg.Limits.Remove+r.reviewExtra(), "", "check-disable")
	r.showReview(out)
	if want := fmt.Sprintf(disablingStart, AddonName, r.cfg.Cluster); err != nil || !strings.Contains(out, want) || !strings.Contains(out, "done") {
		return &StepError{Expected: fmt.Sprintf("the CLI prints %q and then done", want), Seen: oneLine(out, err), Page: pageAddons}
	}
	r.disabled = true
	// Remove only works once the add-on is off on main. With a review that is
	// after the person merged the pull request.
	limit := r.cfg.Limits.Remove + r.reviewExtra()
	if msg := r.switchedOff(limit); msg != "" {
		return &StepError{Expected: fmt.Sprintf("%s is switched off for %s within %s", AddonName, r.cfg.Cluster, limit), Seen: msg, Page: pageAddons}
	}
	out, err = r.sharko(r.cfg.Limits.Remove+r.reviewExtra(), "", "check-remove")
	r.showReview(out)
	r.removePR = prLink(out)
	if want := fmt.Sprintf(removingStart, AddonName); err != nil || !strings.Contains(out, want) || !strings.Contains(out, "done") {
		return &StepError{Expected: fmt.Sprintf("the CLI prints %q and then done", want), Seen: oneLine(out, err), Page: pageAddons}
	}
	r.removed = true
	return nil
}

func (r *run) nothingLeft() error {
	limit := r.cfg.Limits.Gone + r.reviewExtra()
	msg := r.wait(limit, func() string {
		if m := r.addonStillListed(); m != "" {
			return m
		}
		d, err := r.clusterDetail()
		if err != nil {
			return err.Error()
		}
		for _, a := range d.Addons {
			if a.Name == AddonName {
				return AddonName + " is still on the cluster page of " + r.cfg.Cluster
			}
		}
		cl, err := r.sharko(r.cfg.Limits.Preflight, "", "check-list-clusters")
		if err != nil {
			return oneLine(cl, err)
		}
		if n := parseClusters(cl)[r.cfg.Cluster].Addons; n != r.addonsAt1 {
			return fmt.Sprintf("ADDONS for %s is %d, step 1 read %d", r.cfg.Cluster, n, r.addonsAt1)
		}
		if r.haveKube() {
			out, err := r.kubectl(r.cfg.Limits.Preflight)
			if err != nil {
				return oneLine(out, err)
			}
			if podsReady(out) != "no pod in sharko-verify yet" {
				return "a pod is still in sharko-verify"
			}
		}
		return ""
	})
	if msg != "" {
		return &StepError{Expected: "the test add-on is gone, and ADDONS is back to " + fmt.Sprint(r.addonsAt1), Seen: msg, Page: pageAddons}
	}
	return nil
}

// cleanup turns the add-on off and removes it, each tried once. If something
// is still there after that, it prints the two commands for the user.
func (r *run) cleanup() {
	// A stopped run (Ctrl-C) must still clean up.
	r.ctx = context.WithoutCancel(r.ctx)
	if !r.disabled {
		out, _ := r.sharko(r.cfg.Limits.Remove, "", "check-disable")
		r.showReview(out)
	}
	if !r.removed {
		// The main deadline may be over. Remove still needs the add-on off on
		// main, so give this wait its own time.
		limit := r.cfg.Limits.Remove + r.reviewExtra()
		r.deadline = time.Now().Add(limit)
		if !r.autoMerge {
			fmt.Fprintf(r.out, "Clean-up: waiting for the pull request that switches %s off to be merged (up to %d minutes). Merge it in your Git host.\n", AddonName, int(limit.Minutes()))
		}
		_ = r.switchedOff(limit)
		out, _ := r.sharko(r.cfg.Limits.Remove, "", "check-remove")
		r.showReview(out)
		r.removePR = prLink(out)
		if r.removePR != "" && !r.autoMerge {
			// The remove pull request is open. Give the person time to merge it.
			fmt.Fprintf(r.out, "Clean-up: waiting for the pull request that removes %s to be merged (up to %d minutes).\n", AddonName, int(limit.Minutes()))
			r.deadline = time.Now().Add(limit)
			_ = r.wait(limit, func() string { return r.addonStillListed() })
		}
	}
	if r.addonStillListed() != "" {
		if !r.autoMerge && r.removePR != "" {
			fmt.Fprintf(r.out, "The check could not finish its clean-up, because a pull request is not merged yet. Merge this pull request: %s\n", r.removePR)
			return
		}
		fmt.Fprintf(r.out, "The check could not clean up after itself. Run these two commands by hand:\n  sharko disable-addon %s %s --yes\n  sharko remove-addon %s --confirm\n", r.cfg.Cluster, AddonName, AddonName)
	}
}

func oneLine(out string, err error) string {
	s := strings.TrimSpace(out)
	if len(s) > 600 {
		s = "..." + s[len(s)-600:]
	}
	if err != nil {
		return fmt.Sprintf("%v: %s", err, s)
	}
	return s
}
