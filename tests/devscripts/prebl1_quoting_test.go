package devscripts

// prebl1_quoting_test.go — the export lines the dev scripts print
// (leftovers PRE-BL-1, PRE-AUTH-6, PRE-AUTH-7).
//
//   - PRE-BL-1: `printf 'export ADMIN_PW=%s\n'` printed the value as it was.
//     A password with a space, a ; or $(...) broke the line, or ran a
//     command, in the shell that pasted or eval'd it. Every value is printed
//     with %q now.
//   - PRE-AUTH-6: dev-rebuild.sh and `sharko-dev.sh rotate` printed the
//     admin password when nobody asked for it. dev-rebuild prints a line that
//     reads the cache file; rotate says where the password is.
//   - PRE-AUTH-7: dev-rebuild.sh found its own folder through BASH_SOURCE,
//     which zsh does not set, so `source scripts/dev-rebuild.sh` from zsh
//     could not find its libraries.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// nastyPW holds every character that broke the old unquoted export line. The
// $(...) part would make the canary file if the line ran it.
const nastyPW = `synthetic pw; $(touch CANARY) 'q' "d" \ end`

// evalExports runs the lines in bash, the way `eval "$(...)"` or a paste
// does, and returns what they set. It fails the test when the lines ran a
// command (the canary file).
func evalExports(t *testing.T, s *sandbox, out string) map[string]string {
	t.Helper()
	return evalExportsIn(t, s, "/bin/bash", out)
}

func evalExportsIn(t *testing.T, s *sandbox, shell, out string) map[string]string {
	t.Helper()
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "export ") {
			lines = append(lines, l)
		}
	}
	work := t.TempDir()
	// Not $LINES: zsh keeps the terminal height in it.
	cmd := exec.Command(shell, "-c", `eval "$EXPORT_LINES"; for v in ADMIN_PW TOKEN ARGOCD_TOKEN; do printf '%s=%s\0' "$v" "$(printenv "$v")"; done`)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + s.dir, "EXPORT_LINES=" + strings.Join(lines, "\n")}
	cmd.Dir = work
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s could not run the printed lines:\n%s\n%s", shell, strings.Join(lines, "\n"), b)
	}
	if _, err := os.Stat(filepath.Join(work, "CANARY")); err == nil {
		t.Errorf("running the printed lines in %s ran a command from the password:\n%s", shell, strings.Join(lines, "\n"))
	}
	got := map[string]string{}
	for _, kv := range strings.Split(string(b), "\x00") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			got[k] = v
		}
	}
	return got
}

func TestExportLinesKeepAPasswordWithShellCharacters(t *testing.T) {
	s := newSandbox(t)
	_, srv := newFakeSharko(t, nastyPW, false)
	if err := os.WriteFile(s.pwFile, []byte(nastyPW), 0o600); err != nil {
		t.Fatal(err)
	}
	env := s.env("SHARKO_LOCAL_PORT=" + port(t, srv))

	for _, args := range [][]string{{"login", "--export"}, {"creds", "--export"}} {
		res := runBash(t, env, append([]string{"scripts/sharko-dev.sh"}, args...)...)
		if res.code != 0 {
			t.Fatalf("sharko-dev.sh %v exit %d:\n%s", args, res.code, res.both())
		}
		shells := []string{"/bin/bash"}
		if zsh, err := exec.LookPath("zsh"); err == nil {
			shells = append(shells, zsh)
		} else {
			t.Logf("zsh is not installed; the lines are checked in bash only")
		}
		for _, sh := range shells {
			got := evalExportsIn(t, s, sh, res.stdout)
			if got["ADMIN_PW"] != nastyPW {
				t.Errorf("%v pasted into %s gives ADMIN_PW=%q, want %q\n%s", args, sh, got["ADMIN_PW"], nastyPW, res.stdout)
			}
			if args[0] == "login" && got["TOKEN"] != "synthetic-token-lo24" {
				t.Errorf("%v pasted into %s gives TOKEN=%q", args, sh, got["TOKEN"])
			}
		}
	}
}

