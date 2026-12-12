//go:build e2e && install

package install

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ---------------------------------------------------------------------------
// Step 3 and 4: ArgoCD, installed the way docs/site/operator/install-argocd.md
// says, with the account and the smallest policy from first-run.md and
// security.md.
// ---------------------------------------------------------------------------

func (s *suite) installArgoCD() {
	s.t.Helper()
	// The ArgoCD version the docs install, read from the manifest URL. ArgoCD
	// must say the same version after the Helm install, so the two docs paths
	// cannot drift apart. The argocd-oldest run installs the oldest tested
	// version instead (see variants.go); that run must say so.
	s.loadDocs()
	docsVersion, err := s.docs.ArgoCDVersion()
	must(s.t, err)
	s.argoWant = docsVersion
	s.argoChartVer, err = s.docs.ArgoCDChartVersion()
	must(s.t, err)
	repoAdd := s.docCmd("argocd-helm", "repo-add")
	s.retrySetup(2, "helm repo add argo", func() error {
		r := s.docHelm(s.hub, 2*time.Minute, repoAdd)
		if r.Err != nil {
			return fmt.Errorf("%s: %v: %s", repoAdd.Source(), r.Err, tail(r.Out, 500))
		}
		return nil
	})
	if s.v.Oldest {
		s.chooseOldestArgoCD()
	}
	argoVersion := s.argoWant
	// The docs' test-setup install: TLS server off, plain http on port 80.
	install := s.docCmd("argocd-helm-test-setup", "")
	s.retrySetup(1, "helm install argocd", func() error {
		r := s.docHelm(s.hub, 8*time.Minute, install)
		if r.Err != nil {
			_ = s.helm(s.hub, time.Minute, "uninstall", argoRelease, "-n", s.argoNS)
			return fmt.Errorf("%s: %v: %s", install.Source(), r.Err, tail(r.Out, 800))
		}
		return nil
	})
	// The docs' checks, with the docs' time limit.
	s.docKubectlOK(s.hub, s.docCmd("argocd-wait", ""))
	s.docKubectlOK(s.hub, s.docCmd("argocd-pods", ""))
	s.waitFor(3*time.Minute, "all ArgoCD pods Running", func() string { return s.podsNotRunning(s.argoNS) })

	s.argoPF = s.forward(s.hub, s.argoNS, "svc/argocd-server", 80)
	ac := &apiClient{s: s, base: s.argoPF.URL()}
	var v struct{ Version string }
	s.waitFor(time.Minute, "ArgoCD answers /api/version", func() string {
		st, b, err := ac.do("GET", "/api/version", nil)
		if err != nil || st != 200 {
			return fmt.Sprintf("status %d err %v", st, err)
		}
		_ = json.Unmarshal(b, &v)
		return ""
	})
	if !strings.HasPrefix(strings.TrimPrefix(v.Version, "v"), strings.TrimPrefix(argoVersion, "v")) {
		s.t.Fatalf("ArgoCD says version %q, but docs/site/operator/install-argocd.md installs %s (the manifest URL, verify: argocd-manifest, and the chart version of verify: argocd-helm must name the same ArgoCD)", v.Version, argoVersion)
	}
	if s.v.Oldest {
		// The oldest run must really run an ArgoCD inside the tested range.
		min, max := s.testedMinMax()
		got := strings.TrimPrefix(v.Version, "v")
		if cmpMinor(got, min) < 0 || cmpMinor(got, max) > 0 {
			s.t.Fatalf("ArgoCD says version %q, which is outside the tested range %s to %s in %s", v.Version, min, max, testedRangeFile)
		}
	}
}

// helmChartRow is one row of `helm search repo -o json`.
type helmChartRow struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	AppVersion string `json:"app_version"`
}

// chooseOldestArgoCD sets the ArgoCD version and the chart version of the
// argocd-oldest run. The run does not ask for the exact first tested patch
// version (the Helm repo may have no chart for it). It asks for the oldest
// tested MINOR line, for example v3.3, and takes the newest chart whose ArgoCD
// is in that line. Whatever ArgoCD version that chart installs becomes the
// version the run expects. Both are looked up, never written here.
func (s *suite) chooseOldestArgoCD() {
	s.t.Helper()
	line, err := oldestTestedArgoCD(s.root)
	must(s.t, err)
	var chart, app string
	s.retrySetup(2, "find the argo-cd chart of the oldest tested ArgoCD minor", func() error {
		r := s.helm(s.hub, 2*time.Minute, "search", "repo", s.argoChartName(), "--versions", "-o", "json")
		if r.Err != nil {
			return fmt.Errorf("helm search repo: %v: %s", r.Err, tail(r.Out, 400))
		}
		var rows []helmChartRow
		if err := json.Unmarshal([]byte(helmJSON(r.Out)), &rows); err != nil {
			return fmt.Errorf("helm search repo did not print JSON: %v", err)
		}
		c, a, err := newestChartInMinor(rows, s.argoChartName(), line)
		chart, app = c, a
		return err
	})
	s.argoWant, s.argoChartVer = app, chart
	s.t.Logf("argocd-oldest: tested line of %s is %s; newest chart in that line is %s, ArgoCD %s", testedRangeFile, line, chart, app)
}

