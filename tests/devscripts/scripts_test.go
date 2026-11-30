package devscripts

// scripts_test.go — the five dev scripts that log in as admin, run for real
// against the fake Sharko (LO-24).

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// kindStub says the dev cluster exists; every other kind call does nothing.
const kindStub = `#!/bin/sh
echo "kind $*" >> "$STUB_LOG"
[ "$1 $2" = "get clusters" ] && echo "${KIND_CLUSTER_NAME:-sharko-e2e}"
exit 0
`

func withKindStub(t *testing.T, s *sandbox) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.bin, "kind"), []byte(kindStub), 0o755); err != nil {
		t.Fatal(err)
	}
}

// exportedPassword reads `export ADMIN_PW=...` from a script's output.
var exportedPassword = regexp.MustCompile(`(?m)^\s*export ADMIN_PW=(\S+)$`)

func exportedPW(t *testing.T, out string) string {
	t.Helper()
	m := exportedPassword.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no `export ADMIN_PW=` line in the output:\n%s", out)
	}
	return m[1]
}

// TestSharkoDevLoginPicksANewPasswordAndCredsShowsIt runs
// `sharko-dev.sh login --export` right after an install: no cache file, the
// first password in sharko-initial-admin-secret, and Sharko asking for a new
// one. Then `creds` must show the new password, not the first one that the
// Secret (here still readable) holds.
func TestSharkoDevLoginPicksANewPasswordAndCredsShowsIt(t *testing.T) {
	s := newSandbox(t)
	f, srv := newFakeSharko(t, firstPW, true)
	env := s.env("SHARKO_LOCAL_PORT="+port(t, srv), "STUB_SECRET_PW="+firstPW)

	res := runBash(t, env, "scripts/sharko-dev.sh", "login", "--export")
	if res.code != 0 {
		t.Fatalf("login --export exit %d:\n%s", res.code, res.both())
	}
	pw, must, _, changes, _ := f.snapshot()
	if must || len(changes) != 1 || changes[0].current != firstPW {
		t.Fatalf("Sharko was not given a new password (mark=%v, changes=%v):\n%s", must, changes, res.both())
	}
	if got := exportedPW(t, res.stdout); got != pw {
		t.Errorf("login exported ADMIN_PW=%q, want the new password %q", got, pw)
	}
	if !strings.Contains(res.stdout, "export TOKEN=synthetic-token-lo24\n") {
		t.Errorf("login did not export the token:\n%s", res.stdout)
	}
	if saved := fileText(s.pwFile); saved != pw {
		t.Errorf("the cache file holds %q, want the new password", saved)
	}
	if m := fileMode(t, s.pwFile); m != 0o600 {
		t.Errorf("the cache file has mode %o, want 600", m)
	}
	assertNoPasswordOnCurlArgv(t, s, firstPW, pw)

	creds := runBash(t, env, "scripts/sharko-dev.sh", "creds", "--quiet")
	if creds.code != 0 {
		t.Fatalf("creds --quiet exit %d:\n%s", creds.code, creds.both())
	}
	if got := strings.TrimSpace(creds.stdout); got != pw {
		t.Errorf("creds printed %q, want the password that works now (%q), not the first one", got, pw)
	}

	again := runBash(t, env, "scripts/sharko-dev.sh", "login", "--export")
	if again.code != 0 {
		t.Fatalf("the second login failed:\n%s", again.both())
	}
	if _, _, _, changes, _ := f.snapshot(); len(changes) != 1 {
		t.Errorf("the second login changed the password again (%d changes)", len(changes))
	}
	if got := exportedPW(t, again.stdout); got != pw {
		t.Errorf("the second login exported %q, want %q", got, pw)
	}
}