func TestEveryExportLineIsQuoted(t *testing.T) {
	src := readFile(t, filepath.Join(repoRoot(t), "scripts", "sharko-dev.sh"))
	n := 0
	for i, line := range strings.Split(src, "\n") {
		if !strings.Contains(line, "printf 'export ") {
			continue
		}
		n++
		if !strings.Contains(line, "=%q\\n'") {
			t.Errorf("scripts/sharko-dev.sh:%d prints a value without %%q: %s", i+1, strings.TrimSpace(line))
		}
	}
	if n < 14 {
		t.Errorf("found %d export lines in sharko-dev.sh, want the 14 of creds, login, rotate, argocd and ready", n)
	}
}

// TestDevRebuildPrintsALineThatReadsTheCacheFile — the cache file path is
// quoted too, so a HOME with a space still works.
func TestDevRebuildPrintsALineThatReadsTheCacheFile(t *testing.T) {
	s := newSandbox(t)
	withKindStub(t, s)
	f, srv := newFakeSharko(t, firstPW, true)
	cacheDir := filepath.Join(s.dir, "my dir")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(cacheDir, ".sharko-dev-pw")
	env := append(s.env("SHARKO_LOCAL_PORT="+port(t, srv), "STUB_SECRET_PW="+firstPW), "SHARKO_DEV_PW_CACHE="+cache)
	res := runBash(t, env, "scripts/dev-rebuild.sh")
	if res.code != 0 {
		t.Fatalf("dev-rebuild.sh exit %d:\n%s", res.code, res.both())
	}
	pw, _, _, _, _ := f.snapshot()
	if strings.Contains(res.both(), pw) || strings.Contains(res.both(), firstPW+"\n") {
		t.Errorf("dev-rebuild printed an admin password:\n%s", res.both())
	}
	got := evalExports(t, s, res.stdout)
	if got["ADMIN_PW"] != pw {
		t.Errorf("pasting the printed line gives ADMIN_PW=%q, want the new password %q:\n%s", got["ADMIN_PW"], pw, res.stdout)
	}

	// When the cache file cannot be written, there is no line for the
	// password, and the script says why.
	s2 := newSandbox(t)
	withKindStub(t, s2)
	_, srv2 := newFakeSharko(t, firstPW, false)
	env = append(s2.env("SHARKO_LOCAL_PORT="+port(t, srv2), "STUB_SECRET_PW="+firstPW),
		"SHARKO_DEV_PW_CACHE="+filepath.Join(s2.dir, "no-such-dir", "pw"))
	res = runBash(t, env, "scripts/dev-rebuild.sh")
	if res.code != 0 {
		t.Fatalf("dev-rebuild.sh exit %d:\n%s", res.code, res.both())
	}
	if strings.Contains(res.stdout, "export ADMIN_PW") || strings.Contains(res.both(), firstPW) {
		t.Errorf("with no cache file the password was printed:\n%s", res.stdout)
	}
	for _, want := range []string{
		"  The admin password could not be saved in " + filepath.Join(s2.dir, "no-such-dir", "pw") + ", so there is no line for it.\n",
		"  Run 'source scripts/dev-rebuild.sh' to get $ADMIN_PW in your shell.\n",
	} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("dev-rebuild did not say %q:\n%s", want, res.stdout)
		}
	}
}

