//go:build e2e && install

package install

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MoranWeissman/sharko/tests/e2e/harness"
	"github.com/MoranWeissman/sharko/tests/install/docsteps"
	"github.com/MoranWeissman/sharko/tests/install/githubscratch"
)

// Names the suite uses. They are the same names the docs use, on purpose.
const (
	sharkoNS   = "sharko"
	giteaNS    = "gitea"
	giteaImage = "gitea/gitea:1.22.6"
	giteaUser  = "sharko"
	giteaRepo  = "fleet"
	// engineChartRepo is where Sharko's engine chart lives. Sharko fixes it in
	// code (DefaultEngineChartRepoURL), so a user cannot change it.
	engineChartRepo = "oci://ghcr.io/moranweissman/sharko/sharko-engine"
	spokeSA         = "sharko-spoke-admin"
)

// suite is the state of one run.
type suite struct {
	t       *testing.T
	opts    suiteOpts
	root    string // worktree root
	dist    string // _dist/install
	runDir  string // _dist/install/run-<id>, for files that may stay after the run
	runID   string
	hub     harness.KindCluster
	spoke1  harness.KindCluster
	spoke2  harness.KindCluster
	baseEnv []string

	// the variant of this run (INSTALL_VARIANT), and what comes from it
	v            variant
	argoNS       string                // the namespace ArgoCD is installed in
	argoWant     string                // the ArgoCD version /api/version must say (a version like v3.5.3)
	argoChartVer string                // the chart version of the ArgoCD Helm install
	gh           *githubscratch.Client // the scratch repo, in the github variant

	// the candidate
	commit    string
	imageRef  string // sharko-install:<tag>
	imageRepo string
	imageTag  string
	imageID   string
	version   string // what `sharko version` and /health must say
	cliPath   string
	chartTgz  string

	// credentials, all hidden from every file the suite writes
	secrets    []string
	argoPass   string
	argoToken  string
	giteaPass  string
	giteaToken string
	adminPass  string // the password the user picks
	oldPass    string // the generated first password

	// connections to the clusters
	argoPF   *portForward
	giteaPF  *portForward
	sharkoPF *portForward

	cliDir        string
	transcript    *os.File
	apiLog        *os.File
	httpc         *http.Client
	api           *apiClient
	stepLog       []stepResult
	prevTagForMsg string
	curStep       string         // "STEP n (name)" of the step that is running
	failNote      string         // one more line for failed-step-<test>.txt
	docs          *docsteps.Docs // the marked blocks of docs/site, read once in step 0
}

type stepResult struct {
	n       int
	name    string
	took    time.Duration
	limit   time.Duration
	retried int
}

// hide registers a secret so that redact() removes it from every file.
func (s *suite) hide(v string) {
	if len(v) < 6 {
		return
	}
	for _, x := range s.secrets {
		if x == v {
			return
		}
	}
	s.secrets = append(s.secrets, v)
}

var bearerRe = regexp.MustCompile(`(?i)(bearer|token) +[A-Za-z0-9._~+/=-]{16,}`)

// redact replaces every registered secret, and anything that looks like a
// bearer token, with [hidden].
func (s *suite) redact(in string) string {
	for _, v := range s.secrets {
		in = strings.ReplaceAll(in, v, "[hidden]")
	}
	return bearerRe.ReplaceAllString(in, "$1 [hidden]")
}

// ---------------------------------------------------------------------------
// Running commands. Every command gets the same safe environment:
//   - KUBECONFIG points at a file that does not exist, so a call that forgets
//     its own --kubeconfig fails instead of reaching the default context
//     (which can be a work cluster);
//   - Helm keeps its repositories and cache in the run folder, so the docs'
//     `helm repo add` never changes the user's Helm setup.
// ---------------------------------------------------------------------------

func (s *suite) makeBaseEnv() {
	helmDir := filepath.Join(s.runDir, "helm")
	for _, d := range []string{"config", "cache", "data"} {
		_ = os.MkdirAll(filepath.Join(helmDir, d), 0o755)
	}
	var env []string
	for _, e := range os.Environ() {
		k := strings.SplitN(e, "=", 2)[0]
		switch k {
		case "KUBECONFIG", "HELM_CONFIG_HOME", "HELM_CACHE_HOME", "HELM_DATA_HOME", "SHARKO_CONFIG_DIR", "KUBECONTEXT":
			continue
		}
		env = append(env, e)
	}
	env = append(env,
		"KUBECONFIG="+filepath.Join(s.runDir, "no-such-kubeconfig"),
		"HELM_CONFIG_HOME="+filepath.Join(helmDir, "config"),
		"HELM_CACHE_HOME="+filepath.Join(helmDir, "cache"),
		"HELM_DATA_HOME="+filepath.Join(helmDir, "data"),
	)
	s.baseEnv = env
}

