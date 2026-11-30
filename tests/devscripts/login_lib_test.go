package devscripts

// login_lib_test.go — scripts/lib/sharko-login.sh, the one place the dev
// scripts log in as admin (LO-24).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const firstPW = "synthetic-first-pw-0001"

// libDriver sources the lib, runs sharko_admin_login with the values in the
// environment (so no password is on bash's command line either), and prints
// what it set.
const libDriver = `. scripts/lib/sharko-login.sh
sharko_admin_login "$BASE" "$PW" "$PW_FILE"
rc=$?
printf 'rc=%s\n' "$rc"
printf 'token=%s\n' "$SHARKO_LOGIN_TOKEN"
printf 'password=%s\n' "$SHARKO_LOGIN_PASSWORD"
printf 'changed=%s\n' "$SHARKO_LOGIN_CHANGED"
printf 'status=%s\n' "$SHARKO_LOGIN_STATUS"
printf 'response=%s\n' "$SHARKO_LOGIN_RESPONSE"
`

func runLib(t *testing.T, s *sandbox, base, pw, pwFile string) (map[string]string, runResult) {
	t.Helper()
	res := runBash(t, s.env("BASE="+base, "PW="+pw, "PW_FILE="+pwFile), "-c", libDriver)
	got := map[string]string{}
	for _, line := range strings.Split(res.stdout, "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			got[k] = v
		}
	}
	return got, res
}

func TestFirstLoginPicksANewPasswordAndSavesIt(t *testing.T) {
	s := newSandbox(t)
	f, srv := newFakeSharko(t, firstPW, true)
	// A file left with loose rights must end up private.
	if err := os.WriteFile(s.pwFile, []byte(firstPW), 0o644); err != nil {
		t.Fatal(err)
	}

	got, res := runLib(t, s, srv.URL, firstPW, s.pwFile)
	if got["rc"] != "0" {
		t.Fatalf("sharko_admin_login failed at the first login:\n%s", res.both())
	}
	pw, must, _, changes, _ := f.snapshot()
	if len(changes) != 1 {
		t.Fatalf("update-password was called %d times, want once:\n%s", len(changes), res.both())
	}
	c := changes[0]
	if c.auth != "Bearer synthetic-token-lo24" {
		t.Errorf("update-password was sent with Authorization %q, want the login token", c.auth)
	}
	if c.current != firstPW {
		t.Errorf("update-password current_password = %q, want the first password", c.current)
	}
	if !newPasswordShape.MatchString(c.next) {
		t.Errorf("the new password %q is not 32 hex characters", c.next)
	}
	if must || pw != c.next {
		t.Fatalf("Sharko still asks for a new password (mark=%v)", must)
	}
	if got["token"] != "synthetic-token-lo24" || got["password"] != c.next || got["changed"] != "1" || got["status"] != "200" {
		t.Errorf("results = %v, want the token, the new password, changed=1, status=200", got)
	}
	if saved := fileText(s.pwFile); saved != c.next {
		t.Errorf("%s holds %q, want the new password %q", s.pwFile, saved, c.next)
	}
	if m := fileMode(t, s.pwFile); m != 0o600 {
		t.Errorf("%s has mode %o, want 600", s.pwFile, m)
	}
	if _, err := os.Stat(s.pwFile + ".new"); !os.IsNotExist(err) {
		t.Errorf("%s.new is left behind after a change that worked", s.pwFile)
	}
	want := "first login: Sharko asked for a new admin password, so this script picked one and saved it in " + s.pwFile + "\n"
	if res.stderr != want {
		t.Errorf("stderr = %q, want exactly %q", res.stderr, want)
	}
	assertNoPasswordOnCurlArgv(t, s, firstPW, c.next)
}

