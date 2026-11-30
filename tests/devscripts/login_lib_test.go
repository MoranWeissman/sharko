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
	assertNoTokenOnCurlArgv(t, s)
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
	f.setRefuseChange(400)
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
	want := "Sharko asks for a new admin password, and the change was refused (HTTP 400)\n"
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

// unknownChangeSentence is what the lib says when the change got no answer,
// or an error answer that is not a refusal (leftover BLIND-4).
func unknownChangeSentence(code, pending string) string {
	return "Sharko asks for a new admin password, but it is not known whether the change worked (HTTP " + code +
		"). The new password is kept in " + pending + ", and the next login tries it.\n"
}

// BLIND-4: a change that gets no answer may have gone through. The lib used
// to delete <file>.new on every answer that was not 200, so a change that
// worked behind a timeout left nobody holding the new password.
func TestChangeWithNoAnswerKeepsTheNewPassword(t *testing.T) {
	s := newSandbox(t)
	f, srv := newFakeSharko(t, firstPW, true)
	f.setDropChangeAnswer()
	if err := os.WriteFile(s.pwFile, []byte(firstPW), 0o600); err != nil {
		t.Fatal(err)
	}

	got, res := runLib(t, s, srv.URL, firstPW, s.pwFile)
	if got["rc"] != "1" {
		t.Fatalf("a change with no answer was reported as a login that worked: %v\n%s", got, res.both())
	}
	pw, must, _, changes, _ := f.snapshot()
	if len(changes) != 1 || must || pw != changes[0].next {
		t.Fatalf("test setup: the fake should have taken the new password (changes=%d mark=%v)", len(changes), must)
	}
	if kept := fileText(s.pwFile + ".new"); kept != pw {
		t.Errorf("%s.new holds %q, want the password Sharko now takes, %q", s.pwFile, kept, pw)
	}
	if m := fileMode(t, s.pwFile+".new"); m != 0o600 {
		t.Errorf("%s.new has mode %o, want 600", s.pwFile, m)
	}
	if saved := fileText(s.pwFile); saved != firstPW {
		t.Errorf("the password file was changed to %q before the change was known to work", saved)
	}
	if want := unknownChangeSentence("000", s.pwFile+".new"); res.stderr != want {
		t.Errorf("stderr = %q, want exactly %q", res.stderr, want)
	}
	if strings.Contains(res.stderr, "refused") {
		t.Errorf("a change with no answer is called refused: %q", res.stderr)
	}

	// The next run logs in with the old password, which Sharko now refuses,
	// and then with the kept one.
	got, res = runLib(t, s, srv.URL, firstPW, s.pwFile)
	if got["rc"] != "0" || got["password"] != pw || got["changed"] != "0" || got["token"] == "" {
		t.Fatalf("the next login did not use the kept password: %v\n%s", got, res.both())
	}
	if saved := fileText(s.pwFile); saved != pw {
		t.Errorf("%s holds %q, want the kept password %q", s.pwFile, saved, pw)
	}
	if _, err := os.Stat(s.pwFile + ".new"); !os.IsNotExist(err) {
		t.Errorf("%s.new is still there after it was moved into %s", s.pwFile, s.pwFile)
	}
	want := "the new admin password kept in " + s.pwFile + ".new works, so it is now in " + s.pwFile + "\n"
	if res.stderr != want {
		t.Errorf("stderr = %q, want exactly %q", res.stderr, want)
	}
	if _, _, _, changes, _ := f.snapshot(); len(changes) != 1 {
		t.Errorf("the next login changed the password again (%d changes)", len(changes))
	}
	assertNoPasswordOnCurlArgv(t, s, firstPW, pw)
	assertNoTokenOnCurlArgv(t, s)
}

func TestChangeWithAServerErrorKeepsTheNewPassword(t *testing.T) {
	s := newSandbox(t)
	f, srv := newFakeSharko(t, firstPW, true)
	f.setRefuseChange(502)

	got, res := runLib(t, s, srv.URL, firstPW, s.pwFile)
	if got["rc"] != "1" {
		t.Fatalf("results = %v:\n%s", got, res.both())
	}
	_, _, _, changes, _ := f.snapshot()
	if len(changes) != 1 {
		t.Fatalf("update-password was called %d times, want once", len(changes))
	}
	if kept := fileText(s.pwFile + ".new"); kept != changes[0].next {
		t.Errorf("%s.new holds %q, want the new password %q", s.pwFile, kept, changes[0].next)
	}
	if want := unknownChangeSentence("502", s.pwFile+".new"); res.stderr != want {
		t.Errorf("stderr = %q, want exactly %q", res.stderr, want)
	}
	if !strings.Contains(got["response"], "synthetic refusal") {
		t.Errorf("SHARKO_LOGIN_RESPONSE = %q, want Sharko's answer", got["response"])
	}

	// Sharko did not take it: the next login with the old password works
	// and asks again, and the kept password is never tried.
	f.setRefuseChange(0)
	got, res = runLib(t, s, srv.URL, firstPW, s.pwFile)
	if got["rc"] != "0" || got["changed"] != "1" {
		t.Fatalf("the next login did not pick a new password: %v\n%s", got, res.both())
	}
	_, _, logins, _, _ := f.snapshot()
	for _, l := range logins {
		if l == changes[0].next {
			t.Errorf("the kept password was tried although the old one worked: logins %v", logins)
		}
	}
}

func TestChangeWithNoAnswerAndNoFileSaysItIsNotKnown(t *testing.T) {
	s := newSandbox(t)
	f, srv := newFakeSharko(t, firstPW, true)
	f.setDropChangeAnswer()

	got, res := runLib(t, s, srv.URL, firstPW, "")
	if got["rc"] != "1" {
		t.Fatalf("results = %v:\n%s", got, res.both())
	}
	if want := "Sharko asks for a new admin password, but it is not known whether the change worked (HTTP 000)\n"; res.stderr != want {
		t.Errorf("stderr = %q, want exactly %q", res.stderr, want)
	}
}

func TestAKeptPasswordThatIsRefusedTooIsDropped(t *testing.T) {
	s := newSandbox(t)
	f, srv := newFakeSharko(t, firstPW, false)
	f.setPassword("synthetic-someone-else-pw", false)
	if err := os.WriteFile(s.pwFile+".new", []byte("synthetic-kept-but-wrong"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, res := runLib(t, s, srv.URL, firstPW, s.pwFile)
	if got["rc"] != "1" || got["status"] != "401" {
		t.Fatalf("results = %v, want rc=1 status=401:\n%s", got, res.both())
	}
	if want := "login failed (HTTP 401, no token in the answer)\n"; res.stderr != want {
		t.Errorf("stderr = %q, want exactly %q", res.stderr, want)
	}
	if _, err := os.Stat(s.pwFile + ".new"); !os.IsNotExist(err) {
		t.Errorf("%s.new is still there although Sharko refused it too", s.pwFile)
	}
	if _, _, logins, _, _ := f.snapshot(); len(logins) != 2 || logins[1] != "synthetic-kept-but-wrong" {
		t.Errorf("logins = %v, want the given password and then the kept one", logins)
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