// TestDevRebuildWorksWhenSourced sources the script from bash and from zsh,
// from a folder that is not the repo, the way a user runs it. zsh gives a
// sourced file's path in $0 only while FUNCTION_ARGZERO is on (the
// default); the third case turns it off, as `emulate sh` does.
func TestDevRebuildWorksWhenSourced(t *testing.T) {
	const run = `source "$SCRIPT"; rc=$?; printf 'rc=%s\nADMIN_PW=%s\nTOKEN=%s\n' "$rc" "$ADMIN_PW" "$TOKEN"`
	type tc struct {
		shell string
		args  []string
	}
	cases := map[string]tc{"bash": {"/bin/bash", []string{"-c", run}}}
	if zsh, err := exec.LookPath("zsh"); err == nil {
		cases["zsh"] = tc{zsh, []string{"-f", "-c", run}}
		cases["zsh-no-function-argzero"] = tc{zsh, []string{"-f", "-c", "setopt no_function_argzero; " + run}}
	} else {
		t.Logf("zsh is not installed; only the bash case runs")
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := newSandbox(t)
			withKindStub(t, s)
			f, srv := newFakeSharko(t, firstPW, true)
			script := filepath.Join(repoRoot(t), "scripts", "dev-rebuild.sh")
			cmd := exec.Command(c.shell, c.args...)
			cmd.Env = append(s.env("SHARKO_LOCAL_PORT="+port(t, srv), "STUB_SECRET_PW="+firstPW), "SCRIPT="+script)
			cmd.Dir = s.dir
			var out, errb strings.Builder
			cmd.Stdout, cmd.Stderr, cmd.Stdin = &out, &errb, strings.NewReader("")
			_ = cmd.Run()
			both := "stdout:\n" + out.String() + "\nstderr:\n" + errb.String()
			pw, must, _, _, _ := f.snapshot()
			if must {
				t.Fatalf("sourced (%s), the script never changed the password:\n%s", name, both)
			}
			for _, want := range []string{
				"rc=0\n",
				"ADMIN_PW=" + pw + "\n",
				"TOKEN=synthetic-token-lo24\n",
				"[done] $ADMIN_PW and $TOKEN exported into your shell.\n",
			} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("sourced (%s): want %q in\n%s", name, want, both)
				}
			}
		})
	}
}

// TestRotateDoesNotPrintThePassword runs `sharko-dev.sh rotate` against the
// fake: reset-admin prints a password, the re-login is asked for a new one.
func TestRotateDoesNotPrintThePassword(t *testing.T) {
	const resetPW = "synthetic-reset-pw-0002"
	s := newSandbox(t)
	withKindStub(t, s)
	f, srv := newFakeSharko(t, resetPW, true)
	env := s.env("SHARKO_LOCAL_PORT="+port(t, srv), "STUB_SECRET_PW="+resetPW, "STUB_RESET_PW="+resetPW)

	res := runBash(t, env, "scripts/sharko-dev.sh", "rotate")
	if res.code != 0 {
		t.Fatalf("rotate exit %d:\n%s", res.code, res.both())
	}
	pw, must, _, _, _ := f.snapshot()
	if must || pw == resetPW {
		t.Fatalf("the re-login did not pick a new password:\n%s", res.both())
	}
	if strings.Contains(res.both(), pw) || strings.Contains(res.both(), resetPW) {
		t.Errorf("rotate printed an admin password:\n%s", res.both())
	}
	if want := "       New password saved in " + s.pwFile + " (show it: ./scripts/sharko-dev.sh creds)\n"; !strings.Contains(res.stdout, want) {
		t.Errorf("rotate did not say %q:\n%s", want, res.stdout)
	}
	if fileText(s.pwFile) != pw {
		t.Errorf("the cache file does not hold the password that works now")
	}
	for _, banned := range []string{"New password: ", "Password: "} {
		if strings.Contains(res.stdout, banned) {
			t.Errorf("rotate still prints %q:\n%s", banned, res.stdout)
		}
	}
}

