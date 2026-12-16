//go:build e2e && install

package install

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/internal/engineversion"
	"github.com/MoranWeissman/sharko/tests/install/docsteps"
)

// The steps of TestUpgradeAndRollback. Where a row of the upgrade story says
// "legacy" it applies when the previous release keeps users in the chart (below
// UsersOwnedSince); "owned" when Sharko keeps them itself. Retries happen only
// in setup (P1, P2's image pull); every move, call and wait of the user path
// has a fixed limit and then fails.

// The words of the old and new engine pin, and of the pages, that the checks
// read. The sentences are quoted in failure messages so a reader sees what the
// docs promised.
const (
	pageUsersSurvive  = "Nobody has to sign up again or pick a new password."
	pageUpgradeStays  = "The UI and API stay reachable"
	pageAddonsStay    = "Your addons are not touched."
	pageOldLeftInPlce = "The old objects are left in place."
	pageNoHistory     = "A restart starts it empty."
	pageRollbackUsers = "users added later are missing, and an admin password you have since changed works again"
	pageRollbackNext  = "Change the admin password again after such a rollback."
	pageRollbackLater = "A password you picked on the old version after the rollback stops working then."
	pageBetweenNew    = "a rollback between 4.2.0 and a newer version, or an ArgoCD sync, leaves them as they are"
	pagePinStays      = "rolling back Sharko does not move it back"
)

// up is what the steps remember between each other.
type up struct {
	s *suite
	p *prevRelease

	candCLI string // the candidate's own CLI
	oldDir  string // the old CLI's config folder
	newDir  string // the candidate CLI's config folder

	p3Pass   string // the admin password picked in P3
	r6Pass   string // the admin password picked after a legacy rollback
	adminTok string // a session token from before the upgrade
	aliceTok string
	alice    *cliUser
	bob      *cliUser
	dave     *cliUser
	kOld     string // API key values
	kNew     string

	ksmPods    []string // name|uid|restarts on the spoke
	mdPR       int      // the pull request Sharko is waiting on
	upgradeAt  time.Time
	revisions  int
	probe      string
	valuesYAML string
	pinNew     string
	bobPrev    string
}

func newUp(s *suite) *up {
	u := &up{s: s, candCLI: s.cliPath}
	u.oldDir = s.cliDir
	u.newDir = filepath.Join(s.runDir, "cli-config-new")
	_ = os.MkdirAll(u.newDir, 0o700)
	u.valuesYAML = filepath.Join(s.runDir, "sharko-values.yaml")
	must(s.t, os.WriteFile(u.valuesYAML, []byte("# The values this run installs Sharko with.\n"), 0o644))
	return u
}

// useOldCLI keeps the candidate's CLI the first time it is called: the build
// is step 1, so newUp (which runs before any step) cannot know the path yet.
func (u *up) useOldCLI() {
	if u.candCLI == "" {
		u.candCLI = u.s.cliPath
	}
	u.s.cliPath, u.s.cliDir = u.p.CLIPath, u.oldDir
}
func (u *up) useNewCLI() { u.s.cliPath, u.s.cliDir = u.candCLI, u.newDir }

// ---------------------------------------------------------------------------
// Small helpers
// ---------------------------------------------------------------------------

func (u *up) health() (status, version string, code int) {
	st, b, err := u.s.api.do("GET", "/api/v1/health", nil)
	if err != nil {
		return "", "", 0
	}
	var h struct{ Status, Version string }
	_ = json.Unmarshal(b, &h)
	return h.Status, h.Version, st
}

// reforward opens a fresh port-forward to the Sharko service. A check that
// fails because the forward still points at a dead pod is a bug in the test.
func (u *up) reforward() {
	s := u.s
	s.sharkoPF.Stop()
	port, err := freePort()
	must(s.t, err)
	pf := s.docCmd("sharko-port-forward", "", "port", strconv.Itoa(port))
	ns, target, _, remote, err := docsteps.PortForward(pf)
	must(s.t, err)
	s.sayDocs(pf)
	s.sharkoPF = s.forwardOn(s.hub, ns, target, port, remote)
	s.api = &apiClient{s: s, base: s.sharkoPF.URL(), auth: "Bearer"}
}

// settle waits for the rollout, opens a fresh forward, and waits until the
// health answer says the wanted version.
func (u *up) settle(wantVersion string, limit time.Duration) {
	s := u.s
	s.kubectlOK(s.hub, "rollout", "status", "deploy/sharko", "-n", sharkoNS, fmt.Sprintf("--timeout=%ds", int(limit.Seconds())))
	u.reforward()
	u.helmRevisionValues(u.revisions)
	s.waitFor(2*time.Minute, "the health answer says version "+wantVersion, func() string {
		st, v, code := u.health()
		if code != 200 || st != "healthy" || v != wantVersion {
			return fmt.Sprintf("code %d status %q version %q", code, st, v)
		}
		return ""
	})
}

func (u *up) saveLogsBefore(step string) {
	s := u.s
	r := s.kubectl(s.hub, "logs", "-n", sharkoNS, "deploy/sharko", "--all-containers", "--tail=3000")
	_ = os.WriteFile(filepath.Join(s.runDir, "sharko-logs-before-"+step+".txt"), []byte(s.redact(r.Out)), 0o644)
}