// TestSharkoDevLoginGetsPastAStaleCacheFile — a cache file left from an older
// install holds a password the new install refuses. login tries the Secret.
func TestSharkoDevLoginGetsPastAStaleCacheFile(t *testing.T) {
	s := newSandbox(t)
	f, srv := newFakeSharko(t, firstPW, true)
	if err := os.WriteFile(s.pwFile, []byte("synthetic-stale-pw"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := s.env("SHARKO_LOCAL_PORT="+port(t, srv), "STUB_SECRET_PW="+firstPW)

	res := runBash(t, env, "scripts/sharko-dev.sh", "login", "--export")
	if res.code != 0 {
		t.Fatalf("login --export exit %d:\n%s", res.code, res.both())
	}
	want := "that password was refused; trying the one in " + s.pwFile + " or sharko-initial-admin-secret"
	if !strings.Contains(res.stderr, want) {
		t.Errorf("login did not say it is trying another password; want %q in:\n%s", want, res.stderr)
	}
	pw, must, logins, _, _ := f.snapshot()
	if must {
		t.Fatalf("the password was not changed:\n%s", res.both())
	}
	if len(logins) != 2 || logins[0] != "synthetic-stale-pw" || logins[1] != firstPW {
		t.Errorf("logins tried %v, want the cache file then the Secret", logins)
	}
	if saved := fileText(s.pwFile); saved != pw {
		t.Errorf("the cache file holds %q, want the new password", saved)
	}
}

// TestDevRebuildPicksANewPasswordAtTheFirstLogin runs the whole
// dev-rebuild.sh with every cluster tool stubbed.
func TestDevRebuildPicksANewPasswordAtTheFirstLogin(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cache     string
		wantTries []string
		wantSay   string
	}{
		{name: "fresh install", cache: "", wantTries: []string{firstPW}, wantSay: "      ok (from sharko-initial-admin-secret, length 23)"},
		{name: "stale cache file", cache: "synthetic-stale-pw", wantTries: []string{"synthetic-stale-pw", firstPW}, wantSay: "      the cached password was refused; trying sharko-initial-admin-secret"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			withKindStub(t, s)
			f, srv := newFakeSharko(t, firstPW, true)
			if tc.cache != "" {
				if err := os.WriteFile(s.pwFile, []byte(tc.cache), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			res := runBash(t, s.env("SHARKO_LOCAL_PORT="+port(t, srv), "STUB_SECRET_PW="+firstPW), "scripts/dev-rebuild.sh")
			if res.code != 0 {
				t.Fatalf("dev-rebuild.sh exit %d:\n%s", res.code, res.both())
			}
			pw, must, logins, _, _ := f.snapshot()
			if must {
				t.Fatalf("the password was not changed:\n%s", res.both())
			}
			if strings.Join(logins, ",") != strings.Join(tc.wantTries, ",") {
				t.Errorf("logins tried %v, want %v", logins, tc.wantTries)
			}
			// PRE-AUTH-6: the password is never printed; the export line
			// reads it from the cache file.
			if strings.Contains(res.both(), pw) {
				t.Errorf("dev-rebuild printed the admin password:\n%s", res.both())
			}
			if want := "  export ADMIN_PW=\"$(cat " + s.pwFile + ")\"\n"; !strings.Contains(res.stdout, want) {
				t.Errorf("dev-rebuild did not print %q:\n%s", want, res.stdout)
			}
			if got := evalExports(t, s, res.stdout); got["ADMIN_PW"] != pw || got["TOKEN"] != "synthetic-token-lo24" {
				t.Errorf("pasting the printed lines gives %v, want the new password and the token", got)
			}
			if saved := fileText(s.pwFile); saved != pw {
				t.Errorf("the cache file holds %q, want the new password", saved)
			}
			for _, want := range []string{"[5/6] finding the admin password\n", tc.wantSay + "\n"} {
				if !strings.Contains(res.stdout, want) {
					t.Errorf("dev-rebuild did not say %q:\n%s", want, res.stdout)
				}
			}
		})
	}
}

// functionText cuts one shell function out of a script, from `name() {` to
// the first `}` at the start of a line.
func functionText(t *testing.T, src, name string) string {
	t.Helper()
	re := regexp.MustCompile(`(?ms)^` + regexp.QuoteMeta(name) + `\(\) \{\n.*?^\}\n`)
	m := re.FindString(src)
	if m == "" {
		t.Fatalf("function %s() not found", name)
	}
	return m
}

// TestSmokeLoginTriesTheCacheFileAndKeepsTheNewPassword runs smoke.sh's own
// sharko_login function: a stale $ADMIN_PW is refused, the cache file holds
// the first password, and Sharko asks for a new one.
func TestSmokeLoginTriesTheCacheFileAndKeepsTheNewPassword(t *testing.T) {
	s := newSandbox(t)
	f, srv := newFakeSharko(t, firstPW, true)
	if err := os.WriteFile(s.pwFile, []byte(firstPW), 0o600); err != nil {
		t.Fatal(err)
	}
	fn := functionText(t, readFile(t, filepath.Join(repoRoot(t), "scripts", "smoke.sh")), "sharko_login")
	driver := `. scripts/lib/sharko-login.sh
eval "$FN"
TOKEN=""
if sharko_login; then echo "rc=0"; else echo "rc=1"; fi
printf 'token=%s\nadmin_pw=%s\n' "$TOKEN" "$ADMIN_PW"
`
	res := runBash(t, s.env("FN="+fn, "HOST="+srv.URL, "ADMIN_PW=synthetic-stale-pw"), "-c", driver)
	if !strings.Contains(res.stdout, "rc=0\n") {
		t.Fatalf("sharko_login failed:\n%s", res.both())
	}
	pw, must, logins, _, _ := f.snapshot()
	if must || strings.Join(logins, ",") != "synthetic-stale-pw,"+firstPW {
		t.Fatalf("mark=%v logins=%v, want the stale password then the cache file, and a change", must, logins)
	}
	if !strings.Contains(res.stdout, "token=synthetic-token-lo24\n") || !strings.Contains(res.stdout, "admin_pw="+pw+"\n") {
		t.Errorf("sharko_login did not set TOKEN and the new ADMIN_PW:\n%s", res.stdout)
	}
	if saved := fileText(s.pwFile); saved != pw {
		t.Errorf("the cache file holds %q, want the new password", saved)
	}
}

// TestThirdPartyCatalogSmokeWorksAtTheFirstLogin runs the whole catalog smoke
// against a Sharko that asks for a new password. Before LO-24 the catalog
// read after the login got 403 must_change_password.
func TestThirdPartyCatalogSmokeWorksAtTheFirstLogin(t *testing.T) {
	realTool(t, "jq")
	s := newSandbox(t)
	f, srv := newFakeSharko(t, firstPW, true)
	res := runBash(t, s.env("SHARKO_URL="+srv.URL, "ADMIN_PW="+firstPW, "SHARKO_THIRDPARTY_URL="+thirdPartyURL),
		"scripts/smoke/third-party-catalog.sh")
	if res.code != 0 {
		t.Fatalf("third-party-catalog.sh exit %d:\n%s", res.code, res.both())
	}
	pw, must, _, _, refused := f.snapshot()
	if must || len(refused) != 0 {
		t.Fatalf("mark=%v, refused calls %v", must, refused)
	}
	if saved := fileText(s.pwFile); saved != pw {
		t.Errorf("the new password is not in SHARKO_DEV_PW_CACHE (holds %q)", saved)
	}
	if want := "first login: Sharko asked for a new admin password, so this script picked one and saved it in " + s.pwFile; !strings.Contains(res.stderr, want) {
		t.Errorf("the script did not say where the new password is; want %q in:\n%s", want, res.stderr)
	}
	assertNoPasswordOnCurlArgv(t, s, firstPW, pw)
	assertNoTokenOnCurlArgv(t, s)
}

func TestThirdPartyCatalogHelpShowsTheWholeHeader(t *testing.T) {
	s := newSandbox(t)
	res := runBash(t, s.env(), "scripts/smoke/third-party-catalog.sh", "--help")
	if res.code != 0 {
		t.Fatalf("--help exit %d:\n%s", res.code, res.both())
	}
	for _, want := range []string{
		"FIRST LOGIN\n",
		"  When Sharko asks for a new admin password (the first login after an\n",
		"  password, changes it, and saves it in SHARKO_DEV_PW_CACHE. Use that\n",
		"  curl, jq, python3\n",
		// The last line of the header. The old help range stopped one line
		// short of it.
		"    - verified matches $SHARKO_EXPECT_VERIFIED (when SHARKO_EXPECT_VERIFIED=true)\n",
	} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("--help does not show %q:\n%s", want, res.stdout)
		}
	}
	if strings.Contains(res.stdout, "set -u") {
		t.Errorf("--help runs past the header into the code:\n%s", res.stdout)
	}
}