// runResult is what a command printed and how it ended.
type runResult struct {
	Out string // stdout and stderr together
	Err error
}

// run runs one command with a time limit. dir is the working folder ("" = the
// worktree root). extraEnv is added to the safe environment.
func (s *suite) run(timeout time.Duration, dir string, extraEnv []string, stdin string, name string, args ...string) runResult {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if dir == "" {
		dir = s.root
	}
	cmd.Dir = dir
	cmd.Env = append(append([]string{}, s.baseEnv...), extraEnv...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("%s did not finish within %s", name, timeout)
	}
	return runResult{Out: buf.String(), Err: err}
}

// mustRun runs a command and fails the test with the output when it fails.
func (s *suite) mustRun(timeout time.Duration, name string, args ...string) string {
	s.t.Helper()
	r := s.run(timeout, "", nil, "", name, args...)
	if r.Err != nil {
		s.t.Fatalf("%s %s failed: %v\n%s", name, s.redact(strings.Join(args, " ")), r.Err, s.redact(tail(r.Out, 4000)))
	}
	return r.Out
}

// kubectl runs kubectl against ONE cluster's own kubeconfig. There is no way
// to call it without naming the cluster.
func (s *suite) kubectl(c harness.KindCluster, args ...string) runResult {
	full := append([]string{"--kubeconfig", c.Kubeconfig, "--request-timeout", "30s"}, args...)
	return s.run(2*time.Minute, "", nil, "", "kubectl", full...)
}

func (s *suite) kubectlOK(c harness.KindCluster, args ...string) string {
	s.t.Helper()
	r := s.kubectl(c, args...)
	if r.Err != nil {
		s.t.Fatalf("kubectl %s (cluster %s) failed: %v\n%s", s.redact(strings.Join(args, " ")), c.Name, r.Err, s.redact(tail(r.Out, 3000)))
	}
	return r.Out
}

func (s *suite) kubectlStdin(c harness.KindCluster, stdin string, args ...string) runResult {
	full := append([]string{"--kubeconfig", c.Kubeconfig, "--request-timeout", "30s"}, args...)
	return s.run(2*time.Minute, "", nil, stdin, "kubectl", full...)
}

// helm runs helm against one cluster's own kubeconfig.
func (s *suite) helm(c harness.KindCluster, timeout time.Duration, args ...string) runResult {
	full := append([]string{"--kubeconfig", c.Kubeconfig}, args...)
	return s.run(timeout, "", nil, "", "helm", full...)
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}

// ---------------------------------------------------------------------------
// Waiting. A waiting check that runs out fails the step. Only setup steps may
// retry (see retrySetup).
// ---------------------------------------------------------------------------

// waitFor polls fn every few seconds until it returns "" (all good) or the
// time runs out. fn returns what is still wrong. On timeout the test fails
// with `what` and the last thing that was wrong.
func (s *suite) waitFor(timeout time.Duration, what string, fn func() string) {
	s.t.Helper()
	deadline := time.Now().Add(timeout)
	last := ""
	for {
		last = fn()
		if last == "" {
			return
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("%s: not true after %s. Still wrong: %s", what, timeout, s.redact(last))
		}
		time.Sleep(3 * time.Second)
	}
}

// retrySetup runs fn up to 1+retries times. It is for SETUP steps only
// (clusters, ArgoCD, Gitea, the build). Steps that act like a user never retry.
func (s *suite) retrySetup(retries int, what string, fn func() error) {
	s.t.Helper()
	var err error
	for i := 0; i <= retries; i++ {
		if err = fn(); err == nil {
			if i > 0 {
				s.t.Logf("setup step %q worked on try %d", what, i+1)
			}
			return
		}
		s.t.Logf("setup step %q failed on try %d: %s", what, i+1, s.redact(err.Error()))
		time.Sleep(5 * time.Second)
	}
	s.t.Fatalf("setup step %q failed after %d tries: %s", what, retries+1, s.redact(err.Error()))
}

// ---------------------------------------------------------------------------
// Port-forwards on a fixed local port, restarted when they drop. A drop is a
// setup problem, not something a user would see in Sharko.
// ---------------------------------------------------------------------------

