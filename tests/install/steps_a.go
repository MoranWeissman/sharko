//go:build e2e && install

package install

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/internal/engineversion"
	"github.com/MoranWeissman/sharko/tests/e2e/harness"
	"github.com/MoranWeissman/sharko/tests/install/docsteps"
)

// Sentences the CLI prints. They are copied word for word from cmd/sharko, so
// a changed sentence fails here and someone looks at it on purpose.
const (
	loginMustChangeLine = "You must pick a new password before Sharko does anything else for you. Run: sharko user passwd"
	userPasswdDoneLine  = "Password changed. You are still logged in here. Every other place where you were logged in is logged out."
)

// ---------------------------------------------------------------------------
// Step 0: preflight.
// ---------------------------------------------------------------------------

func (s *suite) stepPreflight() {
	t := s.t
	for _, tool := range []string{"docker", "kind", "kubectl", "helm", "go", "git"} {
		if _, err := lookPath(tool); err != nil {
			t.Fatalf("%s is not installed (or not on PATH). The install suite needs docker, kind, kubectl, helm 3, go and git.", tool)
		}
	}
	// Every docs block the suite runs must be there and fit, before anything is built.
	s.loadDocs()
	hv := strings.TrimSpace(s.mustRun(30*time.Second, "helm", "version", "--template", "{{.Version}}"))
	if !strings.HasPrefix(hv, "v3.") {
		t.Fatalf("helm is %s. The docs say Helm 3.x, and so does this suite.", hv)
	}
	if r := s.run(30*time.Second, "", nil, "", "docker", "info", "--format", "{{.MemTotal}}"); r.Err != nil {
		t.Fatalf("docker is not running: %v %s", r.Err, tail(r.Out, 300))
	} else if mem := strings.TrimSpace(r.Out); mem != "" {
		var b int64
		fmt.Sscanf(mem, "%d", &b)
		if b > 0 && b < 6<<30 {
			t.Logf("WARNING: Docker has only %d MB of memory. Three kind clusters with ArgoCD need about 6 GB.", b>>20)
		}
	}
	if r := s.run(30*time.Second, "", nil, "", "kind", "get", "clusters"); r.Err == nil {
		for _, n := range strings.Fields(r.Out) {
			if strings.HasPrefix(n, ClusterPrefix) {
				t.Logf("NOTE: a cluster from an earlier run is still here: %s (make test-install-clean deletes it)", n)
			}
		}
	}

	// The engine chart this commit pins must be on ghcr.io, because Sharko's
	// chart check and ArgoCD both pull it from there. There is no setting to
	// point them elsewhere.
	v := engineversion.BundledVersion
	r := s.helm(s.hub, time.Minute, "show", "chart", engineChartRepo, "--version", v)
	if r.Err != nil {
		t.Fatalf("sharko-engine %s that this commit pins is not published on ghcr.io. A real user's setup would fail here too. Publish it with the Engine Chart Publish workflow, then run again.\n(helm said: %s)", v, tail(r.Out, 400))
	}
	// And the engine chart in this commit must be the one that was published.
	values := []string{"--set", "repo.url=http://example.invalid/x.git"}
	pub := s.run(2*time.Minute, "", nil, "", "helm", append([]string{"template", "engine", engineChartRepo, "--version", v}, values...)...)
	loc := s.run(2*time.Minute, "", nil, "", "helm", append([]string{"template", "engine", "charts/sharko-engine"}, values...)...)
	if pub.Err != nil || loc.Err != nil {
		t.Fatalf("helm template of the engine chart failed (published: %v, local: %v)", pub.Err, loc.Err)
	}
	if norm(pub.Out) != norm(loc.Out) {
		t.Fatalf("charts/sharko-engine changed but its version did not go up. The published sharko-engine %s renders differently from the one in this commit. Bump the version in charts/sharko-engine/Chart.yaml, then publish it.", v)
	}
}

