// Package devscripts proves that the dev scripts handle Sharko's first login
// (leftover LO-24).
//
// The first admin from an install, and the admin after `sharko reset-admin`,
// must pick a new password before Sharko does anything else for them: the
// login answers "must_change_password": true and every other call answers 403
// until the password is changed. The scripts used to log in and stop there,
// so every call after the login was refused. They now do what the e2e harness
// does (tests/e2e/harness/sharko_helm_auth.go): change the password to a new
// random one, and keep it where `sharko-dev.sh creds` reads first.
//
// Nothing here reaches a cluster, a registry or the internet. Sharko is a
// small fake on 127.0.0.1 that keeps the same rules as the real server for the
// calls the scripts make. kubectl, kind, docker, helm and argocd are shell
// stubs on a temporary PATH. curl and python3 are the real ones, because they
// are what the scripts really run. Every password is synthetic.
package devscripts

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// fakeSharko keeps the rules of the real server for the calls the dev
// scripts make:
//   - POST /api/v1/auth/login answers {token, must_change_password}, or 401.
//   - POST /api/v1/auth/update-password needs the Bearer token and
//     {current_password, new_password}; the new one needs 12 characters or
//     more. On success the mark is cleared and the token keeps working.
//   - Every other call needs the token, and answers 403 must_change_password
//     while the mark is set.
type fakeSharko struct {
	mu         sync.Mutex
	password   string
	mustChange bool
	token      string
	// refuseChange, when not 0, is the status update-password answers.
	refuseChange int
	// dropChangeAnswer makes update-password take the new password and then
	// close the connection with no answer, the way a timeout or a dropped
	// port-forward looks to curl (leftover BLIND-4).
	dropChangeAnswer bool

	logins  []string // the password each login used
	changes []changeCall
	calls   []string // "METHOD path" of every other call
	refused []string // "METHOD path" of every call refused for the mark
}

type changeCall struct {
	auth    string
	current string
	next    string
}

func newFakeSharko(t *testing.T, password string, mustChange bool) (*fakeSharko, *httptest.Server) {
	t.Helper()
	f := &fakeSharko{password: password, mustChange: mustChange, token: "synthetic-token-lo24"}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, srv
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeSharko) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/login":
		var body struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad body"})
			return
		}
		f.logins = append(f.logins, body.Password)
		if body.Username != "admin" || body.Password != f.password {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"token": f.token, "must_change_password": f.mustChange})
		return

	case r.URL.Path == "/api/v1/health":
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}

	if r.Header.Get("Authorization") != "Bearer "+f.token {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "no token"})
		return
	}

	if r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/update-password" {
		var body struct {
			Current string `json:"current_password"`
			Next    string `json:"new_password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad body"})
			return
		}
		f.changes = append(f.changes, changeCall{auth: r.Header.Get("Authorization"), current: body.Current, next: body.Next})
		if f.refuseChange != 0 {
			writeJSON(w, f.refuseChange, map[string]string{"error": "synthetic refusal"})
			return
		}
		if body.Current != f.password {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "current password is wrong"})
			return
		}
		if len(body.Next) < 12 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "password too short"})
			return
		}
		f.password = body.Next
		f.mustChange = false
		if f.dropChangeAnswer {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "password updated"})
		return
	}

	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	if f.mustChange {
		f.refused = append(f.refused, r.Method+" "+r.URL.Path)
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "must_change_password"})
		return
	}
	switch r.URL.Path {
	case "/api/v1/catalog/sources":
		writeJSON(w, http.StatusOK, []map[string]any{
			{"url": "embedded", "status": "ok", "verified": true, "entry_count": 3, "last_fetched": "2026-11-30T00:00:00Z"},
			{"url": thirdPartyURL, "status": "ok", "verified": false, "entry_count": 2, "last_fetched": "2026-11-30T00:00:00Z"},
		})
	case "/api/v1/users/me":
		writeJSON(w, http.StatusOK, map[string]any{"username": "admin", "must_change_password": false})
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	}
}

// thirdPartyURL is the catalog source the fake answers for. It is never
// fetched.
const thirdPartyURL = "https://example.invalid/synthetic/catalog.yaml"

func (f *fakeSharko) snapshot() (password string, mustChange bool, logins []string, changes []changeCall, refused []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.password, f.mustChange, append([]string(nil), f.logins...), append([]changeCall(nil), f.changes...), append([]string(nil), f.refused...)
}

func (f *fakeSharko) setRefuseChange(code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refuseChange = code
}

func (f *fakeSharko) setDropChangeAnswer() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dropChangeAnswer = true
}

// setPassword changes the password the fake takes, the way an earlier run
// whose answer was lost left it.
func (f *fakeSharko) setPassword(pw string, mustChange bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.password = pw
	f.mustChange = mustChange
}

// port is the TCP port the fake listens on.
func port(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	_, p, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatalf("parsing %s: %v", srv.URL, err)
	}
	return p
}

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("resolving repo root: %v", err)
	}
	return root
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(b)
}

// realTool finds a tool the scripts really run. The tests need curl and
// python3 (and jq for the catalog smoke); they are on every developer machine
// and CI runner these scripts support.
func realTool(t *testing.T, name string) string {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		t.Fatalf("%s is not on PATH; these tests run the scripts with the real %s", name, name)
	}
	return p
}

// kubectlStub answers the reads the scripts make: the first-password
// Secret ($STUB_SECRET_PW, base64 the way kubectl prints .data.password), the
// pod log ($STUB_POD_LOG) and `sharko reset-admin` run in the pod
// ($STUB_RESET_PW). Everything else succeeds and does nothing.
// Every call is written to $STUB_LOG.
const kubectlStub = `#!/bin/sh
echo "kubectl $*" >> "$STUB_LOG"
case "$*" in
  *"get secret"*sharko-initial-admin-secret*)
    [ -n "$STUB_SECRET_PW" ] || { echo 'Error from server (NotFound): secrets "sharko-initial-admin-secret" not found' >&2; exit 1; }
    printf '%s' "$STUB_SECRET_PW" | base64 | tr -d '\n'
    ;;
  *logs*)
    [ -n "$STUB_POD_LOG" ] && printf '%s\n' "$STUB_POD_LOG"
    ;;
  *exec*"sharko reset-admin"*)
    [ -n "$STUB_RESET_PW" ] && printf 'New password: %s\n' "$STUB_RESET_PW"
    ;;