func (u *up) helmRevisionValues(rev int) {
	s := u.s
	r := s.helm(s.hub, time.Minute, "get", "values", "sharko", "-n", sharkoNS, "--revision", strconv.Itoa(rev))
	_ = os.WriteFile(filepath.Join(s.runDir, fmt.Sprintf("helm-values-revision-%d.txt", rev)), []byte(s.redact(r.Out)), 0o644)
}

func (u *up) loginCLI(user, pass string) {
	s := u.s
	s.sharkoSays(time.Minute, "", s.docCmd("cli-login", "", "password", pass, "server", s.sharkoPF.URL()), "Logged in as "+user+".")
}

func (u *up) loginAdminAPI(pass string) { u.s.loginAPI(pass) }

func (u *up) requireLogin(user, pass string, want int, why string) {
	s := u.s
	s.t.Helper()
	st, _ := s.apiLoginAs(user, pass)
	if st != want {
		s.t.Fatalf("%s: logging in as %s answered %d, wanted %d", why, user, st, want)
	}
}

func (u *up) requireKey(token string, want int, why string) {
	s := u.s
	s.t.Helper()
	st, b, err := s.apiWith(token).do("GET", "/api/v1/clusters", nil)
	if err != nil || st != want {
		s.t.Fatalf("%s: GET /api/v1/clusters with the API key answered %d (err %v), wanted %d: %s", why, st, err, want, tail(s.redact(string(b)), 300))
	}
}

func (u *up) requireSession(token string, want int, why string) {
	s := u.s
	s.t.Helper()
	st, _, err := s.apiWith(token).do("GET", "/api/v1/clusters", nil)
	if err != nil || st != want {
		s.t.Fatalf("%s: an old session token answered %d (err %v), wanted %d", why, st, err, want)
	}
}

// ksmState is one line per kube-state-metrics pod on the spoke: name, uid,
// restart count.
func (u *up) ksmState() []string {
	s := u.s
	r := s.kubectl(s.spoke1, "get", "pods", "-n", ksmNS, "-l", "app.kubernetes.io/name="+ksm, "-o",
		`jsonpath={range .items[*]}{.metadata.name}|{.metadata.uid}|{.status.containerStatuses[0].restartCount}{"\n"}{end}`)
	if r.Err != nil {
		s.t.Fatalf("kubectl get pods on the spoke: %v %s", r.Err, tail(r.Out, 300))
	}
	var out []string
	for _, l := range strings.Fields(r.Out) {
		out = append(out, l)
	}
	return out
}

func (u *up) requireAddonsUntouched(why string) {
	s := u.s
	s.t.Helper()
	s.waitAppsGood(2*time.Minute, ksm+"-spoke1")
	now := u.ksmState()
	if strings.Join(now, ",") != strings.Join(u.ksmPods, ",") {
		s.t.Fatalf("%s. The %s pods on the spoke changed (%q).\nbefore (name|uid|restarts): %v\nnow:                        %v", why, ksm, pageAddonsStay, u.ksmPods, now)
	}
	if !strings.Contains(s.argoClusterSecretNames(), "spoke1") {
		s.t.Fatalf("%s. The ArgoCD cluster Secret for spoke1 is gone", why)
	}
}