// loginScripts are the scripts that log in as admin. Each must do it through
// lib/sharko-login.sh, so each one handles the first login.
var loginScripts = []string{
	"scripts/dev-rebuild.sh",
	"scripts/sharko-dev.sh",
	"scripts/smoke.sh",
	"scripts/smoke/third-party-catalog.sh",
	"scripts/eks-live-test.sh",
}

// ownLoginCall matches a quoted login address built from a variable, the way
// the scripts used to call curl themselves.
var ownLoginCall = regexp.MustCompile(`"[^"\s]*\$\{?[A-Za-z_]+\}?[^"\s]*/api/v1/auth/login"`)

func TestEveryLoginScriptUsesTheSharedLogin(t *testing.T) {
	for _, rel := range loginScripts {
		src := readFile(t, filepath.Join(repoRoot(t), rel))
		if !strings.Contains(src, "/lib/sharko-login.sh\"") {
			t.Errorf("%s does not source lib/sharko-login.sh", rel)
		}
		if !strings.Contains(src, "sharko_admin_login ") {
			t.Errorf("%s does not log in through sharko_admin_login", rel)
		}
		if m := ownLoginCall.FindString(src); m != "" {
			t.Errorf("%s still posts to the login itself (%s); that skips the new password Sharko asks for", rel, m)
		}
		for _, banned := range []string{
			`"username":"admin","password":"%s"`,
			`\"username\":\"admin\",\"password\":\"`,
			"extract_pw_from_log",
			`grep "bootstrap admin generated"`,
			`grep -q "bootstrap admin generated"`,
		} {
			if strings.Contains(src, banned) {
				t.Errorf("%s still has %q", rel, banned)
			}
		}
	}
}