type portForward struct {
	s      *suite
	kc     string
	ns     string
	target string
	remote int
	local  int

	mu      sync.Mutex
	cmd     *exec.Cmd
	stopped bool
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func (s *suite) forward(c harness.KindCluster, ns, target string, remote int) *portForward {
	s.t.Helper()
	p, err := freePort()
	if err != nil {
		s.t.Fatalf("no free local port: %v", err)
	}
	return s.forwardOn(c, ns, target, p, remote)
}

// forwardOn is forward with the local port already chosen.
func (s *suite) forwardOn(c harness.KindCluster, ns, target string, p, remote int) *portForward {
	s.t.Helper()
	pf := &portForward{s: s, kc: c.Kubeconfig, ns: ns, target: target, remote: remote, local: p}
	if err := pf.start(); err != nil {
		s.t.Fatalf("port-forward %s/%s: %v", ns, target, err)
	}
	go pf.watch()
	return pf
}

func (p *portForward) start() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	cmd := exec.Command("kubectl", "--kubeconfig", p.kc, "-n", p.ns, "port-forward",
		p.target, fmt.Sprintf("%d:%d", p.local, p.remote), "--address", "127.0.0.1")
	cmd.Env = p.s.baseEnv
	if err := cmd.Start(); err != nil {
		return err
	}
	p.cmd = cmd
	for i := 0; i < 60; i++ {
		c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", p.local), time.Second)
		if err == nil {
			_ = c.Close()
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	return fmt.Errorf("nothing listens on the local port after 30s")
}

func (p *portForward) watch() {
	for {
		p.mu.Lock()
		cmd, stopped := p.cmd, p.stopped
		p.mu.Unlock()
		if stopped || cmd == nil {
			return
		}
		_ = cmd.Wait()
		p.mu.Lock()
		if p.stopped {
			p.mu.Unlock()
			return
		}
		p.mu.Unlock()
		time.Sleep(time.Second)
		for i := 0; i < 5; i++ {
			if err := p.start(); err == nil {
				break
			}
			time.Sleep(2 * time.Second)
		}
	}
}

func (p *portForward) URL() string { return fmt.Sprintf("http://127.0.0.1:%d", p.local) }

func (p *portForward) Stop() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopped = true
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
}

// ---------------------------------------------------------------------------
// A small HTTP client for Sharko, ArgoCD and Gitea. It writes one line per
// call to the API call log (method, path, status), never a body that could
// hold a secret.
// ---------------------------------------------------------------------------

type apiClient struct {
	s     *suite
	base  string
	token string
	auth  string // "Bearer" or "token"
}

func (c *apiClient) do(method, path string, body any) (int, []byte, error) {
	var rd *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		req, err := http.NewRequest(method, c.base+path, rd)
		if err != nil {
			return 0, nil, err
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if c.token != "" {
			req.Header.Set("Authorization", c.auth+" "+c.token)
		}
		resp, err := c.s.httpc.Do(req)
		if err != nil {
			// A dropped port-forward. This is setup plumbing, not Sharko: try again.
			lastErr = err
			time.Sleep(2 * time.Second)
			_, _ = rd.Seek(0, 0)
			continue
		}
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		_ = resp.Body.Close()
		c.s.logAPI(method, path, resp.StatusCode)
		return resp.StatusCode, buf.Bytes(), nil
	}
	c.s.logAPI(method, path, 0)
	return 0, nil, lastErr
}

func (s *suite) logAPI(method, path string, status int) {
	if s.apiLog != nil {
		fmt.Fprintf(s.apiLog, "%s %s %s -> %d\n", time.Now().Format("15:04:05"), method, s.redact(path), status)
	}
}

// call does a request, requires one of the wanted statuses and decodes JSON
// into out (when not nil).
func (c *apiClient) call(method, path string, body any, out any, want ...int) {
	c.s.t.Helper()
	status, b, err := c.do(method, path, body)
	if err != nil {
		c.s.t.Fatalf("%s %s: %v", method, path, err)
	}
	ok := false
	for _, w := range want {
		if status == w {
			ok = true
		}
	}
	if !ok {
		c.s.t.Fatalf("%s %s answered %d (wanted %v): %s", method, path, status, want, c.s.redact(tail(string(b), 1500)))
	}
	if out != nil && len(b) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			c.s.t.Fatalf("%s %s: answer is not the JSON we expected: %v\n%s", method, path, err, c.s.redact(tail(string(b), 800)))
		}
	}
}