func hasLine(out, want string) bool {
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) == want {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// The probe Pod: asks the health address once a second while a move runs.
// ---------------------------------------------------------------------------

// The only tolerance in the whole test. The page says "The UI and API stay
// reachable". Kubernetes swaps the Service endpoint in about a second and
// kube-proxy needs a moment to follow, so up to 2 failed asks in a row are not
// a promise Sharko broke. 3 in a row is.
const probeMaxFailsInARow = 2

const probeYAML = `apiVersion: v1
kind: Pod
metadata:
  name: up-probe
  namespace: sharko
spec:
  restartPolicy: Never
  containers:
  - name: probe
    image: %s
    imagePullPolicy: Never
    command: ["sh", "-c", "while true; do if wget -q -T 2 -O /dev/null http://sharko.sharko.svc/api/v1/health; then echo ok; else echo fail; fi; sleep 1; done"]
`

func (u *up) startProbe() {
	s := u.s
	if r := s.kubectlStdin(s.hub, fmt.Sprintf(probeYAML, s.imageRef), "apply", "-f", "-"); r.Err != nil {
		s.t.Fatalf("could not start the probe Pod: %v %s", r.Err, tail(r.Out, 400))
	}
	s.waitFor(time.Minute, "the probe Pod is running", func() string {
		r := s.kubectl(s.hub, "get", "pod", "up-probe", "-n", sharkoNS, "-o", "jsonpath={.status.phase}")
		if r.Out != "Running" {
			return "phase " + r.Out
		}
		return ""
	})
	time.Sleep(3 * time.Second)
}

// stopProbe stops the probe and checks it never failed more than
// probeMaxFailsInARow times in a row.
func (u *up) stopProbe(move string) {
	s := u.s
	r := s.kubectl(s.hub, "logs", "-n", sharkoNS, "up-probe")
	_ = os.WriteFile(filepath.Join(s.runDir, "probe-"+move+".txt"), []byte(r.Out), 0o644)
	s.kubectl(s.hub, "delete", "pod", "up-probe", "-n", sharkoNS, "--wait=false", "--ignore-not-found")
	run, worst, total := 0, 0, 0
	for _, l := range strings.Fields(r.Out) {
		total++
		if l == "fail" {
			run++
			if run > worst {
				worst = run
			}
		} else {
			run = 0
		}
	}
	if total < 5 {
		s.t.Fatalf("the probe Pod asked only %d times during %s, so it proved nothing", total, move)
	}
	if worst > probeMaxFailsInARow {
		s.t.Fatalf("%s: %q, but the health address failed %d times in a row (%d asks in all). More than %d in a row is a real gap.", move, pageUpgradeStays, worst, total, probeMaxFailsInARow)
	}
}

// ---------------------------------------------------------------------------
// P steps: the previous release, set up and used.
// ---------------------------------------------------------------------------

func (u *up) stepP1() {
	tag := u.s.pickPrevious()
	u.s.t.Logf("the previous release is %s", tag)
	u.p = u.s.fetchPrevious(tag)
}

func (u *up) stepP2() {
	s, t := u.s, u.s.t
	p := u.p
	// The old docs' install, with the old version pinned. Nothing else.
	r := s.helm(s.hub, 4*time.Minute, "install", "sharko", chartRefPublished, "--version", p.Version,
		"--namespace", sharkoNS, "--create-namespace")
	if r.Err != nil {
		t.Fatalf("helm install of the previous release %s failed: %v\n%s", p.Tag, r.Err, tail(s.redact(r.Out), 1500))
	}
	s.waitFor(3*time.Minute, "the previous release's pod is Running and Ready", func() string {
		pods, err := s.sharkoPods()
		if err != nil || len(pods) == 0 {
			return fmt.Sprintf("pods: %v %v", pods, err)
		}
		if pods[0].Phase != "Running" || !pods[0].Ready {
			return fmt.Sprintf("pod %s is %s (ready=%v, %s)", pods[0].Name, pods[0].Phase, pods[0].Ready, pods[0].Reason)
		}
		return ""
	})
	pods, _ := s.sharkoPods()
	if !strings.Contains(pods[0].ImageID, p.Digest) {
		// A multi-arch tag may report the digest of the one platform. The node
		// knows the tag's digests; the checked digest must be one of them.
		ins := s.run(30*time.Second, "", nil, "", "docker", "exec", s.hub.Name+"-control-plane", "crictl", "inspecti", "-o", "json", p.Image)
		if ins.Err != nil || !strings.Contains(ins.Out, strings.TrimPrefix(p.Digest, "sha256:")) {
			t.Fatalf("the running pod is not the image cosign checked.\npod imageID: %s\nchecked digest: %s\nnode says: %s", pods[0].ImageID, p.Digest, tail(ins.Out, 600))
		}
	}
	u.reforward()
	s.waitFor(time.Minute, "health says the previous version", func() string {
		_, v, code := u.health()
		if code != 200 || v != p.Version {
			return fmt.Sprintf("code %d version %q", code, v)
		}
		return ""
	})
	u.revisions = 1
	s.stepAdminSecret()
}

func (u *up) stepP3() {
	s := u.s
	u.useOldCLI()
	s.stepFirstRun() // the same first run a new user does, with the old CLI
	u.p3Pass = s.adminPass
	pin := s.giteaFileText("sharko-engine.yaml")
	if !pinNames(pin, u.p.EngineAt) {
		s.t.Fatalf("sharko-engine.yaml in Git should pin the engine %s that %s ships, but it says:\n%s", u.p.EngineAt, u.p.Tag, tail(pin, 1200))
	}
}

var pinRe = regexp.MustCompile(`(?m)targetRevision:\s*"?([0-9][^"\s]*)"?`)

// pinNames says whether the engine pin file pins this chart version.
func pinNames(pin, version string) bool {
	for _, m := range pinRe.FindAllStringSubmatch(pin, -1) {
		if m[1] == version {
			return true
		}
	}
	return false
}

func (u *up) stepP4() {
	s, t := u.s, u.s.t
	s.storeSpokeKubeconfig(s.spoke1, "spoke1")
	s.sharkoSays(3*time.Minute, "", s.docCmd("cli-add-cluster", "", "cluster", "spoke1", "secret", "spoke1"), "Registering cluster spoke1... done")
	s.waitAppsGood(5*time.Minute, "connectivity-check-spoke1")
	s.waitFor(2*time.Minute, "list-clusters says Successful for spoke1", func() string {
		rows, raw := s.listClusters()
		if rows["spoke1"].Status != "Successful" {
			return fmt.Sprintf("spoke1 STATUS is %q:\n%s", rows["spoke1"].Status, raw)
		}
		return ""
	})
	// kube-state-metrics on, merged.
	s.sharkoSays(3*time.Minute, "", s.docCmd("cli-add-to-catalog", "", "addon", ksm, "version", ksmVer), ksm+" added to catalog.yaml.")
	s.sharkoSays(3*time.Minute, "", s.docCmd("cli-enable-addon-plain", "", "cluster", "spoke1", "addon", ksm), "Enabling "+ksm+" on spoke1"+dotsDone)
	s.waitAppsGood(8*time.Minute, ksm+"-spoke1")
	s.waitSpokePods(s.spoke1, ksmNS, ksm, 3*time.Minute)
	u.ksmPods = u.ksmState()
	if len(u.ksmPods) == 0 {
		t.Fatalf("no %s pod on the spoke", ksm)
	}
	// metrics-server with the pull request left open: Sharko is waiting on it.
	s.sharkoSays(3*time.Minute, "", s.docCmd("cli-add-to-catalog", "", "addon", metricsServer, "version", metricsServerVer), metricsServer+" added to catalog.yaml.")
	before := len(s.openGiteaPRs())
	out := s.sharkoSays(3*time.Minute, "", s.docCmd("cli-enable-addon", "leave-pr-open", "cluster", "spoke1", "addon", metricsServer,
		"version", metricsServerVer, "values-json", `{"args":["--kubelet-insecure-tls"]}`))
	n := openPR(out)
	if n == "" {
		t.Fatalf("enabling %s with --auto-merge=false should leave a pull request open (\"PR: ... (open — merge manually)\"), but it printed:\n%s", metricsServer, tail(s.redact(out), 800))
	}
	u.mdPR, _ = strconv.Atoi(n)
	if now := len(s.openGiteaPRs()); now != before+1 {
		t.Fatalf("Gitea should have exactly one more open pull request (%d), it has %d", before+1, now)
	}
	if !u.listsPR(u.mdPR) {
		t.Fatalf("GET /api/v1/prs does not list the pull request #%d that Sharko is waiting on", u.mdPR)
	}
}

func (s *suite) openGiteaPRs() []giteaPR {
	var out []giteaPR
	for _, p := range s.giteaPRs() {
		if p.State == "open" {
			out = append(out, p)
		}
	}
	return out
}

func (u *up) listsPR(n int) bool {
	var l struct {
		PRs []struct {
			PRID int `json:"pr_id"`
		} `json:"prs"`
	}
	u.s.api.call("GET", "/api/v1/prs", nil, &l, 200)
	for _, p := range l.PRs {
		if p.PRID == n {
			return true
		}
	}
	return false
}

func (u *up) makePerson(name, role string) *cliUser {
	s := u.s
	p, temp := s.makeUser(name, role)
	s.firstLogin(p, temp)
	s.changePassword(p, temp)
	return p
}

func (u *up) stepP5() {
	s := u.s
	u.alice = u.makePerson("alice", "operator")
	st, a := s.apiLoginAs("alice", u.alice.pass)
	if st != 200 {
		s.t.Fatalf("alice cannot log in with the password she picked (status %d)", st)
	}
	u.aliceTok = a.Token
	_, u.kOld, _ = s.makeKey(nil, "k-old", "operator", "30")
	u.requireKey(u.kOld, 200, "the key k-old, on the previous release")
	u.adminTok = s.api.token
}

// ---------------------------------------------------------------------------
// U steps: upgrade to the candidate.
// ---------------------------------------------------------------------------

// chartVersion is the version in the candidate chart's own Chart.yaml. The
// docs line says --version 4.2.1 (an example); the run binds it to this.
func (s *suite) candidateChartVersion() string {
	if v := os.Getenv("INSTALL_CHART_VERSION"); v != "" {
		return v // the release lane packs the chart with the tag's version
	}
	m := regexp.MustCompile(`(?m)^version:\s*"?([^"\s]+)"?\s*$`).FindStringSubmatch(readFile(s.t, filepath.Join(s.root, "charts", "sharko", "Chart.yaml")))
	if m == nil {
		s.t.Fatalf("charts/sharko/Chart.yaml has no version line")
	}
	return m[1]
}

// helmUpgrade runs the docs' `helm upgrade` with the candidate chart.
func (u *up) helmUpgrade(limit time.Duration) {
	s := u.s
	b := s.docCmd("sharko-upgrade", "", "chart-version", s.candidateChartVersion(), "values", u.valuesYAML)
	r := s.docHelm(s.hub, limit, b)
	if r.Err != nil {
		s.t.Fatalf("%s\nhelm upgrade failed: %v\n%s", b.Source(), r.Err, tail(s.redact(r.Out), 2000))
	}
	u.revisions++
}

// upgradeCheck runs the docs' "check that the new version is running" block
// and requires its health answer to say the version.
func (u *up) upgradeCheck(want string) {
	s := u.s
	s.docKubectlOK(s.hub, s.docCmd("sharko-upgrade-check", "pods"))
	out := s.docKubectlOK(s.hub, s.docCmd("sharko-upgrade-check", "health"))
	var h struct{ Version string }
	if i := strings.Index(out, "{"); i < 0 || json.Unmarshal([]byte(out[i:]), &h) != nil || h.Version != want {
		s.t.Fatalf("the health answer from the docs' check should say version %q, it says:\n%s", want, tail(out, 400))
	}
}

func (u *up) stepU1() {
	s := u.s
	u.saveLogsBefore("U1")
	u.startProbe()
	u.upgradeAt = time.Now().Add(-2 * time.Second)
	u.helmUpgrade(5 * time.Minute)
	u.settle(s.version, 4*time.Minute)
	u.upgradeCheck(s.version)
	u.stopProbe("U1")
	// "everyone who was signed in has to sign in again"
	u.requireSession(u.adminTok, 401, "after the upgrade")
	u.requireSession(u.aliceTok, 401, "after the upgrade")
}

// auditAfter checks that every entry of the Activity History is newer than t.
func (u *up) auditAfter(t time.Time, why string) {
	s := u.s
	st, b, err := s.api.do("GET", "/api/v1/audit", nil)
	if err != nil || st != 200 {
		s.t.Fatalf("GET /api/v1/audit answered %d (err %v)", st, err)
	}
	var any interface{}
	_ = json.Unmarshal(b, &any)
	var walk func(v interface{})
	walk = func(v interface{}) {
		switch x := v.(type) {
		case map[string]interface{}:
			for k, val := range x {
				if k == "timestamp" || k == "time" {
					if str, ok := val.(string); ok {
						if ts, err := time.Parse(time.RFC3339Nano, str); err == nil && ts.Before(t) {
							s.t.Fatalf("%s: the Activity History holds an entry from %s, before the move at %s (%q)", why, str, t.Format(time.RFC3339), pageNoHistory)
						}
					}
				}
				walk(val)
			}
		case []interface{}:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(any)
}

func (u *up) stepU2() {
	s, t := u.s, u.s.t
	u.useNewCLI()
	// admin: the password picked in P3 works, the first one does not.
	u.requireLogin("admin", u.p3Pass, 200, "after the upgrade")
	u.requireLogin("admin", s.oldPass, 401, "after the upgrade (the first password)")
	u.loginAdminAPI(u.p3Pass)
	u.loginCLI("admin", u.p3Pass)
	rows := s.userRows()
	if !hasRow(rows, "alice operator") {
		t.Fatalf("alice should still be an operator after the upgrade (%q). users: %v", pageUsersSurvive, rows)
	}
	u.requireLogin("alice", u.alice.pass, 200, "after the upgrade")
	u.requireKey(u.kOld, 200, "after the upgrade")
	out := s.sharko(time.Minute, "", s.docCmd("cli-connect-test", "")).Out
	if !connectGitOK.MatchString(out) || !connectArgocdOK.MatchString(out) {
		t.Fatalf("`sharko connect test` should print the Git and ArgoCD ok lines after the upgrade, it printed:\n%s", tail(s.redact(out), 600))
	}
	s.waitFor(2*time.Minute, "list-clusters still shows spoke1 as Successful", func() string {
		rows, raw := s.listClusters()
		if rows["spoke1"].Status != "Successful" {
			return fmt.Sprintf("spoke1 STATUS is %q:\n%s", rows["spoke1"].Status, raw)
		}
		return ""
	})
	u.requireAddonsUntouched("after the upgrade")
	if !u.p.Owned {
		for _, o := range [][]string{{"cm", "sharko-auth-users"}, {"secret", "sharko-auth"}, {"cm", "sharko-users"}, {"secret", "sharko"}} {
			r := s.kubectl(s.hub, "get", o[0], o[1], "-n", sharkoNS, "-o", "name")
			if r.Err != nil {
				t.Fatalf("the %s %s should exist after the upgrade (the new objects are made, %q), but: %s", o[0], o[1], pageOldLeftInPlce, tail(r.Out, 200))
			}
		}
	}
	u.auditAfter(u.upgradeAt, "after the upgrade")
}

func (u *up) stepU3() {
	s, t := u.s, u.s.t
	if !u.listsPR(u.mdPR) {
		t.Fatalf("GET /api/v1/prs no longer lists the pull request #%d Sharko was waiting on (it is kept in sharko-pending-prs)", u.mdPR)
	}
	s.giteaAPI().call("POST", repoAPI(fmt.Sprintf("/pulls/%d/merge", u.mdPR)), map[string]string{"Do": "merge"}, nil, 200, 204)
	// Sharko stops tracking a pull request once it has seen it merged and run
	// its finish step (internal/prtracker, handleTerminal deletes it), so the
	// merged list never holds it. The sign that Sharko saw the merge is that
	// the pull request leaves the waiting list.
	s.waitFor(2*time.Minute, "Sharko no longer lists the pull request as waiting", func() string {
		if u.listsPR(u.mdPR) {
			return fmt.Sprintf("#%d is still in the waiting list", u.mdPR)
		}
		return ""
	})
	s.waitAppsGood(8*time.Minute, metricsServer+"-spoke1")
	s.waitSpokePods(s.spoke1, "kube-system", metricsServer, 3*time.Minute)
}

func (u *up) stepU4() {
	s, t := u.s, u.s.t
	body, err := s.docs.Text("engine-pin-calls")
	must(t, err)
	calls, err := docsteps.ReadCurlCalls(body)
	if err != nil {
		t.Fatalf("%s: %v", s.docs.Source("engine-pin-calls"), err)
	}
	if len(calls) != 3 {
		t.Fatalf("%s should hold 3 calls (check, dry run, open the pull request), it holds %d", s.docs.Source("engine-pin-calls"), len(calls))
	}
	do := func(i int) (int, []byte) {
		c := calls[i]
		var payload interface{}
		if c.Body != "" {
			payload = json.RawMessage(c.Body)
		}
		st, b, err := s.api.do(c.Method, c.Path, payload)
		if err != nil {
			t.Fatalf("%s line %d: %s %s: %v", s.docs.Source("engine-pin-calls"), c.Line, c.Method, c.Path, err)
		}
		if st == 404 || st == 405 {
			t.Fatalf("%s line %d: %s %s answered %d. Sharko has no such call; the docs are wrong or the path changed", s.docs.Source("engine-pin-calls"), c.Line, c.Method, c.Path, st)
		}
		return st, b
	}
	st, b := do(0)
	same := enginePinUnchanged(u.p.EngineAt, engineversion.BundledVersion)
	if err := checkPinAnswer(st, b, u.p.EngineAt, engineversion.BundledVersion); err != nil {
		t.Fatalf("the pin check should say the repo pins %s and this Sharko ships %s (status %d): %s", u.p.EngineAt, engineversion.BundledVersion, st, tail(string(b), 500))
	}
	if same {
		// The last release already ships the engine this Sharko ships, so there
		// is nothing to move. The honest answer was checked above; the dry run
		// and the pull request have nothing to do and must not be run.
		s.t.Logf("the engine did not change between %s and this build (both ship %s), so moving the engine pin was NOT tested", u.p.Tag, engineversion.BundledVersion)
		u.requireAddonsUntouched("after the pin check (the engine did not change)")
		return
	}
	st, b = do(1)
	if st != 200 || !strings.Contains(string(b), "targetRevision") || !strings.Contains(string(b), engineversion.BundledVersion) {
		t.Fatalf("the dry run should show a change of the targetRevision line to %s (status %d): %s", engineversion.BundledVersion, st, tail(string(b), 800))
	}
	if !pinNames(s.giteaFileText("sharko-engine.yaml"), u.p.EngineAt) {
		t.Fatalf("the dry run must not change anything, but sharko-engine.yaml no longer pins %s", u.p.EngineAt)
	}
	st, b = do(2)
	if st != 200 {
		t.Fatalf("opening the engine pin pull request answered %d: %s", st, tail(string(b), 600))
	}
	s.waitFor(3*time.Minute, "sharko-engine.yaml pins the candidate's engine", func() string {
		if !pinNames(s.giteaFileText("sharko-engine.yaml"), engineversion.BundledVersion) {
			return "the pin still says another version"
		}
		return ""
	})
	s.waitAppsGood(8*time.Minute, "sharko-engine", ksm+"-spoke1", metricsServer+"-spoke1")
	u.requireAddonsUntouched("after the engine pin moved")
}

// enginePinUnchanged says whether the previous release ships the same engine
// as this build, so there is no pin to move.
func enginePinUnchanged(prev, bundled string) bool { return prev == bundled }

// checkPinAnswer checks the answer of the engine pin check. When the two
// versions differ the answer must offer an upgrade; when they are equal it
// must say the repo is up to date.
func checkPinAnswer(status int, body []byte, prev, bundled string) error {
	var chk struct {
		V4Repo           bool   `json:"v4_repo"`
		BundledVersion   string `json:"bundled_version"`
		PinnedVersion    string `json:"pinned_version"`
		UpgradeAvailable bool   `json:"upgrade_available"`
	}
	if status != 200 || json.Unmarshal(body, &chk) != nil || !chk.V4Repo || chk.PinnedVersion != prev || chk.BundledVersion != bundled {
		return fmt.Errorf("unexpected pin check answer")
	}
	if chk.UpgradeAvailable == enginePinUnchanged(prev, bundled) {
		return fmt.Errorf("upgrade_available is %v but pinned is %q and bundled is %q", chk.UpgradeAvailable, prev, bundled)
	}
	return nil
}

func (u *up) stepU5() {
	s, t := u.s, u.s.t
	u.bob = u.makePerson("bob", "viewer")
	u.changePassword(u.alice)
	_, u.kNew, _ = s.makeKey(nil, "k-new", "operator", "30")
	u.requireKey(u.kNew, 200, "the new key")
	st, a := s.apiLoginAs("bob", u.bob.pass)
	if st != 200 {
		t.Fatalf("bob cannot log in (status %d)", st)
	}
	code, b, _ := s.apiWith(a.Token).do("POST", "/api/v1/catalog/addons", map[string]any{"addons": []map[string]any{{"name": "x", "from_marketplace": true, "version": "1.0.0"}}})
	if code != 403 {
		t.Fatalf("bob is a viewer and must be refused a change with 403, got %d: %s", code, tail(s.redact(string(b)), 300))
	}
}

// changePassword logs the person in again with the current CLI and picks a new password.
func (u *up) changePassword(p *cliUser) {
	s := u.s
	s.sharkoAsSays(p, "", time.Minute, "", s.docCmd("cli-login", "user", "username", p.name, "password", p.pass, "server", s.sharkoPF.URL()), "Logged in as "+p.name+".")
	s.changePassword(p, p.pass)
}

// ---------------------------------------------------------------------------
// R steps: roll back.
// ---------------------------------------------------------------------------

func (u *up) stepR1() {
	s := u.s
	u.saveLogsBefore("R1")
	s.docHelm(s.hub, time.Minute, s.docCmd("sharko-rollback", "history"))
	u.startProbe()
	r := s.docHelm(s.hub, 5*time.Minute, s.docCmd("sharko-rollback", "rollback"))
	if r.Err != nil {
		s.t.Fatalf("helm rollback failed: %v\n%s", r.Err, tail(s.redact(r.Out), 1500))
	}
	u.revisions++
	u.settle(u.p.Version, 4*time.Minute)
	u.stopProbe("R1")
	h := s.helm(s.hub, time.Minute, "history", "sharko", "-n", sharkoNS)
	if !strings.Contains(h.Out, "Rollback to") {
		s.t.Fatalf("helm history should show a revision \"Rollback to\" after the rollback:\n%s", tail(h.Out, 800))
	}
}

func (u *up) stepR2() {
	s := u.s
	if u.p.Owned {
		u.requireLogin("admin", u.p3Pass, 200, "after the rollback (owned)")
		u.requireLogin("admin", s.oldPass, 401, "after the rollback (owned): the first password")
		return
	}
	// Legacy: the old chart's copy of the password comes back.
	u.requireLogin("admin", s.oldPass, 200, "after the rollback ("+pageRollbackUsers+")")
	u.requireLogin("admin", u.p3Pass, 401, "after the rollback ("+pageRollbackUsers+")")
}

func (u *up) stepR6() {
	s := u.s
	if u.p.Owned {
		return // nothing to do
	}
	// The page: "Change the admin password again after such a rollback."
	u.useOldCLI()
	out := s.sharko(time.Minute, "", s.docCmd("cli-login", "", "password", s.oldPass, "server", s.sharkoPF.URL())).Out
	if !strings.Contains(out, "Logged in as admin.") {
		s.t.Fatalf("admin cannot log in with the first password after the rollback:\n%s", tail(s.redact(out), 500))
	}
	u.r6Pass = "Third-" + randHex(10)
	s.hide(u.r6Pass)
	s.sharkoAsSays(nil, "", time.Minute, s.oldPass+"\n"+u.r6Pass+"\n"+u.r6Pass+"\n", s.docCmd("cli-user-passwd", ""), userPasswdDoneLine)
	u.requireLogin("admin", u.r6Pass, 200, pageRollbackNext)
	s.adminPass = u.r6Pass
}

func (u *up) stepR3() {
	s, t := u.s, u.s.t
	u.useOldCLI()
	pass := u.p3Pass
	if !u.p.Owned {
		pass = u.r6Pass
	}
	u.loginAdminAPI(pass)
	u.loginCLI("admin", pass)
	rows := s.userRows()
	if u.p.Owned {
		if !hasRow(rows, "alice operator") || !hasRow(rows, "bob viewer") {
			t.Fatalf("after a rollback between releases that keep users themselves, alice and bob must both be there (%q). users: %v", pageBetweenNew, rows)
		}
		u.requireLogin("alice", u.alice.pass, 200, "after the rollback (owned)")
		return
	}
	if hasRow(rows, "alice ") || hasRow(rows, "bob ") {
		t.Fatalf("a rollback to a release that keeps users in the chart brings back the users it had then: %q. users now: %v", pageRollbackUsers, rows)
	}
	u.requireLogin("alice", u.alice.pass, 401, "after the rollback ("+pageRollbackUsers+")")
}

func (u *up) stepR4() {
	u.requireKey(u.kOld, 200, "after the rollback")
	u.requireKey(u.kNew, 200, "after the rollback")
}

var apiVersionRefusal = regexp.MustCompile(`unrecognized Sharko apiVersion`)

func (u *up) stepR5() {
	s, t := u.s, u.s.t
	rows, raw := s.listClusters()
	if r, ok := rows["spoke1"]; !ok || r.Status == "missing" || r.Status == "not managed yet" {
		t.Fatalf("after the rollback the old Sharko should still show spoke1 (status %q):\n%s", r.Status, raw)
	}
	logs := s.kubectl(s.hub, "logs", "-n", sharkoNS, "deploy/sharko", "--all-containers", "--tail=3000").Out
	if apiVersionRefusal.MatchString(logs) {
		t.Logf("FINDING: the old Sharko printed the apiVersion refusal after the rollback (the docs describe it under \"Unrecognized Sharko apiVersion\"). Nothing may be deleted, which the checks below prove.")
	}
	// 60 seconds, every 10: nothing is deleted and nothing breaks.
	for i := 0; i < 6; i++ {
		if !strings.Contains(s.argoClusterSecretNames(), "spoke1") {
			t.Fatalf("the ArgoCD cluster Secret for spoke1 was deleted after the rollback")
		}
		apps, err := s.argoApps()
		must(t, err)
		for _, n := range []string{ksm + "-spoke1", metricsServer + "-spoke1"} {
			if a, ok := apps[n]; !ok || a.Sync != "Synced" || a.Health != "Healthy" {
				t.Fatalf("after the rollback the app %s is not Synced and Healthy: %v", n, a)
			}
		}
		time.Sleep(10 * time.Second)
	}
	u.requireAddonsUntouched("after the rollback")
	if !pinNames(s.giteaFileText("sharko-engine.yaml"), engineversion.BundledVersion) {
		t.Fatalf("%q, but sharko-engine.yaml no longer pins %s", pagePinStays, engineversion.BundledVersion)
	}
	s.waitAppsGood(2*time.Minute, "sharko-engine")
}

// ---------------------------------------------------------------------------
// U6 and C steps: upgrade again, then roll back between two candidate revisions.
// ---------------------------------------------------------------------------

func (u *up) stepU6() {
	s, t := u.s, u.s.t
	u.saveLogsBefore("U6")
	u.helmUpgrade(5 * time.Minute)
	u.settle(s.version, 4*time.Minute)
	u.useNewCLI()
	u.requireLogin("admin", u.p3Pass, 200, "after upgrading again")
	if !u.p.Owned {
		u.requireLogin("admin", u.r6Pass, 401, pageRollbackLater)
	}
	u.loginAdminAPI(u.p3Pass)
	s.adminPass = u.p3Pass
	u.loginCLI("admin", u.p3Pass)
	rows := s.userRows()
	if !hasRow(rows, "alice operator") || !hasRow(rows, "bob viewer") {
		t.Fatalf("after upgrading again, alice and bob must be back with their roles. users: %v", rows)
	}
	u.requireLogin("alice", u.alice.pass, 200, "after upgrading again")
	u.requireKey(u.kOld, 200, "after upgrading again")
	u.requireKey(u.kNew, 200, "after upgrading again")
	u.requireAddonsUntouched("after upgrading again")
}

func (u *up) stepC1() {
	s := u.s
	u.saveLogsBefore("C1")
	must(s.t, os.WriteFile(u.valuesYAML, []byte("# The values this run installs Sharko with.\nresources:\n  requests:\n    cpu: 55m\n"), 0o644))
	oldPods := u.sharkoPodNames()
	u.helmUpgrade(5 * time.Minute)
	u.settle(s.version, 4*time.Minute)
	// The old pod can still be listed (shutting down) when the new one is
	// ready, so wait for the state we want instead of reading the list once.
	s.waitFor(3*time.Minute, "the second candidate revision replaces the pod", func() string {
		pods, err := s.sharkoPods()
		if err != nil {
			return err.Error()
		}
		views := make([]podView, 0, len(pods))
		for _, p := range pods {
			views = append(views, podView{Name: p.Name, Ready: p.Ready, Terminating: p.Terminating})
		}
		return podReplacement(oldPods, views)
	})
	u.useNewCLI()
	u.loginAdminAPI(u.p3Pass)
	u.loginCLI("admin", u.p3Pass)
	u.dave = u.makePerson("dave", "operator")
	u.bobPrev = u.bob.pass
	u.changePassword(u.bob)
}

// podView is what podReplacement needs to know about one pod.
type podView struct {
	Name               string
	Ready, Terminating bool
}

// podReplacement says "" when every pod that is not shutting down is new (its
// name is not in old) and ready, and there is at least one. Otherwise it says
// what is still wrong. A pod that is shutting down is ignored: it is the old
// one on its way out.
func podReplacement(old []string, pods []podView) string {
	was := map[string]bool{}
	for _, n := range old {
		was[n] = true
	}
	live := 0
	for _, p := range pods {
		if p.Terminating {
			continue
		}
		live++
		if was[p.Name] {
			return fmt.Sprintf("pod %s is the one from before the upgrade and is not shutting down", p.Name)
		}
		if !p.Ready {
			return fmt.Sprintf("the new pod %s is not ready yet", p.Name)
		}
	}
	if live == 0 {
		return "no pod is running"
	}
	return ""
}

func (u *up) sharkoPodNames() []string {
	pods, err := u.s.sharkoPods()
	if err != nil {
		return nil
	}
	var names []string
	for _, p := range pods {
		if !p.Terminating {
			names = append(names, p.Name)
		}
	}
	return names
}

func (u *up) stepC2() {
	s, t := u.s, u.s.t
	oldBob := u.bobPrev
	u.saveLogsBefore("C2")
	r := s.docHelm(s.hub, 5*time.Minute, s.docCmd("sharko-rollback", "rollback"))
	if r.Err != nil {
		t.Fatalf("helm rollback between two candidate revisions failed: %v\n%s", r.Err, tail(s.redact(r.Out), 1500))
	}
	u.revisions++
	u.settle(s.version, 4*time.Minute)
	u.loginAdminAPI(u.p3Pass)
	u.loginCLI("admin", u.p3Pass)
	rows := s.userRows()
	if !hasRow(rows, "dave operator") || !hasRow(rows, "bob viewer") || !hasRow(rows, "alice operator") {
		t.Fatalf("%q. After a rollback between two new versions dave, bob and alice must all be there. users: %v", pageBetweenNew, rows)
	}
	u.requireLogin("bob", u.bob.pass, 200, "after the rollback between two new versions")
	if oldBob != "" {
		u.requireLogin("bob", oldBob, 401, "after the rollback between two new versions (bob's old password)")
	}
	u.requireKey(u.kOld, 200, "after the rollback between two new versions")
	u.requireKey(u.kNew, 200, "after the rollback between two new versions")
	u.requireAddonsUntouched("after the rollback between two new versions")
}
