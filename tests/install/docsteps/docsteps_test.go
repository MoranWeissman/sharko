package docsteps

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// repoDocs finds docs/site from this package folder.
func repoDocs(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "..", "..", "docs", "site"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("docs/site not found at %s: %v", p, err)
	}
	return p
}

// TestDocsBlocksReady is the fast guard. It reads the real docs/site, finds
// every marker, and checks each block against the suite's list: the marker is
// there, nothing is unknown, the shell is plain, the example values are all
// bound, no command aims at another cluster, and the pairs that must match do.
// It runs in the normal Go job on every pull request, kind or no kind.
func TestDocsBlocksReady(t *testing.T) {
	start := time.Now()
	_, probs := Load(repoDocs(t), Manifest)
	for _, p := range probs {
		t.Error(p.Error())
	}
	if len(probs) > 0 {
		t.Fatalf("%d problem(s) with the marked blocks in docs/site. The install suite runs these blocks, so a broken block breaks the user's path.", len(probs))
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("TestDocsBlocksReady took %s; it must stay under 2s", d)
	}
}

// ---- fixtures: small pages, one failure each ----

func goodPage(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "good.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var fixtureManifest = []Entry{
	{ID: "fx-install", Page: "a.md", Use: Run, Why: "runs the install", Picks: []Pick{{
		Subs:  []Sub{{From: "oci://example.test/chart", Key: "chart"}},
		Flags: []FlagSub{{Flag: "--namespace", Key: "ns"}},
	}}},
	{ID: "fx-same", Page: "a.md", Use: Same, Why: "must equal fx-install", Picks: []Pick{{
		Subs:   []Sub{{From: "oci://example.test/chart", Key: "chart"}},
		Flags:  []FlagSub{{Flag: "--namespace", Key: "ns"}},
		SameAs: &Ref{ID: "fx-install"},
	}}},
	{ID: "fx-pipe", Page: "a.md", Use: Run, Why: "reads a password", Picks: []Pick{{}}},
	{ID: "fx-two", Page: "a.md", Use: Run, Why: "picks one of two", Picks: []Pick{{Match: []string{"--creds-source secret"}}}},
}

// check writes the page into a temp docs folder and loads it with the fixture manifest.
func check(t *testing.T, page string, m []Entry) []Problem {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	_, probs := Load(dir, m)
	return probs
}

func wantProblem(t *testing.T, probs []Problem, parts ...string) {
	t.Helper()
	for _, p := range probs {
		s := p.Error()
		ok := true
		for _, part := range parts {
			if !strings.Contains(s, part) {
				ok = false
			}
		}
		if ok {
			return
		}
	}
	var all []string
	for _, p := range probs {
		all = append(all, p.Error())
	}
	t.Fatalf("no problem with %q. problems were:\n%s", parts, strings.Join(all, "\n"))
}

func TestFixtureIsClean(t *testing.T) {
	if probs := check(t, goodPage(t), fixtureManifest); len(probs) != 0 {
		for _, p := range probs {
			t.Error(p.Error())
		}
	}
}

func TestMissingMarker(t *testing.T) {
	page := strings.Replace(goodPage(t), "<!-- verify: fx-install -->\n", "", 1)
	wantProblem(t, check(t, page, fixtureManifest), "a.md", "fx-install", "no block marked")
}

func TestUnknownMarker(t *testing.T) {
	page := goodPage(t) + "\n<!-- verify: nothing-runs-this -->\n```bash\nhelm version\n```\n"
	wantProblem(t, check(t, page, fixtureManifest), "a.md", "nothing-runs-this", "not in the suite's list")
}

func TestMarkerNotFollowedByFence(t *testing.T) {
	page := strings.Replace(goodPage(t), "<!-- verify: fx-pipe -->\n", "<!-- verify: fx-pipe -->\nsome text\n", 1)
	wantProblem(t, check(t, page, fixtureManifest), "fx-pipe", "not followed straight away by a code fence")
}