// TestCredsReadsTheCacheFileFirst — the cache file holds the password that
// works now; the Secret holds the first one, which only lets you pick a new
// one. The order is pinned in the code and in the help.
func TestCredsReadsTheCacheFileFirst(t *testing.T) {
	src := readFile(t, filepath.Join(repoRoot(t), "scripts", "sharko-dev.sh"))
	body := functionText(t, src, "do_creds")
	iCache := strings.Index(body, `if [ -r "${SHARKO_DEV_PW_CACHE}" ]; then`)
	iSecret := strings.Index(body, "pw=$(kctl get secret -n \"${SHARKO_NAMESPACE}\" sharko-initial-admin-secret")
	if iCache < 0 || iSecret < 0 || iCache > iSecret {
		t.Errorf("do_creds must read the cache file before the Secret (cache at %d, Secret at %d)", iCache, iSecret)
	}

	rebuild := readFile(t, filepath.Join(repoRoot(t), "scripts", "dev-rebuild.sh"))
	step5 := rebuild[strings.Index(rebuild, `echo "[5/6] finding the admin password"`):]
	iCache = strings.Index(step5, `if [ -r "$PW_CACHE" ]; then`)
	iSecret = strings.Index(step5, "sharko-initial-admin-secret")
	if iCache < 0 || iSecret < 0 || iCache > iSecret {
		t.Errorf("dev-rebuild.sh must read the cache file before the Secret (cache at %d, Secret at %d)", iCache, iSecret)
	}
}