// norm drops what helm prints besides the render itself (the "Pulled:" and
// "Digest:" lines of an OCI pull, warnings), so two renders can be compared.
func norm(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, "Pulled:") || strings.HasPrefix(l, "Digest:") || strings.HasPrefix(l, "WARNING:") {
			continue
		}
		out = append(out, strings.TrimRight(l, " \t\r"))
	}
	return strings.Join(out, "\n")
}

// ---------------------------------------------------------------------------
// Step 1 and 2.
// ---------------------------------------------------------------------------

func (s *suite) stepBuild() { s.buildCandidate() }

func (s *suite) stepClusters() {
	t := s.t
	cl := harness.ProvisionTopology(t, harness.ProvisionRequest{
		NumTargets:    s.opts.Spokes,
		NamePrefix:    strings.TrimSuffix(ClusterPrefix, "-") + "-" + s.opts.NameCode,
		SentinelLabel: ClusterLabel,
		KubeconfigDir: s.runDir,
	})
	s.hub = cl[0]
	if len(cl) > 1 {
		s.spoke1 = cl[1]
	}
	if len(cl) > 2 {
		s.spoke2 = cl[2]
	}
	s.runID = s.hub.RunID
	for _, c := range cl {
		harness.WaitClusterReady(t, c, 2*time.Minute)
	}
	s.kindLoad()
}

// ---------------------------------------------------------------------------
// Step 3, 4, 5.
// ---------------------------------------------------------------------------

func (s *suite) stepArgoCD()      { s.installArgoCD() }
func (s *suite) stepArgoAccount() { s.makeArgoAccount() }
func (s *suite) stepGitea()       { s.stepGit() }

// ---------------------------------------------------------------------------
// Step 6: the user path starts. No retries from here on.
// ---------------------------------------------------------------------------