// TestDevRebuildHelpShowsTheWholeHeader — the help printed lines 2 to 52,
// which stopped half way through a sentence once the header grew.
func TestDevRebuildHelpShowsTheWholeHeader(t *testing.T) {
	s := newSandbox(t)
	res := runBash(t, s.env(), "scripts/dev-rebuild.sh", "-h")
	if res.code != 0 {
		t.Fatalf("dev-rebuild.sh -h exit %d:\n%s", res.code, res.both())
	}
	src := readFile(t, filepath.Join(repoRoot(t), "scripts", "dev-rebuild.sh"))
	var header []string
	for i, l := range strings.Split(src, "\n") {
		if i == 0 {
			continue
		}
		if !strings.HasPrefix(l, "#") {
			break
		}
		l = strings.TrimPrefix(strings.TrimPrefix(l, "#"), " ")
		header = append(header, l)
	}
	if want := strings.Join(header, "\n") + "\n"; res.stdout != want {
		t.Errorf("-h does not print the whole header.\ngot:\n%s\nwant:\n%s", res.stdout, want)
	}
	if !strings.Contains(res.stdout, "never printed\n") {
		t.Errorf("-h does not show the usage lines:\n%s", res.stdout)
	}
	if strings.Contains(res.stdout, "#!/") {
		t.Errorf("-h prints the shebang line:\n%s", res.stdout)
	}
}

// TestContributorDocsSayThePasswordIsNotPrinted pins the docs lines that
// describe what dev-rebuild.sh and rotate print.
func TestContributorDocsSayThePasswordIsNotPrinted(t *testing.T) {
	doc := readFile(t, filepath.Join(repoRoot(t), "docs", "site", "developer-guide", "contributor-smoke-walk.md"))
	for _, want := range []string{
		"Sharko asks for a new password at the first login and after a rotate, so `login` picks one and saves it in the cache file. `rotate` does the same and does not print the new password; `creds` shows it.\n",
		"source scripts/dev-rebuild.sh    # exports $ADMIN_PW and $TOKEN into your shell, from bash or zsh (legacy — eval-via-pipe via sharko-dev.sh login is preferred)\n",
		"./scripts/dev-rebuild.sh         # prints the export commands instead; the ADMIN_PW line reads ~/.sharko-dev-pw, so the password is not printed\n",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("contributor-smoke-walk.md does not say %q", want)
		}
	}
	for _, banned := range []string{
		"so `login` picks one and saves it in the cache file.\n",
		"# exports $ADMIN_PW and $TOKEN into your shell (legacy",
		"./scripts/dev-rebuild.sh         # prints the export commands instead\n",
	} {
		if strings.Contains(doc, banned) {
			t.Errorf("contributor-smoke-walk.md still says %q", banned)
		}
	}
}

// TestDevRebuildRunByZshIsNotTakenAsSourced — `zsh scripts/dev-rebuild.sh`
// runs it as a program, so the exports would die with it. The old check
// (BASH_SOURCE differs from $0) said "sourced" there, because zsh has no
// BASH_SOURCE, and the script claimed it had exported into your shell.
func TestDevRebuildRunByZshIsNotTakenAsSourced(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	s := newSandbox(t)
	withKindStub(t, s)
	f, srv := newFakeSharko(t, firstPW, true)
	cmd := exec.Command(zsh, "-f", filepath.Join(repoRoot(t), "scripts", "dev-rebuild.sh"))
	cmd.Env = s.env("SHARKO_LOCAL_PORT="+port(t, srv), "STUB_SECRET_PW="+firstPW)
	cmd.Dir = s.dir
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr, cmd.Stdin = &out, &errb, strings.NewReader("")
	if err := cmd.Run(); err != nil {
		t.Fatalf("zsh dev-rebuild.sh: %v\n%s\n%s", err, out.String(), errb.String())
	}
	if strings.Contains(out.String(), "exported into your shell") {
		t.Errorf("run by zsh as a program, the script says it exported into your shell:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "[done] Run these in your shell to export the credentials:\n") {
		t.Errorf("run by zsh as a program, the script did not print the export lines:\n%s", out.String())
	}
	pw, _, _, _, _ := f.snapshot()
	if strings.Contains(out.String()+errb.String(), pw) {
		t.Errorf("the admin password was printed:\n%s", out.String())
	}
	if got := evalExports(t, s, out.String()); got["ADMIN_PW"] != pw || got["TOKEN"] != "synthetic-token-lo24" {
		t.Errorf("pasting the printed lines gives %v, want the new password and the token", got)
	}
}
