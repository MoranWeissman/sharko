package ekslivescript

// lo24_test.go — LO-24: the hub Sharko asks for a new admin password at the
// first login. hub_sharko_login picks one, changes it, and keeps it in
// $EKS_TEST_HUB_PW_FILE, because Sharko deletes sharko-initial-admin-secret
// once the first password is changed.
//
// Nothing here reaches AWS, a cluster or the network. curl is a stub that
// plays the hub Sharko's two login calls from a small state folder; kubectl is
// a stub that prints the first-password Secret. Every value is synthetic.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const hubFirstPW = "synthetic-hub-first-pw-01"

// hubCurlStub answers like the hub Sharko: the login checks the password in
// $STATE/pw and says whether a new one is needed ($STATE/must); the change
// stores the new password and clears the mark. Bodies arrive on stdin, the
// way lib/sharko-login.sh sends them. Headers read from a pipe
// (-H @/dev/fd/N, how sharko_curl sends the token) are written to
// $STATE/update_headers.
const hubCurlStub = `#!/bin/sh
printf 'curl' >> "$SHIM_LOG"; for a in "$@"; do printf ' %s' "$a" >> "$SHIM_LOG"; done; printf '\n' >> "$SHIM_LOG"
url=""; for a in "$@"; do url="$a"; done
body=$(cat)
case "$url" in
  */api/v1/auth/login)
    pw=$(printf '%s' "$body" | python3 -c 'import json,sys; print(json.load(sys.stdin)["password"])')
    printf '%s\n' "$pw" >> "$STATE/logins"
    if [ "$pw" = "$(cat "$STATE/pw")" ]; then
      must=false; [ -f "$STATE/must" ] && must=true
      printf '{"token":"hub-synthetic-token","must_change_password":%s}\n200' "$must"
    else
      printf '{"error":"invalid credentials"}\n401'
    fi ;;
  */api/v1/auth/update-password)
    printf '%s\n' "$*" > "$STATE/update_args"
    for a in "$@"; do case "$a" in @/dev/fd/*) cat "${a#@}" >> "$STATE/update_headers" ;; esac; done
    printf '%s' "$body" > "$STATE/update_body"
    printf '%s' "$body" | python3 -c 'import json,sys; open(sys.argv[1],"w").write(json.load(sys.stdin)["new_password"])' "$STATE/pw"
    rm -f "$STATE/must"
    printf '{"status":"password updated"}\n200' ;;
  *) printf '{}\n200' ;;
esac
exit 0
`

const hubKubectlStub = `#!/bin/sh
printf 'kubectl' >> "$SHIM_LOG"; for a in "$@"; do printf ' %s' "$a" >> "$SHIM_LOG"; done; printf '\n' >> "$SHIM_LOG"
case "$*" in
  *"get secret"*sharko-initial-admin-secret*) printf '%s' "$STUB_SECRET_PW" | base64 | tr -d '\n' ;;
esac
exit 0
`

type hubLoginRun struct {
	out, errOut, log string
	pwFile           string
	state            string
}

func (r hubLoginRun) stateFile(name string) string {
	b, _ := os.ReadFile(filepath.Join(r.state, name))
	return string(b)
}

