//go:build e2e && install

package install

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/MoranWeissman/sharko/tests/e2e/harness"
)

// Shared pieces of the two S3 tests (TestInstallChangeAddons and
// TestInstallClustersAndPeople): the candidate build that is made once per
// `go test` run, kube-state-metrics on both clusters, and the reads they
// both use.

// Three versions of kube-state-metrics. A and C run different images. Checked
// on 2026-12-12 against the prometheus-community index: 5.20.0 and 5.21.0 run
// app v2.12.0 and 5.22.0 runs v2.13.0. The suite reads each version's
// appVersion at run time (helm show chart) and fails early when A and C no
// longer differ, so it never relies on a hard-coded image tag.
const (
	ksmA         = ksmVer
	ksmB         = "5.21.0"
	ksmC         = "5.22.0"
	ksmNS        = "monitoring"
	ksmChartRepo = "https://prometheus-community.github.io/helm-charts"
)

// s3data is what the S3 steps remember between steps. It is kept beside the
// suite, not inside it, so suite.go (which another story owns) is not touched.
type s3data struct {
	appVer  map[string]string   // chart version -> appVersion
	uids    map[string][]string // cluster -> pod UIDs of kube-state-metrics, saved on purpose
	runTag  string
	users   map[string]*cliUser
	hookOK  bool
	keyVals map[string]string // API keys by name (also hidden)
}

var (
	s3mu     sync.Mutex
	s3byS    = map[*suite]*s3data{}
	s3keyRe  = regexp.MustCompile(`(?m)^\s*(?:Temp password|Token):\s+(\S+)\s*$`)
	chartVer = regexp.MustCompile(`(?m)^appVersion:\s*"?([^"\s]+)"?\s*$`)
)

func (s *suite) d() *s3data {
	s3mu.Lock()
	defer s3mu.Unlock()
	d := s3byS[s]
	if d == nil {
		d = &s3data{appVer: map[string]string{}, uids: map[string][]string{}, users: map[string]*cliUser{}}
		s3byS[s] = d
	}
	return d
}

// ---------------------------------------------------------------------------
// The candidate is built once per `go test` process. The second and third
// test of a `make test-install-all` run reuse the image, CLI and chart.
// ---------------------------------------------------------------------------

var buildCache struct {
	mu                                                 sync.Mutex
	done                                               bool
	commit, imageRef, imageID, version, cliPath, chart string
}

func (s *suite) stepBuildOnce() {
	buildCache.mu.Lock()
	defer buildCache.mu.Unlock()
	if buildCache.done {
		s.commit, s.imageID, s.version = buildCache.commit, buildCache.imageID, buildCache.version
		s.cliPath, s.chartTgz = buildCache.cliPath, buildCache.chart
		s.setImage(buildCache.imageRef)
		s.t.Logf("using the candidate built earlier in this go test run (image %s)", buildCache.imageRef)
		return
	}
	s.buildCandidate()
	buildCache.commit, buildCache.imageRef, buildCache.imageID = s.commit, s.imageRef, s.imageID
	buildCache.version, buildCache.cliPath, buildCache.chart = s.version, s.cliPath, s.chartTgz
	buildCache.done = true
}

// ---------------------------------------------------------------------------
// Reads of the ArgoCD application that carry the revision: a plain "Synced"
// can be an old Synced, so a Git edit is only counted when the application
// has seen THIS commit.
// ---------------------------------------------------------------------------

type appDetail struct {
	Name, Sync, Health string
	Revisions          []string // status.sync.revision and status.sync.revisions
	ChartRevision      string   // targetRevision of the chart source
	Conditions         map[string]string
}

func (a appDetail) atCommit(sha string) bool {
	for _, r := range a.Revisions {
		if r != "" && sha != "" && (r == sha || strings.HasPrefix(r, sha) || strings.HasPrefix(sha, r)) {
			return true
		}
	}
	return false
}