// newestChartInMinor picks, from the rows of `helm search repo <chart> --versions`
// (newest chart first), the newest chart whose ArgoCD app version is in the
// same major.minor line as want (v3.3.14 and v3.3.9 are both in v3.3). It
// returns the chart version and the app version of that chart.
func newestChartInMinor(rows []helmChartRow, chartName, want string) (chart, app string, err error) {
	for _, row := range rows {
		if row.Name == chartName && cmpMinor(row.AppVersion, want) == 0 {
			return row.Version, strings.TrimPrefix(row.AppVersion, "v"), nil
		}
	}
	return "", "", fmt.Errorf("no argo-cd chart installs an ArgoCD in the %s line; the tested range file and the Helm repo disagree", minorLine(want))
}

// minorLine is the major.minor of a version, with a v: "v3.3".
func minorLine(v string) string {
	m := minorOf(v)
	return fmt.Sprintf("v%d.%d", m[0], m[1])
}

// argoChartName is the chart the docs install, for example argo/argo-cd, read
// from the docs' install line.
func (s *suite) argoChartName() string {
	b := s.docCmd("argocd-helm", "install")
	for i, w := range b.Words {
		if w == "install" && i+2 < len(b.Words) {
			return b.Words[i+2]
		}
	}
	s.t.Fatalf("%s: no chart name after `helm install <release>`", b.Source())
	return ""
}

// helmJSON drops warning lines that helm prints before its JSON.
func helmJSON(out string) string {
	if i := strings.Index(out, "["); i >= 0 {
		return out[i:]
	}
	return out
}

// podsNotRunning returns what is wrong with the pods in a namespace, or "".
func (s *suite) podsNotRunning(ns string) string {
	r := s.kubectl(s.hub, "get", "pods", "-n", ns, "-o", "json")
	if r.Err != nil {
		return r.Err.Error()
	}
	var pods podList
	if err := json.Unmarshal([]byte(r.Out), &pods); err != nil {
		return err.Error()
	}
	if len(pods.Items) == 0 {
		return "no pods yet"
	}
	var bad []string
	for _, p := range pods.Items {
		ready := false
		for _, c := range p.Status.Conditions {
			if c.Type == "Ready" && c.Status == "True" {
				ready = true
			}
		}
		if p.Status.Phase != "Running" || !ready {
			bad = append(bad, fmt.Sprintf("%s is %s (ready=%v)", p.Metadata.Name, p.Status.Phase, ready))
		}
	}
	return strings.Join(bad, "; ")
}

// makeArgoAccount does the "Make the ArgoCD token first" part of first-run.md
// with the account patch, the smallest policy, and a token from the ArgoCD
// REST API. The admin account is used only to make the token.
func (s *suite) makeArgoAccount() {
	s.t.Helper()
	// The two patch files and the two commands come from the docs blocks.
	accountPatch := filepath.Join(s.runDir, "sharko-account-patch.yaml")
	policyPatch := filepath.Join(s.runDir, "sharko-rbac-patch.yaml")
	for id, file := range map[string]string{"argocd-account-patch": accountPatch, "argocd-smallest-policy": policyPatch} {
		text, err := s.docs.Text(id)
		must(s.t, err)
		must(s.t, os.WriteFile(file, []byte(text), 0o600))
	}
	s.docKubectlOK(s.hub, s.docCmd("argocd-account-apply", "", "patchfile", accountPatch))
	s.docKubectlOK(s.hub, s.docCmd("argocd-policy-apply", "", "patchfile", policyPatch))

	pw := s.kubectlOK(s.hub, "get", "secret", "argocd-initial-admin-secret", "-n", s.argoNS, "-o", "jsonpath={.data.password}")
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pw))
	must(s.t, err)
	s.argoPass = string(raw)
	s.hide(s.argoPass)

	ac := &apiClient{s: s, base: s.argoPF.URL()}
	s.retrySetup(3, "make the ArgoCD token", func() error {
		var sess struct{ Token string }
		st, b, err := ac.do("POST", "/api/v1/session", map[string]string{"username": "admin", "password": s.argoPass})
		if err != nil || st != 200 {
			return fmt.Errorf("admin session: status %d err %v %s", st, err, tail(string(b), 200))
		}
		_ = json.Unmarshal(b, &sess)
		s.hide(sess.Token)
		adm := &apiClient{s: s, base: s.argoPF.URL(), token: sess.Token, auth: "Bearer"}
		st, b, err = adm.do("POST", "/api/v1/account/sharko/token", map[string]string{})
		if err != nil || st != 200 {
			return fmt.Errorf("sharko token: status %d err %v %s", st, err, tail(s.redact(string(b)), 300))
		}
		var tk struct{ Token string }
		_ = json.Unmarshal(b, &tk)
		if tk.Token == "" {
			return fmt.Errorf("ArgoCD answered without a token")
		}
		s.argoToken = tk.Token
		s.hide(s.argoToken)
		return nil
	})
}