func TestDuplicateID(t *testing.T) {
	page := goodPage(t) + "\n<!-- verify: fx-pipe -->\n```bash\nkubectl get pods\n```\n"
	wantProblem(t, check(t, page, fixtureManifest), "fx-pipe", "already used")
}

func TestUnclosedFence(t *testing.T) {
	page := goodPage(t) + "\n<!-- verify: fx-last -->\n```bash\nhelm version\n"
	wantProblem(t, check(t, page, fixtureManifest), "fx-last", "never closed")
}

func TestBadMarkerShape(t *testing.T) {
	page := goodPage(t) + "\ntext <!-- verify: inline --> text\n"
	wantProblem(t, check(t, page, fixtureManifest), "looks like a verify marker")
	page = goodPage(t) + "\n<!-- verify: Bad_ID -->\n```bash\nhelm version\n```\n"
	wantProblem(t, check(t, page, fixtureManifest), "lowercase letters")
}

func TestMarkerInsideAnotherFenceIsIgnored(t *testing.T) {
	page := goodPage(t) + "\n````markdown\n<!-- verify: just-an-example -->\n```bash\nhelm version\n```\n````\n"
	if probs := check(t, page, fixtureManifest); len(probs) != 0 {
		t.Fatalf("a marker inside a documentation fence must be ignored, got %v", probs)
	}
}

func TestFenceIndentMustMatch(t *testing.T) {
	page := goodPage(t) + "\n<!-- verify: fx-ind -->\n   ```bash\n   helm version\n   ```\n"
	wantProblem(t, check(t, page, fixtureManifest), "fx-ind", "same indent")
}

func TestIndentedBlockIsRead(t *testing.T) {
	page := goodPage(t) + "\n1. Do this:\n\n    <!-- verify: fx-list -->\n    ```bash\n    helm version\n    ```\n"
	m := append(append([]Entry{}, fixtureManifest...), Entry{ID: "fx-list", Page: "a.md", Use: Run, Why: "x", Picks: []Pick{{}}})
	d, probs := Load(writeDir(t, page), m)
	if len(probs) != 0 {
		t.Fatalf("%v", probs)
	}
	b, err := d.Bind("fx-list", "", nil)
	if err != nil || b.Text() != "helm version" {
		t.Fatalf("indented block: %v %q", err, b.Text())
	}
}