func (s *suite) sharkoPods() (pods []struct {
	Name     string
	Phase    string
	Ready    bool
	Reason   string
	Restarts int
	ImageID  string
	// Terminating is true while the pod is being deleted: it still shows up
	// in the list, and may sort before the pod that replaces it.
	Terminating bool
}, err error) {
	r := s.kubectl(s.hub, "get", "pods", "-n", sharkoNS, "-o", "json")
	if r.Err != nil {
		return nil, fmt.Errorf("%v %s", r.Err, tail(r.Out, 300))
	}
	var l struct {
		Items []struct {
			Metadata struct {
				Name              string
				DeletionTimestamp string `json:"deletionTimestamp"`
			} `json:"metadata"`
			Status struct {
				Phase      string
				Conditions []struct{ Type, Status string }
				Container  []struct {
					RestartCount int    `json:"restartCount"`
					ImageID      string `json:"imageID"`
					State        struct {
						Waiting struct{ Reason, Message string } `json:"waiting"`
					} `json:"state"`
					LastState struct {
						Terminated struct{ Reason string } `json:"terminated"`
					} `json:"lastState"`
				} `json:"containerStatuses"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(r.Out), &l); err != nil {
		return nil, err
	}
	for _, it := range l.Items {
		p := struct {
			Name     string
			Phase    string
			Ready    bool
			Reason   string
			Restarts int
			ImageID  string
			// Terminating is true while the pod is being deleted.
			Terminating bool
		}{Name: it.Metadata.Name, Phase: it.Status.Phase, Terminating: it.Metadata.DeletionTimestamp != ""}
		for _, c := range it.Status.Conditions {
			if c.Type == "Ready" && c.Status == "True" {
				p.Ready = true
			}
		}
		for _, c := range it.Status.Container {
			p.Restarts += c.RestartCount
			p.ImageID = c.ImageID
			if c.State.Waiting.Reason != "" {
				p.Reason = c.State.Waiting.Reason
			}
		}
		pods = append(pods, p)
	}
	return pods, nil
}

// sharkoDidNotStart fails the test with what a user would need: which step,
// the pod phase and reason, and the last log lines.
func (s *suite) sharkoDidNotStart(why string) {
	s.t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, "Sharko did not start (step 6, install with the chart). %s\n", why)
	r := s.kubectl(s.hub, "get", "pods", "-n", sharkoNS, "-o", "wide")
	fmt.Fprintf(&b, "\nkubectl get pods -n sharko:\n%s\n", r.Out)
	d := s.kubectl(s.hub, "describe", "pods", "-n", sharkoNS)
	if i := strings.Index(d.Out, "Events:"); i >= 0 {
		fmt.Fprintf(&b, "\nEvents:\n%s\n", tail(d.Out[i:], 1500))
	}
	lg := s.kubectl(s.hub, "logs", "-n", sharkoNS, "deploy/sharko", "--tail=50")
	fmt.Fprintf(&b, "\nLast 50 log lines:\n%s\n", lg.Out)
	pl := s.kubectl(s.hub, "logs", "-n", sharkoNS, "deploy/sharko", "--tail=50", "--previous")
	if pl.Err == nil {
		fmt.Fprintf(&b, "\nLast 50 log lines of the previous run:\n%s\n", pl.Out)
	}
	s.t.Fatalf("%s", s.redact(b.String()))
}

func (s *suite) stepInstallSharko() {
	t := s.t
	// The docs' install command, with the chart from this commit and the three
	// lines that point at the image built from this commit (the published chart
	// would pull a published one). Those are the only documented differences.
	// The gitops-ns run adds the one setting the docs name for an ArgoCD that is
	// not in the namespace argocd (configuration.md, "Which namespace ArgoCD is in").
	pick := ""
	if s.v.GitopsNS {
		pick = "argocd-ns"
	}
	install := s.docCmd("install-sharko", pick)
	r := s.docHelm(s.hub, 3*time.Minute, install)
	if r.Err != nil {
		t.Fatalf("%s\nhelm install of the Sharko chart failed: %v\n%s", install.Source(), r.Err, tail(r.Out, 2000))
	}
	badWaiting := map[string]bool{"ErrImageNeverPull": true, "ImagePullBackOff": true, "ErrImagePull": true,
		"CreateContainerConfigError": true, "InvalidImageName": true, "CreateContainerError": true}
	deadline := time.Now().Add(3 * time.Minute)
	for {
		pods, err := s.sharkoPods()
		if err == nil && len(pods) > 0 {
			p := pods[0]
			if badWaiting[p.Reason] {
				s.sharkoDidNotStart(fmt.Sprintf("Pod %s is stuck: %s.", p.Name, p.Reason))
			}
			if p.Reason == "CrashLoopBackOff" && p.Restarts >= 2 {
				s.sharkoDidNotStart(fmt.Sprintf("Pod %s keeps crashing: CrashLoopBackOff after %d restarts.", p.Name, p.Restarts))
			}
			if p.Phase == "Running" && p.Ready {
				break
			}
		}
		if time.Now().After(deadline) {
			why := "No pod after 3 minutes."
			if len(pods) > 0 {
				p := pods[0]
				why = fmt.Sprintf("Pod %s is %s (ready=%v, reason=%q) after 3 minutes.", p.Name, p.Phase, p.Ready, p.Reason)
			}
			s.sharkoDidNotStart(why)
		}
		time.Sleep(3 * time.Second)
	}
	s.docKubectlOK(s.hub, s.docCmd("sharko-pods", ""))
	s.kubectlOK(s.hub, "rollout", "status", "deploy/sharko", "-n", sharkoNS, "--timeout=60s")

	// The pod must run the image built from this commit. Docker's image ID is
	// the digest of the image's config. The kind node knows the same image
	// under the same ID, and under a manifest digest, which is what the pod
	// reports. Both must match what was built.
	pods, _ := s.sharkoPods()
	ins := s.run(30*time.Second, "", nil, "", "docker", "exec", s.hub.Name+"-control-plane",
		"crictl", "inspecti", "-o", "json", "docker.io/library/"+s.imageRef)
	var node struct {
		Status struct {
			ID          string   `json:"id"`
			RepoDigests []string `json:"repoDigests"`
		} `json:"status"`
	}
	if ins.Err != nil || json.Unmarshal([]byte(ins.Out), &node) != nil {
		t.Fatalf("could not read the image from the hub node: %v\n%s", ins.Err, tail(ins.Out, 500))
	}
	// Docker's Id is the config digest on the classic image store but the
	// manifest or index digest on the containerd store (GitHub's runners), so
	// the config digest is read from the image archive too.
	cfgDigest := s.imageConfigDigest()
	if !sameImage(node.Status.ID, s.imageID, cfgDigest) {
		t.Fatalf("the image on the hub node is not the one built for this commit.\nnode image id: %s\nbuilt image id: %s\nbuilt config digest: %s", node.Status.ID, s.imageID, cfgDigest)
	}
	podImage := ""
	if len(pods) > 0 {
		podImage = pods[0].ImageID
	}
	okDigest := false
	for _, d := range node.Status.RepoDigests {
		if i := strings.Index(d, "@"); i >= 0 && strings.Contains(podImage, d[i+1:]) {
			okDigest = true
		}
	}
	if !okDigest {
		t.Fatalf("the running Sharko pod does not run the image built for this commit.\npod imageID: %s\nnode digests: %v\nbuilt image id: %s", podImage, node.Status.RepoDigests, s.imageID)
	}

	// The forward goes to the service and port the docs name, on a local port of our own.
	localPort, err := freePort()
	must(t, err)
	pfCmd := s.docCmd("sharko-port-forward", "", "port", strconv.Itoa(localPort))
	pfNS, pfTarget, _, pfRemote, err := docsteps.PortForward(pfCmd)
	must(t, err)
	s.sayDocs(pfCmd)
	s.sharkoPF = s.forwardOn(s.hub, pfNS, pfTarget, localPort, pfRemote)
	s.api = &apiClient{s: s, base: s.sharkoPF.URL(), auth: "Bearer"}
	var h struct{ Status, Version string }
	s.waitFor(time.Minute, "GET /api/v1/health says healthy", func() string {
		st, b, err := s.api.do("GET", "/api/v1/health", nil)
		if err != nil || st != 200 {
			return fmt.Sprintf("status %d err %v", st, err)
		}
		_ = json.Unmarshal(b, &h)
		if h.Status != "healthy" {
			return "status is " + h.Status
		}
		return ""
	})
	if h.Version != s.version {
		t.Fatalf("Sharko says version %q, but this commit builds %q", h.Version, s.version)
	}
}

// ---------------------------------------------------------------------------
// Step 7 and 8.
// ---------------------------------------------------------------------------

func (s *suite) stepAdminSecret() {
	// The docs command ends in `| base64 -d`; the suite does the decode.
	b := s.docCmd("admin-password", "")
	if !b.PipeBase64 {
		s.t.Fatalf("%s: the docs command no longer ends in `| base64 -d`. The suite decodes it itself, so it must be told", b.Source())
	}
	out := s.docKubectlOK(s.hub, b)
	s.hide(strings.TrimSpace(out))
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(out))
	if err != nil || len(raw) == 0 {
		s.t.Fatalf("sharko-initial-admin-secret has no password (decode error: %v)", err)
	}
	s.oldPass = string(raw)
	s.hide(s.oldPass)
}

func (s *suite) loginAPI(pass string) {
	var out struct{ Token string }
	s.api.token = ""
	s.api.call("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": pass}, &out, 200)
	s.api.token = out.Token
	s.hide(out.Token)
}

func (s *suite) stepFirstRun() {
	t := s.t
	// Login with the first password. Sharko says the user must change it.
	s.sharkoSays(time.Minute, "", s.docCmd("cli-login", "", "password", s.oldPass),
		"Logged in as admin.", loginMustChangeLine)

	// Change the password, typed on stdin like a person would.
	s.adminPass = "Fresh-" + randHex(10)
	s.hide(s.adminPass)
	s.sharkoSays(time.Minute, s.oldPass+"\n"+s.adminPass+"\n"+s.adminPass+"\n", s.docCmd("cli-user-passwd", ""), userPasswdDoneLine)

	// The first password must be dead and its Secret deleted.
	s.waitFor(time.Minute, "the initial admin Secret is deleted", func() string {
		r := s.kubectl(s.hub, "get", "secret", "sharko-initial-admin-secret", "-n", sharkoNS, "-o", "name")
		if r.Err != nil && strings.Contains(r.Out, "NotFound") {
			return ""
		}
		return "the Secret is still there: " + tail(r.Out, 100)
	})
	if st, _, err := s.api.do("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": s.oldPass}); err != nil || st != 401 {
		t.Fatalf("the first password still works (or Sharko is gone): login with it answered %d (err %v), wanted 401", st, err)
	}
	s.loginAPI(s.adminPass)

	// ArgoCD address: what Sharko suggests is what we use. A user whose ArgoCD is
	// in another namespace sets the one Sharko setting for it and asks with no
	// namespace in the call (the gitops-ns run does exactly that); a user in the
	// default namespace may name it.
	var disc struct {
		ServerURL string `json:"server_url"`
	}
	discPath := "/api/v1/connections/discover-argocd?namespace=" + s.argoNS
	if s.v.GitopsNS {
		discPath = "/api/v1/connections/discover-argocd"
	}
	s.api.call("GET", discPath, nil, &disc, 200)
	if !strings.Contains(disc.ServerURL, "argocd-server") || !strings.Contains(disc.ServerURL, s.argoNS) {
		t.Fatalf("Sharko should suggest the argocd-server service in namespace %s, but it suggests %q", s.argoNS, disc.ServerURL)
	}

	gitProvider, repoURL, gitToken := "gitea", fmt.Sprintf("http://gitea.%s.svc.cluster.local:3000/%s/%s.git", giteaNS, giteaUser, giteaRepo), s.giteaToken
	if s.v.GitHub {
		gitProvider, repoURL, gitToken = "github", s.githubRepoURL(), os.Getenv("INSTALL_GITHUB_TOKEN")
	}
	connectPick := ""
	if s.v.GitopsNS {
		connectPick = "no-ns" // the docs: leave --argocd-namespace out to use the server's setting
	}
	connectKV := []string{"conn-name", "main", "git-provider", gitProvider, "git-repo", repoURL, "git-token", gitToken,
		"argocd-url", disc.ServerURL, "argocd-token", s.argoToken, "argocd-ns", s.argoNS}
	s.sharkoSays(time.Minute, "", s.docCmd("cli-connect", connectPick, connectKV...),
		`Connection "main" created and set as active.`)
	if s.v.GitopsNS {
		s.requireConnectionNamespace("right after connect")
	}

	// The same two calls the Settings page makes: PR auto-merge on, and the
	// k8s-secrets provider that reads cluster logins from this cluster.
	s.api.call("PUT", "/api/v1/connections/main", map[string]any{
		"gitops":   map[string]any{"pr_auto_merge": true},
		"provider": map[string]any{"type": "k8s-secrets", "namespace": sharkoNS},
	}, nil, 200)

	s.sharkoSays(time.Minute, "", s.docCmd("cli-connect-test", ""), "ok")

	s.sharkoSays(4*time.Minute+s.v.GitWaitExtra, "", s.docCmd("cli-init", ""), "Done")
	if s.v.GitopsNS {
		s.requireConnectionNamespace("after init")
	}

	// What the docs promise is in Git after init, and what they say is not there is not.
	for _, f := range []string{"sharko-engine.yaml", "cluster-addons", "values"} {
		s.waitGiteaFile(time.Minute, f)
	}
	s.requireNoGiteaFile("catalog.yaml")
	s.requireNoGiteaFile("managed-clusters.yaml")
	s.waitAppsGood(5*time.Minute+s.v.GitWaitExtra, "sharko-engine")
}

func lookPath(name string) (string, error) {
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s not found", name)
}