func TestFirstLoginWithoutAFileStillChangesThePassword(t *testing.T) {
	s := newSandbox(t)
	f, srv := newFakeSharko(t, firstPW, true)

	got, res := runLib(t, s, srv.URL, firstPW, "")
	if got["rc"] != "0" || got["changed"] != "1" {
		t.Fatalf("results = %v:\n%s", got, res.both())
	}
	pw, must, _, _, _ := f.snapshot()
	if must || pw != got["password"] {
		t.Errorf("the password Sharko holds (%q) is not the one returned (%q)", pw, got["password"])
	}
	want := "first login: Sharko asked for a new admin password, so this script picked one\n"
	if res.stderr != want {
		t.Errorf("stderr = %q, want exactly %q", res.stderr, want)
	}
	if entries, _ := filepath.Glob(filepath.Join(s.dir, "*.new")); len(entries) != 0 {
		t.Errorf("a .new file was made with no password file given: %v", entries)
	}
}

func TestLoginWithoutTheMarkChangesNothing(t *testing.T) {
	s := newSandbox(t)
	f, srv := newFakeSharko(t, firstPW, false)
	if err := os.WriteFile(s.pwFile, []byte("keep-me"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, res := runLib(t, s, srv.URL, firstPW, s.pwFile)
	if got["rc"] != "0" || got["changed"] != "0" || got["password"] != firstPW || got["token"] == "" {
		t.Fatalf("results = %v:\n%s", got, res.both())
	}
	if _, _, _, changes, _ := f.snapshot(); len(changes) != 0 {
		t.Errorf("update-password was called although Sharko did not ask: %v", changes)
	}
	if saved := fileText(s.pwFile); saved != "keep-me" {
		t.Errorf("the password file was changed to %q", saved)
	}
	if res.stderr != "" {
		t.Errorf("a plain login said something on stderr: %q", res.stderr)
	}
}

func TestRefusedChangeLeavesThePasswordFileAlone(t *testing.T) {
	s := newSandbox(t)
	f, srv := newFakeSharko(t, firstPW, true)
	f.setRefuseChange(500)
	if err := os.WriteFile(s.pwFile, []byte("keep-me"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, res := runLib(t, s, srv.URL, firstPW, s.pwFile)
	if got["rc"] != "1" {
		t.Fatalf("a refused change was reported as a login that worked: %v", got)
	}
	if saved := fileText(s.pwFile); saved != "keep-me" {
		t.Errorf("the password file was changed to %q although Sharko refused the change", saved)
	}
	if _, err := os.Stat(s.pwFile + ".new"); !os.IsNotExist(err) {
		t.Errorf("%s.new is left behind after a refused change", s.pwFile)
	}
	want := "Sharko asks for a new admin password, and the change was refused (HTTP 500)\n"
	if res.stderr != want {
		t.Errorf("stderr = %q, want exactly %q", res.stderr, want)
	}
	if !strings.Contains(got["response"], "synthetic refusal") {
		t.Errorf("SHARKO_LOGIN_RESPONSE = %q, want Sharko's answer", got["response"])
	}
	if got["token"] != "" || got["password"] != "" {
		t.Errorf("a refused change left a token or password set: %v", got)
	}
}

func TestWrongPasswordSaysTheStatus(t *testing.T) {
	s := newSandbox(t)
	f, srv := newFakeSharko(t, firstPW, true)

	got, res := runLib(t, s, srv.URL, "synthetic-wrong-pw", s.pwFile)
	if got["rc"] != "1" || got["status"] != "401" {
		t.Fatalf("results = %v, want rc=1 status=401:\n%s", got, res.both())
	}
	want := "login failed (HTTP 401, no token in the answer)\n"
	if res.stderr != want {
		t.Errorf("stderr = %q, want exactly %q", res.stderr, want)
	}
	if _, _, _, changes, _ := f.snapshot(); len(changes) != 0 {
		t.Errorf("update-password was called after a refused login")
	}
	if fileText(s.pwFile) != "" {
		t.Errorf("a password file was written after a refused login")
	}
}

func TestNoAnswerIsStatus000(t *testing.T) {
	s := newSandbox(t)
	_, srv := newFakeSharko(t, firstPW, false)
	base := srv.URL
	srv.Close()

	got, res := runLib(t, s, base, firstPW, s.pwFile)
	if got["rc"] != "1" || got["status"] != "000" {
		t.Fatalf("results = %v, want rc=1 status=000:\n%s", got, res.both())
	}
	if want := "login failed (HTTP 000, no token in the answer)\n"; res.stderr != want {
		t.Errorf("stderr = %q, want exactly %q", res.stderr, want)
	}
}

func TestNoPasswordSaysSo(t *testing.T) {
	s := newSandbox(t)
	got, res := runLib(t, s, "http://127.0.0.1:1", "", s.pwFile)
	if got["rc"] != "1" {
		t.Fatalf("results = %v", got)
	}
	if want := "no admin password to log in with\n"; res.stderr != want {
		t.Errorf("stderr = %q, want exactly %q", res.stderr, want)
	}
}

// TestPasswordFromLog reads the start-up block Sharko prints once, and the
// two older forms. The structured line of today carries only the user name,
// which the old scripts grepped and then found no password in.
func TestPasswordFromLog(t *testing.T) {
	s := newSandbox(t)
	cases := []struct {
		name string
		log  string
		want string
	}{
		{
			name: "start-up block",
			log: `time=2026-11-30T10:00:00Z level=INFO msg="bootstrap admin generated" username=admin
=== BOOTSTRAP ADMIN CREDENTIAL ===
username: admin
password: synthetic-banner-pw-01
This is the only time this credential will be shown. Store it securely.
=== END BOOTSTRAP ADMIN CREDENTIAL ===
time=2026-11-30T10:00:01Z level=INFO msg="server listening"`,
			want: "synthetic-banner-pw-01",
		},
		{
			name: "start-up block when no users were set up",
			log: `=== INITIAL ADMIN CREDENTIAL (GENERATED) ===
username: admin
password: synthetic-initial-pw-04
No users were configured, so Sharko created this admin user. Store the password securely.
=== END INITIAL ADMIN CREDENTIAL ===
time=2026-11-30T10:00:00Z level=INFO msg="no users were configured, so Sharko created an admin user" username=admin`,
			want: "synthetic-initial-pw-04",
		},
		{
			name: "a password: line after the block has ended is not read",
			log:  "=== BOOTSTRAP ADMIN CREDENTIAL ===\nusername: admin\n=== END BOOTSTRAP ADMIN CREDENTIAL ===\npassword: not-the-admin-pw",
			want: "",
		},
		{
			name: "older JSON line",
			log:  `{"time":"2026-11-30T10:00:00Z","msg":"bootstrap admin generated","username":"admin","password":"synthetic-json-pw-02"}`,
			want: "synthetic-json-pw-02",
		},
		{
			name: "older text line",
			log:  `time=2026-11-30T10:00:00Z level=INFO msg="bootstrap admin generated" username=admin password=synthetic-kv-pw-03 note=x`,
			want: "synthetic-kv-pw-03",
		},
		{
			name: "user name only (a restart: Sharko does not print the password again)",
			log:  `time=2026-11-30T10:00:00Z level=INFO msg="bootstrap admin generated" username=admin`,
			want: "",
		},
		{
			name: "a password: line outside the block is not the admin password",
			log:  "password: not-the-admin-pw\nlevel=INFO msg=ready",
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := runBash(t, s.env("LOG="+tc.log), "-c", `. scripts/lib/sharko-login.sh; printf '%s\n' "$LOG" | sharko_password_from_log`)
			if got := strings.TrimSuffix(res.stdout, "\n"); got != tc.want {
				t.Errorf("sharko_password_from_log = %q, want %q\n%s", got, tc.want, res.both())
			}
		})
	}
}