func writeDir(t *testing.T, page string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRefusedShellFeatures(t *testing.T) {
	cases := map[string]string{
		"a pipe":           "kubectl get pods | tee x",
		"semicolon":        "kubectl get pods; kubectl get ns",
		"and":              "kubectl get pods && echo hi",
		"redirect":         "kubectl get pods > out.txt",
		"input redirect":   "kubectl apply -f - < file.yaml",
		"command sub":      "kubectl get pods -n $(whoami)",
		"backticks":        "kubectl get pods -n `whoami`",
		"variable":         "kubectl get pods -n $NS",
		"sub-shell":        "(umask 077; kubectl get pods)",
		"function":         "argo() {",
		"glob":             "kubectl get pods *",
		"unclosed quote":   "kubectl get pods -n 'x",
		"a different pipe": "kubectl get pods | base64 -d | cat",
		"a bad pipe tail":  "kubectl get pods | base64",
		"a program not ok": "curl -s http://example.test",
		"or":               "kubectl get a || kubectl get b",
	}
	for name, cmd := range cases {
		t.Run(name, func(t *testing.T) {
			page := strings.Replace(goodPage(t), "kubectl get secret demo -o jsonpath='{.data.password}' | base64 -d", cmd, 1)
			probs := check(t, page, fixtureManifest)
			if len(probs) == 0 {
				t.Fatalf("%q was accepted", cmd)
			}
			wantProblem(t, probs, "a.md", "fx-pipe")
		})
	}
}

func TestShellQuotingLikeSh(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{`helm install a b --set configs.params."server\.insecure"=true`, []string{"helm", "install", "a", "b", "--set", `configs.params.server\.insecure=true`}},
		{`helm install a --set serviceAccount.annotations."eks\.amazonaws\.com/role-arn"=arn:x`, []string{"helm", "install", "a", "--set", `serviceAccount.annotations.eks\.amazonaws\.com/role-arn=arn:x`}},
		{"kubectl get pods \\\n  -n sharko   # trailing comment", []string{"kubectl", "get", "pods", "-n", "sharko"}},
		{"# only a comment\nkubectl get ns", []string{"kubectl", "get", "ns"}},
		{`kubectl get secret x -o jsonpath='{.data.password}'`, []string{"kubectl", "get", "secret", "x", "-o", "jsonpath={.data.password}"}},
		{`sharko enable-addon a b --values-json '{"installCRDs": true}' -y`, []string{"sharko", "enable-addon", "a", "b", "--values-json", `{"installCRDs": true}`, "-y"}},
		{`kubectl a "x \"y\" z" 'it'\''s' b\ c ""`, []string{"kubectl", "a", `x "y" z`, `it's`, "b c", ""}},
		{`sharko user create <username>`, []string{"sharko", "user", "create", "<username>"}},
		{`kubectl a "a#b" c#d`, []string{"kubectl", "a", "a#b", "c#d"}},
	}
	for _, c := range cases {
		cmds, err := ParseShell(c.in)
		if err != nil || len(cmds) != 1 {
			t.Fatalf("%q: %v %v", c.in, cmds, err)
		}
		if strings.Join(cmds[0].Words, "\x00") != strings.Join(c.want, "\x00") {
			t.Fatalf("%q\n got  %q\n want %q", c.in, cmds[0].Words, c.want)
		}
	}
	cmds, err := ParseShell("kubectl get secret x \\\n -o jsonpath='{.data.password}' | base64 -d\n")
	if err != nil || len(cmds) != 1 || !cmds[0].PipeBase64 || len(cmds[0].Words) != 6 {
		t.Fatalf("base64 tail: %v %+v", err, cmds)
	}
}

func TestLeftoverPlaceholderAndExample(t *testing.T) {
	// the pick does not bind my-cluster, so it stays and fails
	page := strings.Replace(goodPage(t), "kubectl get secret demo", "kubectl get secret my-cluster", 1)
	wantProblem(t, check(t, page, fixtureManifest), "fx-pipe", "my-cluster")
	page = strings.Replace(goodPage(t), "kubectl get secret demo -o jsonpath='{.data.password}' | base64 -d",
		"kubectl get secret <cluster> -o jsonpath='{.data.password}' | base64 -d", 1)
	wantProblem(t, check(t, page, fixtureManifest), "fx-pipe", "<cluster>", "placeholder")
}

func TestForeignClusterFlags(t *testing.T) {
	for _, bad := range []string{"--context my-work-cluster", "--context=my-work-cluster", "--kubeconfig ~/.kube/config", "--kubeconfig=/x", "--kube-context x", "--server https://x"} {
		page := strings.Replace(goodPage(t), "kubectl get secret demo", "kubectl "+bad+" get secret demo", 1)
		probs := check(t, page, fixtureManifest)
		if len(probs) == 0 {
			t.Fatalf("%q was accepted", bad)
		}
		wantProblem(t, probs, "fx-pipe", "another cluster")
	}
	// the one known placeholder pair is dropped, not refused
	page := strings.Replace(goodPage(t), "kubectl get secret demo", "kubectl --context <argocd-context> get secret demo", 1)
	if probs := check(t, page, fixtureManifest); len(probs) != 0 {
		t.Fatalf("the known placeholder --context must pass: %v", probs)
	}
}