esac
exit 0
`

const noopStub = "#!/bin/sh\necho \"$(basename \"$0\") $*\" >> \"$STUB_LOG\"\nexit 0\n"

// curlWrapper writes every argument curl is given to $CURL_ARGV_LOG, then
// runs the real curl. It lets a test prove that no password is ever on curl's
// command line, where `ps` would show it.
const curlWrapperTmpl = `#!/bin/sh
for a in "$@"; do printf '%s\n' "$a" >> "$CURL_ARGV_LOG"; done
printf -- '----\n' >> "$CURL_ARGV_LOG"
exec REALCURL "$@"
`

type sandbox struct {
	dir      string
	bin      string
	stubLog  string
	curlArgv string
	pwFile   string
}

// newSandbox makes a temporary HOME with stubs for the cluster tools, the
// curl wrapper, and the real python3 (and jq) on PATH.
func newSandbox(t *testing.T) *sandbox {
	t.Helper()
	dir := t.TempDir()
	s := &sandbox{
		dir:      dir,
		bin:      filepath.Join(dir, "bin"),
		stubLog:  filepath.Join(dir, "stub.log"),
		curlArgv: filepath.Join(dir, "curl-argv.log"),
		pwFile:   filepath.Join(dir, ".sharko-dev-pw"),
	}
	if err := os.MkdirAll(s.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(s.bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("kubectl", kubectlStub)
	for _, name := range []string{"kind", "docker", "helm", "argocd", "pkill"} {
		write(name, noopStub)
	}
	write("curl", strings.Replace(curlWrapperTmpl, "REALCURL", realTool(t, "curl"), 1))
	// python3 and jq are reached through a one-line wrapper, not by adding
	// their folder to PATH: that folder (Homebrew's, for example) often holds
	// a real kubectl, helm or aws too, and the scripts must never reach those.
	write("python3", "#!/bin/sh\nexec "+realTool(t, "python3")+" \"$@\"\n")
	if p, err := exec.LookPath("jq"); err == nil {
		write("jq", "#!/bin/sh\nexec "+p+" \"$@\"\n")
	}
	return s
}

func (s *sandbox) env(extra ...string) []string {
	env := []string{
		"PATH=" + s.bin + string(os.PathListSeparator) + "/usr/bin:/bin:/usr/sbin:/sbin",
		"HOME=" + s.dir,
		"TMPDIR=" + s.dir,
		"STUB_LOG=" + s.stubLog,
		"CURL_ARGV_LOG=" + s.curlArgv,
		"SHARKO_DEV_PW_CACHE=" + s.pwFile,
		"SHARKO_KIND_KUBECONFIG=" + filepath.Join(s.dir, "kind.kubeconfig"),
	}
	return append(env, extra...)
}

type runResult struct {
	code   int
	stdout string
	stderr string
}

func (r runResult) both() string { return "stdout:\n" + r.stdout + "\nstderr:\n" + r.stderr }

func runBash(t *testing.T, env []string, args ...string) runResult {
	t.Helper()
	cmd := exec.Command("/bin/bash", args...)
	cmd.Env = env
	cmd.Dir = repoRoot(t)
	cmd.Stdin = strings.NewReader("")
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	res := runResult{stdout: out.String(), stderr: errb.String()}
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("running bash %v: %v", args, err)
		}
		res.code = ee.ExitCode()
	}
	return res
}

// fileText reads a file the script should have written; "" when missing.
func fileText(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

func fileMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return st.Mode().Perm()
}

func assertNoPasswordOnCurlArgv(t *testing.T, s *sandbox, passwords ...string) {
	t.Helper()
	argv := fileText(s.curlArgv)
	if argv == "" {
		t.Fatalf("curl was never run (no %s)", s.curlArgv)
	}
	for _, pw := range passwords {
		if pw != "" && strings.Contains(argv, pw) {
			t.Errorf("a password is on curl's command line, where ps shows it:\n%s", argv)
		}
	}
}

// assertNoTokenOnCurlArgv fails when the fake's login token is on curl's
// command line, where `ps` shows it (leftover PRE-BL-2). It also proves the
// token went through a pipe that curl read (-H @/dev/fd/N).
func assertNoTokenOnCurlArgv(t *testing.T, s *sandbox) {
	t.Helper()
	argv := fileText(s.curlArgv)
	if argv == "" {
		t.Fatalf("curl was never run (no %s)", s.curlArgv)
	}
	if strings.Contains(argv, "synthetic-token-lo24") {
		t.Errorf("the login token is on curl's command line, where ps shows it:\n%s", argv)
	}
	if !regexp.MustCompile(`(?m)^@/dev/fd/[0-9]+$`).MatchString(argv) {
		t.Errorf("no curl call read its header from a pipe (-H @/dev/fd/N):\n%s", argv)
	}
}

// newPasswordShape is what sharko_new_password makes: 32 hex characters.
var newPasswordShape = regexp.MustCompile(`^[0-9a-f]{32}$`)