func (a appDetail) String() string {
	conds := make([]string, 0, len(a.Conditions))
	for k := range a.Conditions {
		conds = append(conds, k)
	}
	sort.Strings(conds)
	return fmt.Sprintf("%s sync=%s health=%s revisions=%v chart=%s conditions=%v", a.Name, a.Sync, a.Health, a.Revisions, a.ChartRevision, conds)
}

// argoAppDetail reads one application. found is false when it does not exist.
func (s *suite) argoAppDetail(name string) (a appDetail, found bool, err error) {
	r := s.kubectl(s.hub, "get", "applications.argoproj.io", name, "-n", s.argoNS, "-o", "json", "--ignore-not-found")
	if r.Err != nil {
		return a, false, fmt.Errorf("kubectl get application %s: %v %s", name, r.Err, tail(r.Out, 400))
	}
	if strings.TrimSpace(r.Out) == "" {
		return a, false, nil
	}
	var it struct {
		Spec struct {
			Sources []struct {
				Chart          string `json:"chart"`
				TargetRevision string `json:"targetRevision"`
			} `json:"sources"`
			Source struct {
				Chart          string `json:"chart"`
				TargetRevision string `json:"targetRevision"`
			} `json:"source"`
		} `json:"spec"`
		Status struct {
			Sync struct {
				Status    string   `json:"status"`
				Revision  string   `json:"revision"`
				Revisions []string `json:"revisions"`
			} `json:"sync"`
			Health struct {
				Status string `json:"status"`
			} `json:"health"`
			Conditions []struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"conditions"`
		} `json:"status"`
	}
	if err := json.Unmarshal([]byte(r.Out), &it); err != nil {
		return a, false, err
	}
	a = appDetail{Name: name, Sync: it.Status.Sync.Status, Health: it.Status.Health.Status, Conditions: map[string]string{}}
	a.Revisions = append(a.Revisions, it.Status.Sync.Revision)
	a.Revisions = append(a.Revisions, it.Status.Sync.Revisions...)
	for _, src := range it.Spec.Sources {
		if src.Chart != "" {
			a.ChartRevision = src.TargetRevision
			break
		}
	}
	if a.ChartRevision == "" {
		a.ChartRevision = it.Spec.Source.TargetRevision
	}
	for _, c := range it.Status.Conditions {
		a.Conditions[c.Type] = c.Message
	}
	return a, true, nil
}

// appProblem is what is still wrong with the application for "good at this
// commit" (and at this chart version, when chart is not empty). "" is good.
func (s *suite) appProblem(name, sha, chart string) string {
	a, found, err := s.argoAppDetail(name)
	switch {
	case err != nil:
		return err.Error()
	case !found:
		return name + " does not exist"
	case sha != "" && !a.atCommit(sha):
		return fmt.Sprintf("%s has not seen commit %s yet", a, short(sha))
	case chart != "" && a.ChartRevision != chart:
		return fmt.Sprintf("%s: the chart version is %q, wanted %q", a, a.ChartRevision, chart)
	case a.Sync != "Synced" || a.Health != "Healthy":
		return a.String()
	}
	return ""
}

func short(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

// waitAppsAtCommit waits until every named application is Synced and Healthy
// AND has seen the commit (and the chart version, when chart is not empty).
func (s *suite) waitAppsAtCommit(timeout time.Duration, sha, chart string, names ...string) {
	s.t.Helper()
	s.waitFor(timeout, fmt.Sprintf("ArgoCD apps %v Synced and Healthy at commit %s", names, short(sha)), func() string {
		var bad []string
		for _, n := range names {
			if p := s.appProblem(n, sha, chart); p != "" {
				bad = append(bad, p)
			}
		}
		return strings.Join(bad, "; ")
	})
}

// ---------------------------------------------------------------------------
// The spokes: Deployment and pod facts of kube-state-metrics.
// ---------------------------------------------------------------------------

type podInfo struct {
	Name, UID, Phase, Image string
	Ready                   bool
	Annotations             map[string]string
}

func imageTag(img string) string {
	if i := strings.LastIndex(img, ":"); i >= 0 {
		return img[i+1:]
	}
	return img
}

// ksmPods lists the kube-state-metrics pods of a spoke that are not being
// deleted.
func (s *suite) ksmPods(c harness.KindCluster) ([]podInfo, error) {
	r := s.kubectl(c, "get", "pods", "-n", ksmNS, "-l", "app.kubernetes.io/name="+ksm, "-o", "json")
	if r.Err != nil {
		return nil, fmt.Errorf("kubectl get pods on %s: %v %s", c.Name, r.Err, tail(r.Out, 300))
	}
	var l struct {
		Items []struct {
			Metadata struct {
				Name              string            `json:"name"`
				UID               string            `json:"uid"`
				DeletionTimestamp *string           `json:"deletionTimestamp"`
				Annotations       map[string]string `json:"annotations"`
			} `json:"metadata"`
			Spec struct {
				Containers []struct {
					Name  string `json:"name"`
					Image string `json:"image"`
				} `json:"containers"`
			} `json:"spec"`
			Status struct {
				Phase      string                          `json:"phase"`
				Conditions []struct{ Type, Status string } `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(r.Out), &l); err != nil {
		return nil, err
	}
	var out []podInfo
	for _, it := range l.Items {
		if it.Metadata.DeletionTimestamp != nil {
			continue
		}
		p := podInfo{Name: it.Metadata.Name, UID: it.Metadata.UID, Phase: it.Status.Phase, Annotations: it.Metadata.Annotations}
		for _, cd := range it.Status.Conditions {
			if cd.Type == "Ready" && cd.Status == "True" {
				p.Ready = true
			}
		}
		for _, ct := range it.Spec.Containers {
			if ct.Name == ksm || p.Image == "" {
				p.Image = ct.Image
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// ksmUIDs is the sorted list of pod UIDs of kube-state-metrics on a spoke.
func (s *suite) ksmUIDs(c harness.KindCluster) []string {
	s.t.Helper()
	pods, err := s.ksmPods(c)
	must(s.t, err)
	var u []string
	for _, p := range pods {
		u = append(u, p.UID)
	}
	sort.Strings(u)
	return u
}

// snapUIDs saves the pod UIDs of both spokes, to prove later that a step did
// not restart them.
func (s *suite) snapUIDs() {
	s.t.Helper()
	d := s.d()
	for _, c := range []harness.KindCluster{s.spoke1, s.spoke2} {
		d.uids[c.Name] = s.ksmUIDs(c)
	}
}

// requireSameUIDs fails when the pods of a spoke are not the ones saved.
func (s *suite) requireSameUIDs(c harness.KindCluster, why string) {
	s.t.Helper()
	want := s.d().uids[c.Name]
	got := s.ksmUIDs(c)
	if strings.Join(want, ",") != strings.Join(got, ",") {
		s.t.Fatalf("%s: the %s pods on %s were restarted, but they must not be.\npod UIDs before: %v\npod UIDs now:    %v", why, ksm, c.Name, want, got)
	}
}

type deployInfo struct {
	Name                                string
	Replicas, Ready, Updated, Available int
	Chart                               string
}

func (s *suite) ksmDeploy(c harness.KindCluster) (deployInfo, error) {
	r := s.kubectl(c, "get", "deploy", "-n", ksmNS, "-l", "app.kubernetes.io/name="+ksm, "-o", "json")
	if r.Err != nil {
		return deployInfo{}, fmt.Errorf("kubectl get deploy on %s: %v %s", c.Name, r.Err, tail(r.Out, 300))
	}
	var l struct {
		Items []struct {
			Metadata struct {
				Name   string            `json:"name"`
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
			Spec struct {
				Replicas int `json:"replicas"`
			} `json:"spec"`
			Status struct {
				Replicas        int `json:"replicas"`
				ReadyReplicas   int `json:"readyReplicas"`
				UpdatedReplicas int `json:"updatedReplicas"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(r.Out), &l); err != nil {
		return deployInfo{}, err
	}
	if len(l.Items) != 1 {
		return deployInfo{}, fmt.Errorf("%s has %d Deployments with the label app.kubernetes.io/name=%s in %s, wanted 1", c.Name, len(l.Items), ksm, ksmNS)
	}
	it := l.Items[0]
	return deployInfo{Name: it.Metadata.Name, Replicas: it.Spec.Replicas, Ready: it.Status.ReadyReplicas,
		Updated: it.Status.UpdatedReplicas, Available: it.Status.Replicas, Chart: it.Metadata.Labels["helm.sh/chart"]}, nil
}

// ksmWant is what a spoke should look like once a change has rolled out.
type ksmWant struct {
	Chart      string // chart version, "" = do not check
	Replicas   int
	Annotation string // pod annotation sharko-install-check must be this, "" = do not check
}

// ksmProblem says what is still wrong on a spoke ("" = it looks as wanted).
// ArgoCD can say Synced while a rollout is still going, so the Deployment must
// have updated == total == ready replicas, and the pods must be the new ones.
func (s *suite) ksmProblem(c harness.KindCluster, w ksmWant) string {
	dep, err := s.ksmDeploy(c)
	if err != nil {
		return err.Error()
	}
	if w.Chart != "" && dep.Chart != "kube-state-metrics-"+w.Chart {
		return fmt.Sprintf("%s: Deployment chart label is %q, wanted kube-state-metrics-%s", c.Name, dep.Chart, w.Chart)
	}
	if dep.Replicas != w.Replicas || dep.Updated != dep.Replicas || dep.Available != dep.Replicas || dep.Ready != dep.Replicas {
		return fmt.Sprintf("%s: Deployment %s has replicas=%d updated=%d total=%d ready=%d, wanted %d of each", c.Name, dep.Name, dep.Replicas, dep.Updated, dep.Available, dep.Ready, w.Replicas)
	}
	pods, err := s.ksmPods(c)
	if err != nil {
		return err.Error()
	}
	if len(pods) != w.Replicas {
		return fmt.Sprintf("%s: %d pods, wanted %d", c.Name, len(pods), w.Replicas)
	}
	for _, p := range pods {
		if p.Phase != "Running" || !p.Ready {
			return fmt.Sprintf("%s: pod %s is %s (ready=%v)", c.Name, p.Name, p.Phase, p.Ready)
		}
		if w.Annotation != "" && p.Annotations["sharko-install-check"] != w.Annotation {
			return fmt.Sprintf("%s: pod %s has no annotation sharko-install-check=%q", c.Name, p.Name, w.Annotation)
		}
		if w.Chart != "" {
			want := s.d().appVer[w.Chart]
			if want != "" && strings.TrimPrefix(imageTag(p.Image), "v") != strings.TrimPrefix(want, "v") {
				return fmt.Sprintf("%s: pod %s runs image %s, wanted the image of appVersion %s (chart %s)", c.Name, p.Name, p.Image, want, w.Chart)
			}
		}
	}
	return ""
}

func (s *suite) waitKsm(timeout time.Duration, c harness.KindCluster, w ksmWant) {
	s.t.Helper()
	s.waitFor(timeout, fmt.Sprintf("%s on %s looks as wanted (%+v)", ksm, c.Name, w), func() string { return s.ksmProblem(c, w) })
}

// requireKsm checks once, without waiting.
func (s *suite) requireKsm(c harness.KindCluster, w ksmWant, why string) {
	s.t.Helper()
	if p := s.ksmProblem(c, w); p != "" {
		s.t.Fatalf("%s: %s", why, p)
	}
}

// chartAppVersion reads the appVersion of a chart version with `helm show
// chart`, the way a user would look at the chart.
func (s *suite) chartAppVersion(version string) string {
	s.t.Helper()
	if v := s.d().appVer[version]; v != "" {
		return v
	}
	var out string
	s.retrySetup(2, "helm show chart "+ksm+" "+version, func() error {
		r := s.run(2*time.Minute, "", nil, "", "helm", "show", "chart", ksm, "--repo", ksmChartRepo, "--version", version)
		if r.Err != nil {
			return fmt.Errorf("%v: %s", r.Err, tail(r.Out, 400))
		}
		out = r.Out
		return nil
	})
	m := chartVer.FindStringSubmatch(out)
	if m == nil {
		s.t.Fatalf("helm show chart %s %s printed no appVersion:\n%s", ksm, version, tail(out, 600))
	}
	s.d().appVer[version] = m[1]
	return m[1]
}

// ---------------------------------------------------------------------------
// Reads of the files in Git that the S3 steps check.
// ---------------------------------------------------------------------------

// catalogVersion is the version catalog.yaml says for an add-on.
func (s *suite) catalogVersion(addon string) string {
	s.t.Helper()
	var f struct {
		Addons map[string]struct {
			Version string `yaml:"version"`
		} `yaml:"addons"`
	}
	if err := yaml.Unmarshal([]byte(s.giteaFileText("catalog.yaml")), &f); err != nil {
		s.t.Fatalf("catalog.yaml in Git is not valid YAML: %v", err)
	}
	return f.Addons[addon].Version
}

// clusterPin is the version pin for an add-on in cluster-addons/<cluster>.yaml
// ("" = no pin) and whether the add-on is listed there at all.
func (s *suite) clusterPin(cluster, addon string) (pin string, listed bool) {
	s.t.Helper()
	var f struct {
		Addons map[string]struct {
			Version string `yaml:"version"`
		} `yaml:"addons"`
	}
	if err := yaml.Unmarshal([]byte(s.giteaFileText("cluster-addons/"+cluster+".yaml")), &f); err != nil {
		s.t.Fatalf("cluster-addons/%s.yaml in Git is not valid YAML: %v", cluster, err)
	}
	e, ok := f.Addons[addon]
	return e.Version, ok
}

// ---------------------------------------------------------------------------
// Step 10 of both tests: kube-state-metrics on both clusters.
// ---------------------------------------------------------------------------

func (s *suite) stepKsmBoth() {
	t := s.t
	// The three versions must really differ in image, or the upgrade checks prove nothing.
	a, c := s.chartAppVersion(ksmA), s.chartAppVersion(ksmC)
	s.chartAppVersion(ksmB)
	if a == c {
		t.Fatalf("%s %s and %s both run app version %s. Pick two versions with different images in ksmA and ksmC (tests/install/steps_c.go)", ksm, ksmA, ksmC, a)
	}
	s.d().runTag = "run-" + s.runID

	s.sharkoSays(3*time.Minute, "", s.docCmd("cli-add-to-catalog", "", "addon", ksm, "version", ksmA),
		ksm+" added to catalog.yaml.")
	for _, cl := range []string{"spoke1", "spoke2"} {
		s.sharkoSays(3*time.Minute, "", s.docCmd("cli-enable-addon-plain", "", "cluster", cl, "addon", ksm),
			"Enabling "+ksm+" on "+cl+dotsDone)
	}
	s.waitAppsGood(8*time.Minute, ksm+"-spoke1", ksm+"-spoke2")
	s.waitSpokePods(s.spoke1, ksmNS, ksm, 3*time.Minute)
	s.waitSpokePods(s.spoke2, ksmNS, ksm, 3*time.Minute)
	for _, cl := range []string{"spoke1", "spoke2"} {
		s.waitFor(2*time.Minute, "cluster-addons/"+cl+".yaml lists "+ksm, func() string {
			if ok, _, _, _ := s.giteaGet("cluster-addons/" + cl + ".yaml"); !ok {
				return "cluster-addons/" + cl + ".yaml is not in Git yet"
			}
			if !strings.Contains(s.giteaFileText("cluster-addons/"+cl+".yaml"), ksm) {
				return "cluster-addons/" + cl + ".yaml does not list " + ksm
			}
			return ""
		})
	}
	s.waitFor(2*time.Minute, "list-clusters shows ADDONS 1 for both clusters", func() string {
		rows, raw := s.listClusters()
		for _, n := range []string{"spoke1", "spoke2"} {
			if rows[n].Addons != 1 {
				return fmt.Sprintf("%s ADDONS is %d:\n%s", n, rows[n].Addons, raw)
			}
		}
		return ""
	})
	s.snapUIDs()
}

// dotsDone ends the line that enable and disable print: "...  done".
const dotsDone = "... done"

// ---------------------------------------------------------------------------
// The last step of both tests: turn it off, remove it, nothing left.
// ---------------------------------------------------------------------------

// stepKsmOffAndGone turns kube-state-metrics off on the clusters named and
// removes it from the catalog, then looks for leftovers the way step 12 of the
// core path does.
func (s *suite) stepKsmOffAndGone(clusters ...string) {
	t := s.t
	var apps []string
	for _, c := range clusters {
		s.sharkoSays(3*time.Minute, "", s.docCmd("cli-disable-addon", "", "cluster", c, "addon", ksm),
			"Disabling "+ksm+" on "+c+dotsDone)
		apps = append(apps, ksm+"-"+c)
	}
	s.waitAppsGone(5*time.Minute, apps...)
	s.sharkoSays(3*time.Minute, "", s.docCmd("cli-remove-addon", "", "addon", ksm), "Addon "+ksm+" removed from the catalog.")
	s.waitFor(4*time.Minute, "the ApplicationSet of "+ksm+" is gone", func() string {
		sets, err := s.argoAppSets()
		if err != nil {
			return err.Error()
		}
		if sets["sharko-"+ksm] {
			return "sharko-" + ksm + " is still there"
		}
		return ""
	})
	for _, cl := range []harness.KindCluster{s.spoke1, s.spoke2} {
		s.waitSpokeEmpty(cl, ksm, 3*time.Minute)
	}
	s.waitFor(2*time.Minute, "Git has no trace of "+ksm, func() string {
		var left []string
		if strings.Contains(s.giteaFileText("catalog.yaml"), ksm) {
			left = append(left, "catalog.yaml still lists "+ksm)
		}
		if ok, _, _, _ := s.giteaGet("values/global/" + ksm + ".yaml"); ok {
			left = append(left, "values/global/"+ksm+".yaml is still there")
		}
		for _, c := range []string{"spoke1", "spoke2"} {
			if ok, _, _, _ := s.giteaGet("values/clusters/" + c + "/" + ksm + ".yaml"); ok {
				left = append(left, "values/clusters/"+c+"/"+ksm+".yaml is still there")
			}
			if ok, _, _, _ := s.giteaGet("cluster-addons/" + c + ".yaml"); ok && strings.Contains(s.giteaFileText("cluster-addons/"+c+".yaml"), ksm) {
				left = append(left, "cluster-addons/"+c+".yaml still lists "+ksm)
			}
		}
		return strings.Join(left, "; ")
	})
	_ = t
}

// harnessKubeconfig is the kubeconfig text of spoke2 with the address the hub
// can reach (its control plane's Docker address) and its CA. The token in it
// is hidden. It is the same text the registration of spoke2 used.
func harnessKubeconfig(s *suite) string {
	kc := harness.BuildKubeconfig(s.t, s.spoke2, spokeSA)
	s.hide(kcToken(kc))
	return kc
}

func jsonInto(b []byte, v any) error { return json.Unmarshal(b, v) }
