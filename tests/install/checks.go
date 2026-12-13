//go:build e2e && install

package install

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/tests/e2e/harness"
)

// ---------------------------------------------------------------------------
// ArgoCD: what a user sees in the ArgoCD page (sync and health), read from
// the Application objects with kubectl.
// ---------------------------------------------------------------------------

type argoApp struct {
	Name   string
	Sync   string
	Health string
	Msg    string
}

func (a argoApp) String() string {
	return fmt.Sprintf("%s sync=%s health=%s %s", a.Name, a.Sync, a.Health, a.Msg)
}

func (s *suite) argoApps() (map[string]argoApp, error) {
	r := s.kubectl(s.hub, "get", "applications.argoproj.io", "-n", s.argoNS, "-o", "json")
	if r.Err != nil {
		return nil, fmt.Errorf("kubectl get applications: %v %s", r.Err, tail(r.Out, 500))
	}
	var l struct {
		Items []struct {
			Metadata struct{ Name string } `json:"metadata"`
			Status   struct {
				Sync   struct{ Status string } `json:"sync"`
				Health struct {
					Status  string
					Message string
				} `json:"health"`
				Conditions []struct {
					Type, Message string
				} `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(r.Out), &l); err != nil {
		return nil, err
	}
	out := map[string]argoApp{}
	for _, it := range l.Items {
		a := argoApp{Name: it.Metadata.Name, Sync: it.Status.Sync.Status, Health: it.Status.Health.Status, Msg: it.Status.Health.Message}
		for _, c := range it.Status.Conditions {
			a.Msg += " [" + c.Type + ": " + tail(c.Message, 200) + "]"
		}
		out[a.Name] = a
	}
	return out, nil
}

func (s *suite) argoAppSets() (map[string]bool, error) {
	r := s.kubectl(s.hub, "get", "applicationsets.argoproj.io", "-n", s.argoNS, "-o", "jsonpath={range .items[*]}{.metadata.name}{\"\\n\"}{end}")
	if r.Err != nil {
		return nil, fmt.Errorf("kubectl get applicationsets: %v %s", r.Err, tail(r.Out, 500))
	}
	out := map[string]bool{}
	for _, l := range strings.Fields(r.Out) {
		out[l] = true
	}
	return out, nil
}

// waitAppsGood waits until every named ArgoCD app exists and is Synced AND
// Healthy. Synced alone is not enough: that is what break-test 5 proves.
func (s *suite) waitAppsGood(timeout time.Duration, names ...string) {
	s.t.Helper()
	timeout += s.v.GitWaitExtra // see variants.go
	s.waitFor(timeout, fmt.Sprintf("ArgoCD apps %v Synced and Healthy", names), func() string {
		apps, err := s.argoApps()
		if err != nil {
			return err.Error()
		}
		var bad []string
		for _, n := range names {
			a, ok := apps[n]
			switch {
			case !ok:
				bad = append(bad, n+" does not exist")
			case a.Sync != "Synced" || a.Health != "Healthy":
				bad = append(bad, a.String())
			}
		}
		return strings.Join(bad, "; ")
	})
}

func (s *suite) waitAppsGone(timeout time.Duration, names ...string) {
	s.t.Helper()
	timeout += s.v.GitWaitExtra
	s.waitFor(timeout, fmt.Sprintf("ArgoCD apps %v gone", names), func() string {
		apps, err := s.argoApps()
		if err != nil {
			return err.Error()
		}
		var left []string
		for _, n := range names {
			if _, ok := apps[n]; ok {
				left = append(left, n+" is still there")
			}
		}
		return strings.Join(left, "; ")
	})
}

// ---------------------------------------------------------------------------
// The spokes: are the pods really running, and is everything gone afterwards.
// ---------------------------------------------------------------------------

type podList struct {
	Items []struct {
		Metadata struct{ Name string } `json:"metadata"`
		Status   struct {
			Phase      string
			Conditions []struct{ Type, Status string }
		} `json:"status"`
	} `json:"items"`
}

// waitSpokePods waits for a Deployment on the spoke to be fully ready and for
// its pods to be Running and Ready.
func (s *suite) waitSpokePods(c harness.KindCluster, ns, addon string, timeout time.Duration) {
	s.t.Helper()
	timeout += s.v.GitWaitExtra
	sel := "app.kubernetes.io/name=" + addon
	s.waitFor(timeout, fmt.Sprintf("%s pods Running on %s", addon, c.Name), func() string {
		r := s.kubectl(c, "get", "deploy", "-n", ns, "-l", sel, "-o", "json")
		if r.Err != nil {
			return r.Err.Error() + " " + tail(r.Out, 300)
		}
		var d struct {
			Items []struct {
				Metadata struct{ Name string }       `json:"metadata"`
				Spec     struct{ Replicas int }      `json:"spec"`
				Status   struct{ ReadyReplicas int } `json:"status"`
			} `json:"items"`
		}
		if err := json.Unmarshal([]byte(r.Out), &d); err != nil {
			return err.Error()
		}
		if len(d.Items) == 0 {
			return fmt.Sprintf("no Deployment with label %s in namespace %s", sel, ns)
		}
		for _, it := range d.Items {
			if it.Spec.Replicas == 0 || it.Status.ReadyReplicas != it.Spec.Replicas {
				return fmt.Sprintf("Deployment %s has %d of %d replicas ready", it.Metadata.Name, it.Status.ReadyReplicas, it.Spec.Replicas)
			}
		}
		pr := s.kubectl(c, "get", "pods", "-n", ns, "-l", sel, "-o", "json")
		if pr.Err != nil {
			return pr.Err.Error()
		}
		var pods podList
		if err := json.Unmarshal([]byte(pr.Out), &pods); err != nil {
			return err.Error()
		}
		if len(pods.Items) == 0 {
			return "no pods"
		}
		for _, p := range pods.Items {
			ready := false
			for _, cd := range p.Status.Conditions {
				if cd.Type == "Ready" && cd.Status == "True" {
					ready = true
				}
			}
			if p.Status.Phase != "Running" || !ready {
				return fmt.Sprintf("pod %s is %s (ready=%v)", p.Metadata.Name, p.Status.Phase, ready)
			}
		}
		return ""
	})
}

// spokeLeftovers returns every object on the spoke that belongs to the add-on:
// by its label, and by its name. Namespaces are not counted (the docs say the
// namespace may stay).
func (s *suite) spokeLeftovers(c harness.KindCluster, addon string) []string {
	return leftoversFrom(func(args ...string) runResult { return s.kubectl(c, args...) }, c.Name, addon)
}

// leftoversFrom does the work of spokeLeftovers with the kubectl call passed
// in. It fails closed: if kubectl cannot answer (the spoke is down or
// unreachable), that is reported as a leftover, so "nothing left" can never be
// concluded from a cluster we could not read.
func leftoversFrom(kubectl func(args ...string) runResult, cluster, addon string) []string {
	kinds := "deployments,statefulsets,daemonsets,replicasets,pods,services,serviceaccounts,configmaps,secrets,clusterroles,clusterrolebindings,roles,rolebindings,apiservices,customresourcedefinitions,validatingwebhookconfigurations,mutatingwebhookconfigurations"
	var found []string
	byLabel := kubectl("get", kinds, "-A", "-l", "app.kubernetes.io/name="+addon, "-o", "name")
	if byLabel.Err != nil {
		return []string{fmt.Sprintf("(cannot read %s: kubectl failed: %v)", cluster, byLabel.Err)}
	}
	for _, l := range strings.Fields(byLabel.Out) {
		if strings.Contains(l, "/") {
			found = append(found, l)
		}
	}
	all := kubectl("get", kinds, "-A", "-o", "name")
	if all.Err != nil {
		return []string{fmt.Sprintf("(cannot read %s: kubectl failed: %v)", cluster, all.Err)}
	}
	for _, l := range strings.Fields(all.Out) {
		if strings.Contains(l, addon) {
			found = append(found, l)
		}
	}
	sort.Strings(found)
	// de-duplicate
	var out []string
	for i, f := range found {
		if i == 0 || f != found[i-1] {
			if keptOnPurpose(addon, f) {
				continue
			}
			out = append(out, f)
		}
	}
	return out
}

// keptOnPurpose says whether an object is one the docs tell the user stays
// behind (user-guide/addons.md, "What stays on the cluster after you switch an
// addon off"): the CRDs of a chart that installs its own, and the
// APIService entries Kubernetes itself makes for the group of each CRD. They go
// when the CRD goes. Only cert-manager is listed, because it is the only
// add-on the suite uses that installs CRDs. The Secret cert-manager makes at
// run time for its webhook's CA is not Helm's and not in the docs list; it is
// kept here too, and reported as a gap in the docs (LIVE-RUN-1.md).
func keptOnPurpose(addon, object string) bool {
	if addon != "cert-manager" {
		return false
	}
	switch {
	case strings.HasPrefix(object, "customresourcedefinition.apiextensions.k8s.io/") && strings.HasSuffix(object, "cert-manager.io"):
		return true
	case strings.HasPrefix(object, "apiservice.apiregistration.k8s.io/v1.") && strings.HasSuffix(object, "cert-manager.io"):
		return true
	case strings.HasPrefix(object, "secret/cert-manager-") && strings.HasSuffix(object, "-webhook-ca"):
		return true
	}
	return false
}

func (s *suite) waitSpokeEmpty(c harness.KindCluster, addon string, timeout time.Duration) {
	s.t.Helper()
	s.waitFor(timeout, fmt.Sprintf("nothing of %s left on %s", addon, c.Name), func() string {
		left := s.spokeLeftovers(c, addon)
		if len(left) == 0 {
			return ""
		}
		return fmt.Sprintf("%d object(s) left: %s", len(left), strings.Join(left, ", "))
	})
}

// ---------------------------------------------------------------------------
// Gitea: the files a user would see in the Git repo.
// ---------------------------------------------------------------------------

// gitFiles reads what a user would see in the Git repo. There is a Gitea side
// and a GitHub side; which one is used depends on the variant.
type gitFiles interface {
	// get reads one path from main. exists is false for a 404. For a folder, names holds the entries.
	get(path string) (exists bool, isDir bool, names []string, content string)
	// text reads one file from main.
	text(path string) string
}

func (s *suite) files() gitFiles {
	if s.v.GitHub {
		return githubFiles{s}
	}
	return giteaFiles{s}
}

// giteaGet and giteaFileText are the names the steps use. They read the repo
// of the run, Gitea or GitHub.
func (s *suite) giteaGet(path string) (exists bool, isDir bool, names []string, content string) {
	s.t.Helper()
	return s.files().get(path)
}

func (s *suite) giteaFileText(path string) string {
	s.t.Helper()
	return s.files().text(path)
}

type giteaFiles struct{ s *suite }

func (g giteaFiles) get(path string) (exists bool, isDir bool, names []string, content string) {
	s := g.s
	s.t.Helper()
	c := &apiClient{s: s, base: s.giteaPF.URL(), token: s.giteaToken, auth: "token"}
	status, b, err := c.do("GET", fmt.Sprintf("/api/v1/repos/%s/%s/contents/%s?ref=main", giteaUser, giteaRepo, (&url.URL{Path: path}).EscapedPath()), nil)
	if err != nil {
		s.t.Fatalf("Gitea is not reachable: %v", err)
	}
	if status == http.StatusNotFound {
		return false, false, nil, ""
	}
	if status != http.StatusOK {
		s.t.Fatalf("Gitea answered %d for %s: %s", status, path, tail(string(b), 400))
	}
	var list []struct{ Name, Type string }
	if json.Unmarshal(b, &list) == nil {
		for _, e := range list {
			names = append(names, e.Name)
		}
		return true, true, names, ""
	}
	var f struct{ Content string }
	_ = json.Unmarshal(b, &f)
	return true, false, nil, f.Content
}

func (g giteaFiles) text(path string) string {
	s := g.s
	s.t.Helper()
	// Use the raw endpoint, so there is no base64 to decode.
	c := &apiClient{s: s, base: s.giteaPF.URL(), token: s.giteaToken, auth: "token"}
	status, b, err := c.do("GET", fmt.Sprintf("/%s/%s/raw/branch/main/%s", giteaUser, giteaRepo, path), nil)
	if err != nil || status != http.StatusOK {
		s.t.Fatalf("could not read %s from Git (status %d, err %v)", path, status, err)
	}
	return string(b)
}

func (s *suite) requireGiteaFile(path string) {
	s.t.Helper()
	if ok, _, _, _ := s.giteaGet(path); !ok {
		s.t.Fatalf("Git repo has no %s, but the docs say it should", path)
	}
}

func (s *suite) requireNoGiteaFile(path string) {
	s.t.Helper()
	if ok, _, _, _ := s.giteaGet(path); ok {
		s.t.Fatalf("Git repo has %s, but nothing should be there", path)
	}
}

// waitGiteaFile waits for a file to appear (a merged pull request can take a moment).
func (s *suite) waitGiteaFile(timeout time.Duration, path string) {
	s.t.Helper()
	s.waitFor(timeout, "Git file "+path, func() string {
		if ok, _, _, _ := s.giteaGet(path); ok {
			return ""
		}
		return path + " is not in the repo yet"
	})
}