func runHubLogin(t *testing.T, fileHolds string, mustChange bool) hubLoginRun {
	t.Helper()
	work := t.TempDir()
	state := filepath.Join(work, "state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "pw"), []byte(hubFirstPW), 0o600); err != nil {
		t.Fatal(err)
	}
	if mustChange {
		if err := os.WriteFile(filepath.Join(state, "must"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pwFile := filepath.Join(work, "hub-pw")
	if fileHolds != "" {
		if err := os.WriteFile(pwFile, []byte(fileHolds), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	shims := shimDir(t, shimsRequiredBy(scriptAndLibsSource(t)))
	for name, body := range map[string]string{"curl": hubCurlStub, "kubectl": hubKubectlStub} {
		if err := os.WriteFile(filepath.Join(shims, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	logPath := filepath.Join(work, "shim.log")
	driver := fmt.Sprintf(`
. %q >/dev/null 2>&1
if hub_sharko_login; then echo "rc=0"; else echo "rc=1"; fi
printf 'token=%%s\n' "$HUB_TOKEN"
`, scriptPath(t))
	cmd := exec.Command("/bin/bash", "-c", driver)
	cmd.Env = []string{
		"PATH=" + shims + string(os.PathListSeparator) + "/usr/bin:/bin:/usr/sbin:/sbin",
		"SHIM_LOG=" + logPath,
		"STATE=" + state,
		"STUB_SECRET_PW=" + hubFirstPW,
		"HOME=" + work,
		"TMPDIR=" + work,
		"EKS_TEST_HUB_PW_FILE=" + pwFile,
		"EKS_TEST_HUB_KUBECONFIG=" + filepath.Join(work, "hub.kubeconfig"),
	}
	cmd.Dir = repoRoot(t)
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr, cmd.Stdin = &out, &errb, strings.NewReader("")
	_ = cmd.Run()
	run := hubLoginRun{out: out.String(), errOut: errb.String(), pwFile: pwFile, state: state}
	if b, err := os.ReadFile(logPath); err == nil {
		run.log = string(b)
	}
	return run
}

var hexPassword = regexp.MustCompile(`^[0-9a-f]{32}$`)

func TestHubFirstLoginPicksANewPasswordAndKeepsIt(t *testing.T) {
	r := runHubLogin(t, "", true)
	if !strings.Contains(r.out, "rc=0\n") || !strings.Contains(r.out, "token=hub-synthetic-token\n") {
		t.Fatalf("hub_sharko_login failed:\nstdout:\n%s\nstderr:\n%s", r.out, r.errOut)
	}
	newPW := r.stateFile("pw")
	if newPW == hubFirstPW || !hexPassword.MatchString(newPW) {
		t.Fatalf("the hub password was not changed to a new random one (holds %q)", newPW)
	}
	if !strings.Contains(r.stateFile("update_headers"), "Authorization: Bearer hub-synthetic-token") {
		t.Errorf("update-password was not sent with the login token: headers %q, args %s", r.stateFile("update_headers"), r.stateFile("update_args"))
	}
	// PRE-BL-2: the token is read by curl from a pipe, not given on its
	// command line, where ps shows it.
	if strings.Contains(r.stateFile("update_args"), "hub-synthetic-token") || strings.Contains(r.log, "hub-synthetic-token") {
		t.Errorf("the login token is on curl's command line:\n%s", r.log)
	}
	if !strings.Contains(r.stateFile("update_body"), `"current_password": "`+hubFirstPW+`"`) {
		t.Errorf("update-password did not send the first password as current_password: %s", r.stateFile("update_body"))
	}
	if b, _ := os.ReadFile(r.pwFile); string(b) != newPW {
		t.Errorf("%s holds %q, want the new password", r.pwFile, b)
	}
	if st, err := os.Stat(r.pwFile); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("%s is not mode 600 (%v)", r.pwFile, err)
	}
	if strings.Contains(r.log, hubFirstPW) || strings.Contains(r.log, newPW) {
		t.Errorf("a password is on a command line:\n%s", r.log)
	}
}

func TestHubLoginGetsPastAPasswordFileFromAnOlderHub(t *testing.T) {
	r := runHubLogin(t, "synthetic-older-hub-pw", true)
	if !strings.Contains(r.out, "rc=0\n") {
		t.Fatalf("hub_sharko_login failed:\nstdout:\n%s\nstderr:\n%s", r.out, r.errOut)
	}
	want := "the password in " + r.pwFile + " was refused (left from an older hub?); trying sharko-initial-admin-secret"
	if !strings.Contains(r.errOut, want) {
		t.Errorf("the fallback is not explained; want %q in:\n%s", want, r.errOut)
	}
	if got := r.stateFile("logins"); got != "synthetic-older-hub-pw\n"+hubFirstPW+"\n" {
		t.Errorf("logins tried %q, want the file's password, then the Secret's", got)
	}
	if b, _ := os.ReadFile(r.pwFile); string(b) != r.stateFile("pw") {
		t.Errorf("%s holds %q, want the new password", r.pwFile, b)
	}
}

func TestHubLoginWithAWorkingFileNeedsNoSecret(t *testing.T) {
	r := runHubLogin(t, hubFirstPW, false)
	if !strings.Contains(r.out, "rc=0\n") {
		t.Fatalf("hub_sharko_login failed:\nstdout:\n%s\nstderr:\n%s", r.out, r.errOut)
	}
	if strings.Contains(r.log, "sharko-initial-admin-secret") {
		t.Errorf("the Secret was read although the password file works:\n%s", r.log)
	}
	if r.stateFile("update_args") != "" {
		t.Errorf("the password was changed although the hub did not ask")
	}
	if b, _ := os.ReadFile(r.pwFile); string(b) != hubFirstPW {
		t.Errorf("%s was changed to %q", r.pwFile, b)
	}
}

// TestHubPasswordSentences pins what the script tells the person running it
// about the hub admin password, and bans the old hand-over lines that read
// the Secret Sharko now deletes.
func TestHubPasswordSentences(t *testing.T) {
	src := readFile(t, scriptPath(t))
	for _, want := range []string{
		`HUB_PW_FILE="${EKS_TEST_HUB_PW_FILE:-${HOME}/.sharko-eks-hub-pw}"`,
		`echo "       Admin pw:   cat ${HUB_PW_FILE}   (picked by this script at the first login)"`,
		`echo "    password: cat ${HUB_PW_FILE}   (picked by this script at the first login)"`,
		`log_info "removing hub kubeconfig + hub admin password file + killing hub port-forwards"`,
		`rm -f "$HUB_KUBECONFIG_PATH" "$HUB_PW_FILE" "${HUB_PW_FILE}.new"`,
		`log_info "the password in ${HUB_PW_FILE} was refused (left from an older hub?); trying sharko-initial-admin-secret"`,
		`log_fail "could not read the hub admin password (not in ${HUB_PW_FILE}, and no secret sharko-initial-admin-secret in namespace ${HUB_NAMESPACE})"`,
		`echo "       Sharko deletes that Secret once the first password is changed. If ${HUB_PW_FILE} is lost, set a new password:" >&2`,
		"  EKS_TEST_HUB_PW_FILE        ${HUB_PW_FILE}",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("eks-live-test.sh does not say %q", want)
		}
	}
	for _, banned := range []string{
		"Admin pw:   KUBECONFIG=${HUB_KUBECONFIG_PATH} kubectl get secret sharko-initial-admin-secret",
		"password: KUBECONFIG=${HUB_KUBECONFIG_PATH} kubectl get secret sharko-initial-admin-secret",
		"removing hub kubeconfig + killing hub port-forwards",
		"could not read the hub admin password (secret sharko-initial-admin-secret in namespace",
	} {
		if strings.Contains(src, banned) {
			t.Errorf("eks-live-test.sh still says %q", banned)
		}
	}
}