func must(t interface {
	Helper()
	Fatalf(string, ...any)
}, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%v", err)
	}
}

// ---------------------------------------------------------------------------
// Step 5: Gitea in the hub. Same image and bootstrap as the playground's
// deployGitea: admin user, API token, empty repo with a main branch.
// ---------------------------------------------------------------------------

const giteaManifest = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: gitea
  namespace: gitea
spec:
  replicas: 1
  selector:
    matchLabels:
      app: gitea
  template:
    metadata:
      labels:
        app: gitea
    spec:
      containers:
      - name: gitea
        image: ` + giteaImage + `
        imagePullPolicy: IfNotPresent
        env:
        - name: GITEA__security__INSTALL_LOCK
          value: "true"
        - name: GITEA__database__DB_TYPE
          value: sqlite3
        - name: GITEA__database__PATH
          value: /data/gitea.db
        - name: GITEA__server__ROOT_URL
          value: http://gitea.gitea.svc.cluster.local:3000/
        - name: GITEA__server__DISABLE_REGISTRATION
          value: "true"
        - name: GITEA__service__DISABLE_REGISTRATION
          value: "true"
        # So that the push webhook to ArgoCD (operator/gitea-provider.md) can be
        # made: Gitea refuses addresses inside the cluster unless they are
        # allowed. This is test setup and it must be set now: Gitea keeps its
        # repo in an emptyDir, so changing it later would restart Gitea and lose
        # the repo.
        - name: GITEA__webhook__ALLOWED_HOST_LIST
          value: private
        - name: USER_UID
          value: "1000"
        - name: USER_GID
          value: "1000"
        ports:
        - containerPort: 3000
        volumeMounts:
        - name: data
          mountPath: /data
      volumes:
      - name: data
        emptyDir: {}
---
apiVersion: v1
kind: Service
metadata:
  name: gitea
  namespace: gitea
spec:
  selector:
    app: gitea
  ports:
  - name: http
    port: 3000
    targetPort: 3000
`

func (s *suite) installGitea() {
	s.t.Helper()
	s.kubectlOK(s.hub, "create", "namespace", giteaNS)
	if r := s.kubectlStdin(s.hub, giteaManifest, "apply", "-f", "-"); r.Err != nil {
		s.t.Fatalf("apply Gitea: %v\n%s", r.Err, r.Out)
	}
	s.kubectlOK(s.hub, "wait", "--for=condition=available", "--timeout=180s", "deployment/gitea", "-n", giteaNS)

	s.giteaPass = randHex(12)
	s.hide(s.giteaPass)
	exec := func(cmd string) (string, error) {
		r := s.kubectl(s.hub, "-n", giteaNS, "exec", "deploy/gitea", "--", "su", "git", "-c", cmd)
		if r.Err != nil {
			return r.Out, fmt.Errorf("%v: %s", r.Err, tail(r.Out, 400))
		}
		return r.Out, nil
	}
	s.retrySetup(6, "gitea migrate", func() error { _, err := exec("gitea migrate"); return err })
	s.retrySetup(6, "gitea admin user", func() error {
		_, err := exec(fmt.Sprintf("gitea admin user create --admin --username %s --password %s --email admin@gitea.example.com --must-change-password=false", giteaUser, s.giteaPass))
		return err
	})
	s.retrySetup(3, "gitea token", func() error {
		out, err := exec(fmt.Sprintf("gitea admin user generate-access-token --username %s --token-name install-suite --scopes 'write:repository,write:user' --raw", giteaUser))
		if err != nil {
			return err
		}
		s.giteaToken = strings.TrimSpace(out)
		if s.giteaToken == "" {
			return fmt.Errorf("Gitea printed no token")
		}
		s.hide(s.giteaToken)
		return nil
	})

	s.giteaPF = s.forward(s.hub, giteaNS, "svc/gitea", 3000)
	gc := &apiClient{s: s, base: s.giteaPF.URL(), token: s.giteaToken, auth: "token"}
	s.retrySetup(3, "gitea create repo", func() error {
		body, _ := json.Marshal(map[string]any{"name": giteaRepo, "private": false, "auto_init": !s.opts.EmptyRepo, "default_branch": "main"})
		req, _ := http.NewRequest("POST", gc.base+"/api/v1/user/repos", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "token "+s.giteaToken)
		resp, err := s.httpc.Do(req)
		if err != nil {
			return err
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 201 && resp.StatusCode != 409 {
			return fmt.Errorf("status %d", resp.StatusCode)
		}
		return nil
	})
	if s.opts.EmptyRepo {
		return // a new empty repo has no commit and no branch yet
	}
	s.waitFor(30*time.Second, "the repo has a main branch", func() string {
		if ok, _, _, _ := s.giteaGet("README.md"); ok {
			return ""
		}
		return "no README.md on main yet"
	})
}

func randHex(n int) string {
	b := make([]byte, n)
	f, err := os.Open("/dev/urandom")
	if err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	defer f.Close()
	_, _ = f.Read(b)
	return fmt.Sprintf("%x", b)
}