// TestDevScriptSentences pins every sentence LO-24 changed in the dev
// scripts, and bans the old ones.
func TestDevScriptSentences(t *testing.T) {
	for _, tc := range []struct {
		script string
		want   []string
		banned []string
	}{
		{
			script: "scripts/sharko-dev.sh",
			want: []string{
				`log_info "first login as admin (picks the new password Sharko asks for)"`,
				`log_ok "admin password saved in ${SHARKO_DEV_PW_CACHE} (show it: ./scripts/sharko-dev.sh creds)"`,
				`log_warn "could not log in as admin yet — try: ./scripts/sharko-dev.sh login"`,
				"  1. ~/.sharko-dev-pw cache file (the password that works now: login saves\n     the new password here when Sharko asks for one at the first login)\n",
				"  2. kubectl get secret sharko-initial-admin-secret (the first password;\n     Sharko deletes this Secret once that password is changed)\n",
				"  3. Current pod logs (the start-up block that shows the first password)\n",
				"The first password from the Secret or the logs only lets you pick a new\none. Run 'login' to do that: it picks a new password and saves it in the\ncache file, so 'creds' shows the new one afterwards.\n",
				`echo "         1. cache file ${SHARKO_DEV_PW_CACHE}" >&2`,
				`echo "         2. kubectl get secret sharko-initial-admin-secret (V124-6.3)" >&2`,
				`echo "         3. current pod logs (the start-up block with the first password)" >&2`,
				"At the first login (and after 'rotate') Sharko asks for a new password\nbefore it does anything else. login then picks a new random password,\nchanges it, and saves it in ${SHARKO_DEV_PW_CACHE}; the ADMIN_PW it\nemits is that new password.",
				`log_info "that password was refused; trying the one in ${SHARKO_DEV_PW_CACHE} or sharko-initial-admin-secret"`,
				"        log_fail \"login failed\"\n",
				// PRE-AUTH-6: rotate no longer prints the password.
				"(LO-24). The cache file holds that one: the one that works now, not the\none reset-admin printed. The default output does not print it; 'creds'\nshows it, and --export prints it for eval.\n",
				`printf '       New password saved in %s (show it: ./scripts/sharko-dev.sh creds)\n' "${SHARKO_DEV_PW_CACHE}"`,
				`log_warn "the new password could not be saved in ${SHARKO_DEV_PW_CACHE}, so 'creds' cannot show it; next time run: eval \"\$(./scripts/sharko-dev.sh rotate --export)\""`,
			},
			banned: []string{
				"(LO-24). The password this command prints is that one: the one that\nworks now, not the one reset-admin printed.\n",
				`printf '       New password: %s\n'`,
				"extracting bootstrap admin password",
				"could not auto-extract password",
				"(V124-6.3 — primary)",
				"  2. ~/.sharko-dev-pw cache file\n",
				"  3. Current pod logs (kubectl logs)\n",
				"current pod logs (bootstrap line)",
				"login failed (no token in response)",
				// stderr from the login must never reach eval.
				"do_login --export 2>&1",
			},
		},
		{
			script: "scripts/dev-rebuild.sh",
			want: []string{
				`echo "[5/6] finding the admin password"`,
				`echo "      the cached password was refused; trying sharko-initial-admin-secret"`,
				// PRE-AUTH-6, PRE-BL-1, PRE-AUTH-7.
				"#   source scripts/dev-rebuild.sh    # exports $ADMIN_PW and $TOKEN into your shell\n#                                    # (bash or zsh)\n#   ./scripts/dev-rebuild.sh         # prints the export commands for you to copy;\n#                                    # the password is read from the cache file,\n#                                    # never printed\n",
				`printf '  export ADMIN_PW="$(cat %q)"\n' "$PW_CACHE"`,
				`printf '  export TOKEN=%q\n' "$token"`,
				`echo "  The admin password could not be saved in ${PW_CACHE}, so there is no line for it."`,
				`echo "  Run 'source scripts/dev-rebuild.sh' to get \$ADMIN_PW in your shell."`,
			},
			banned: []string{
				"[5/6] extracting bootstrap admin password",
				`echo "  export ADMIN_PW=$admin_pw"`,
				`echo "  export TOKEN=$token"`,
				"#   ./scripts/dev-rebuild.sh         # prints the export commands for you to copy\n",
				// zsh has no BASH_SOURCE; the script's own path is in
				// $_DEV_REBUILD_SELF.
				`dirname "${BASH_SOURCE[0]}"`,
				`sed -n '2,52p'`,
			},
		},
		{
			script: "scripts/smoke.sh",
			want:   []string{`echo "Sharko answered: ${SHARKO_LOGIN_RESPONSE}" >&2`},
			banned: []string{
				"login request failed (network?)",
				"login response malformed or auth failed",
				"login returned empty token",
			},
		},
	} {
		src := readFile(t, filepath.Join(repoRoot(t), tc.script))
		for _, w := range tc.want {
			if !strings.Contains(src, w) {
				t.Errorf("%s does not say %q", tc.script, w)
			}
		}
		for _, b := range tc.banned {
			if strings.Contains(src, b) {
				t.Errorf("%s still says %q", tc.script, b)
			}
		}
	}
}

// TestReadyChecksTheMarkBeforeReusingAToken — `ready` reuses a $TOKEN that
// /users/me accepts. A token from a login that never changed the password is
// accepted by /users/me (it answers 200 with the mark) but refused everywhere
// else, so the mark must be checked too.
func TestReadyChecksTheMarkBeforeReusingAToken(t *testing.T) {
	src := readFile(t, filepath.Join(repoRoot(t), "scripts", "sharko-dev.sh"))
	if !strings.Contains(src, `grep -q '"must_change_password": *true'`) {
		t.Errorf("ready reuses a $TOKEN without checking Sharko's must_change_password mark")
	}
}