func TestSameAsMustMatch(t *testing.T) {
	page := strings.Replace(goodPage(t), "<!-- verify: fx-same -->\n```bash\nhelm install demo oci://example.test/chart --namespace demo",
		"<!-- verify: fx-same -->\n```bash\nhelm install demo oci://example.test/chart --set foo=bar --namespace demo", 1)
	wantProblem(t, check(t, page, fixtureManifest), "fx-same", "must be the same")
}

func TestPickNeedsExactlyOneMatch(t *testing.T) {
	set := func(match string) []Entry {
		m := append([]Entry{}, fixtureManifest...)
		for i := range m {
			if m[i].ID == "fx-two" {
				m[i].Picks = []Pick{{Match: []string{match}}}
			}
		}
		return m
	}
	wantProblem(t, check(t, goodPage(t), set("--creds-source")), "fx-two", "2 commands")
	wantProblem(t, check(t, goodPage(t), set("--no-such-flag")), "fx-two", "none of the")
}

func TestSubAndFlagMustBeInTheDocsCommand(t *testing.T) {
	m := withPipe(Pick{Subs: []Sub{{From: "not-in-docs", Key: "k"}}})
	wantProblem(t, check(t, goodPage(t), m), "fx-pipe", "no longer shows the example value")
	m = withPipe(Pick{Flags: []FlagSub{{Flag: "--not-a-flag", Key: "k"}}})
	wantProblem(t, check(t, goodPage(t), m), "fx-pipe", "no longer shows the flag")
}

func withPipe(p Pick) []Entry {
	m := append([]Entry{}, fixtureManifest...)
	for i := range m {
		if m[i].ID == "fx-pipe" {
			m[i].Picks = []Pick{p}
		}
	}
	return m
}

func TestAddsMustBeOnTheAllowList(t *testing.T) {
	m := withPipe(Pick{Adds: []Add{{Args: []string{"--sneaky", "x"}}}})
	wantProblem(t, check(t, goodPage(t), m), "fx-pipe", "allow-list")
	m = withPipe(Pick{Adds: []Add{{Args: []string{"--auto-merge"}}}})
	if probs := check(t, goodPage(t), m); len(probs) != 0 {
		t.Fatalf("an allowed add was refused: %v", probs)
	}
}

func TestRealDocsPortForwardAndBase64(t *testing.T) {
	d, probs := Load(repoDocs(t), Manifest)
	if len(probs) > 0 {
		t.Fatalf("%v", probs[0])
	}
	v := DummyValues(Manifest)
	v["port"] = "45678"
	b, err := d.Bind("sharko-port-forward", "", v)
	if err != nil {
		t.Fatal(err)
	}
	ns, target, local, remote, err := PortForward(b)
	if err != nil || ns != "sharko" || target != "svc/sharko" || local != 45678 || remote != 80 {
		t.Fatalf("port-forward: %v %s %s %d %d", err, ns, target, local, remote)
	}
	for _, bad := range []string{"8080", "13000", "18443"} {
		v["port"] = bad
		if _, err := d.Bind("sharko-port-forward", "", v); err == nil {
			t.Fatalf("local port %s must be refused", bad)
		}
	}
	pw, err := d.Bind("admin-password", "", v)
	if err != nil || !pw.PipeBase64 {
		t.Fatalf("admin-password: %v %+v", err, pw)
	}
	ver, err := d.ArgoCDVersion()
	if err != nil || !strings.HasPrefix(ver, "v3.") {
		t.Fatalf("ArgoCD version from the manifest URL: %q %v", ver, err)
	}
	if err := d.CheckTokenBlock(); err != nil {
		t.Fatal(err)
	}
	// the ArgoCD install the suite runs is the docs install plus one line
	ts, err := d.Bind("argocd-helm-test-setup", "", v)
	if err != nil || !strings.Contains(ts.Text(), `--set configs.params.server\.insecure=true`) {
		t.Fatalf("test-setup: %v %s", err, ts.Text())
	}
}
