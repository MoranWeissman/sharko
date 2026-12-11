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
	"regexp"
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
	s.retrySetup(2, "helm repo add argo", func() error {
		r := s.helm(s.hub, 2*time.Minute, "repo", "add", "argo", "https://argoproj.github.io/argo-helm", "--force-update")
		if r.Err != nil {
			return fmt.Errorf("%v: %s", r.Err, tail(r.Out, 500))
		}
		return nil
	})
	// The docs' test-setup install: TLS server off, plain http on port 80.
	s.retrySetup(1, "helm install argocd", func() error {
		r := s.helm(s.hub, 8*time.Minute, "install", "argocd", "argo/argo-cd",
			"--version", argoChart,
			"--namespace", argoNS, "--create-namespace",
			"--set", `configs.params.server\.insecure=true`)
		if r.Err != nil {
			_ = s.helm(s.hub, time.Minute, "uninstall", "argocd", "-n", argoNS)
			return fmt.Errorf("%v: %s", r.Err, tail(r.Out, 800))
		}
		return nil
	})
	// The docs' check, with the docs' time limit.
	s.kubectlOK(s.hub, "wait", "--for=condition=available", "--timeout=180s", "deployment/argocd-server", "-n", argoNS)
	s.waitFor(3*time.Minute, "all ArgoCD pods Running", func() string { return s.podsNotRunning(argoNS) })

	s.argoPF = s.forward(s.hub, argoNS, "svc/argocd-server", 80)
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
	if !strings.HasPrefix(v.Version, argoVersion) {
		s.t.Fatalf("ArgoCD says version %q, the docs install %s", v.Version, argoVersion)
	}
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

var yamlBlockRe = regexp.MustCompile("(?s)```yaml\n(# sharko-rbac-patch\\.yaml\n.*?)```")

// smallestPolicyPatch reads the patch file out of operator/security.md, so
// the suite uses exactly what the docs tell a user to apply.
func (s *suite) smallestPolicyPatch() string {
	b := readFile(s.t, filepath.Join(s.root, "docs", "site", "operator", "security.md"))
	i := strings.Index(b, "### Smallest ArgoCD policy for Sharko")
	if i < 0 {
		s.t.Fatalf("docs/site/operator/security.md has no 'Smallest ArgoCD policy for Sharko' section any more")
	}
	m := yamlBlockRe.FindStringSubmatch(b[i:])
	if m == nil {
		s.t.Fatalf("the 'Smallest ArgoCD policy for Sharko' section has no sharko-rbac-patch.yaml block any more")
	}
	return m[1]
}

// makeArgoAccount does the "Make the ArgoCD token first" part of first-run.md
// with the account patch, the smallest policy, and a token from the ArgoCD
// REST API. The admin account is used only to make the token.
func (s *suite) makeArgoAccount() {
	s.t.Helper()
	accountPatch := filepath.Join(s.runDir, "sharko-account-patch.yaml")
	policyPatch := filepath.Join(s.runDir, "sharko-rbac-patch.yaml")
	must(s.t, os.WriteFile(accountPatch, []byte("data:\n  accounts.sharko: apiKey\n"), 0o600))
	must(s.t, os.WriteFile(policyPatch, []byte(s.smallestPolicyPatch()), 0o600))
	s.kubectlOK(s.hub, "patch", "configmap", "argocd-cm", "-n", argoNS, "--type", "merge", "--patch-file", accountPatch)
	s.kubectlOK(s.hub, "patch", "configmap", "argocd-rbac-cm", "-n", argoNS, "--type", "merge", "--patch-file", policyPatch)

	pw := s.kubectlOK(s.hub, "get", "secret", "argocd-initial-admin-secret", "-n", argoNS, "-o", "jsonpath={.data.password}")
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
		body, _ := json.Marshal(map[string]any{"name": giteaRepo, "private": false, "auto_init": true, "default_branch": "main"})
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
