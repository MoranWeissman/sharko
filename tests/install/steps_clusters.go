//go:build e2e && install

package install

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/internal/argosecrets"
)

// The warning ids the adopt of a hand-made ArgoCD cluster Secret may show.
// Walk C1 saw `secret-owner` for such a Secret. An id outside this list fails
// the test: the suite never acknowledges a warning it has not been told about.
var expectedAdoptWarnings = []string{"secret-owner"}

var prNumberRe = regexp.MustCompile(`/(\d+)\s*$`)

// waitingPR finds the pull request link on the line "PR opened, waiting for
// merge: <link>" and returns the number the docs say to use with
// `sharko pr wait` (the last part of the link). It returns "" when no pull
// request is waiting.
func waitingPR(out string) string {
	for _, l := range strings.Split(out, "\n") {
		if i := strings.Index(l, "PR opened, waiting for merge:"); i >= 0 {
			if m := prNumberRe.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
				return m[1]
			}
		}
	}
	return ""
}

// openPR reads the pull request number from the line enable-addon prints when
// the pull request is left open: "  PR: <url>/pulls/6 (open — merge manually)"
// (docs/site/getting-started/three-doors.md). The cluster commands print the
// "PR opened, waiting for merge:" line instead, which waitingPR reads.
var openPRLineRe = regexp.MustCompile(`^PR:\s+\S*/(\d+)\s+\(open — merge manually\)\s*$`)

func openPR(out string) string {
	for _, l := range strings.Split(out, "\n") {
		if m := openPRLineRe.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			return m[1]
		}
	}
	return ""
}

// finishPR waits the docs way when the command left its pull request open.
func (s *suite) finishPR(out string) {
	s.t.Helper()
	if n := waitingPR(out); n != "" {
		s.sharkoAsSays(nil, "", 5*time.Minute, "", s.docCmd("cli-pr-wait", "", "pr", n))
	}
}

// argoClusterSecret reads one ArgoCD cluster Secret's labels and annotations
// and a hash of its data. The data itself is never printed or saved.
func (s *suite) argoClusterSecret(name string) (labels, ann map[string]string, dataHash string, found bool) {
	s.t.Helper()
	r := s.kubectl(s.hub, "get", "secret", name, "-n", s.argoNS, "-o", "json", "--ignore-not-found")
	if r.Err != nil {
		s.t.Fatalf("kubectl get secret %s: %v", name, r.Err)
	}
	if strings.TrimSpace(r.Out) == "" {
		return nil, nil, "", false
	}
	var sec struct {
		Metadata struct {
			Labels      map[string]string `json:"labels"`
			Annotations map[string]string `json:"annotations"`
		} `json:"metadata"`
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal([]byte(r.Out), &sec); err != nil {
		s.t.Fatalf("kubectl get secret %s: not JSON: %v", name, err)
	}
	keys := make([]string, 0, len(sec.Data))
	for k := range sec.Data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%s=%s\n", k, sec.Data[k])
	}
	return sec.Metadata.Labels, sec.Metadata.Annotations, fmt.Sprintf("%x", h.Sum(nil)), true
}

func (s *suite) argoClusterSecretNames() string {
	r := s.kubectl(s.hub, "get", "secrets", "-n", s.argoNS, "-l", "argocd.argoproj.io/secret-type=cluster",
		"-o", `jsonpath={range .items[*]}{.metadata.name}{"\n"}{end}`)
	if r.Err != nil {
		return "(kubectl failed: " + r.Err.Error() + ")"
	}
	return r.Out
}

// Step 13 of TestInstallClustersAndPeople: remove a cluster.
func (s *suite) stepRemoveCluster() {
	t := s.t
	// 1. Read first what removal does: the add-on that runs there is named.
	s.sharkoAsSays(nil, "", time.Minute, "", s.docCmd("cli-remove-cluster", "consequences", "cluster", "spoke2"),
		"Unregistering spoke2:", ksm)

	// 2. Remove it. With auto-merge on the CLI says it is removed. When it says
	//    a pull request waits, wait the docs way.
	s.snapUIDs()
	r := s.sharkoAs(nil, "", 5*time.Minute, "", s.docCmd("cli-remove-cluster", "all", "cluster", "spoke2"))
	if r.Err != nil {
		t.Fatalf("`sharko remove-cluster spoke2 -y` failed: %v\n%s", r.Err, s.redact(tail(r.Out, 2000)))
	}
	switch {
	case strings.Contains(r.Out, "Cluster spoke2 removed."):
	case waitingPR(r.Out) != "":
		s.finishPR(r.Out)
	default:
		t.Fatalf("`sharko remove-cluster spoke2 -y` said neither `Cluster spoke2 removed.` nor `PR opened, waiting for merge:`:\n%s", s.redact(tail(r.Out, 2000)))
	}

	// 3. What is gone, and what is not.
	s.waitFor(3*time.Minute, "spoke2 is gone from list-clusters", func() string {
		rows, raw := s.listClusters()
		if _, ok := rows["spoke2"]; ok {
			return "spoke2 is still listed:\n" + raw
		}
		return ""
	})
	s.waitFor(2*time.Minute, "the ArgoCD cluster Secret of spoke2 is gone", func() string {
		if names := s.argoClusterSecretNames(); strings.Contains(names, "spoke2") {
			return "cluster Secrets: " + strings.Join(strings.Fields(names), ", ")
		}
		return ""
	})
	s.waitFor(2*time.Minute, "Git has no trace of spoke2", func() string {
		var left []string
		if strings.Contains(s.giteaFileText("managed-clusters.yaml"), "spoke2") {
			left = append(left, "managed-clusters.yaml still lists spoke2")
		}
		if ok, _, _, _ := s.giteaGet("cluster-addons/spoke2.yaml"); ok {
			left = append(left, "cluster-addons/spoke2.yaml is still there")
		}
		if ok, _, _, _ := s.giteaGet("values/clusters/spoke2"); ok {
			left = append(left, "values/clusters/spoke2/ is still there")
		}
		return strings.Join(left, "; ")
	})
	s.waitAppsGone(4*time.Minute, ksm+"-spoke2", "connectivity-check-spoke2")
	s.waitAppsGood(time.Minute, ksm+"-spoke1")
	s.requireSameUIDs(s.spoke1, "removing spoke2 must not touch spoke1")

	// 4. The docs warn that removing a cluster does not uninstall the add-ons
	//    (user-guide/clusters.md). The objects keep running on spoke2.
	s.requireKsm(s.spoke2, ksmWant{Chart: ksmA, Replicas: 1}, "after the cluster left Sharko the add-on's objects must still run there")
	time.Sleep(30 * time.Second)
	s.requireKsm(s.spoke2, ksmWant{Chart: ksmA, Replicas: 1}, "after the cluster left Sharko the add-on's objects must still run there (30 s later)")
	s.requireSameUIDs(s.spoke2, "removing a cluster from Sharko must not restart what runs there")
}

// handMadeClusterSecret gives ArgoCD a cluster by hand, the way a user without
// the argocd command does: from the Secret in user-guide/clusters.md, with the
// placeholders filled in. The token is hidden.
func (s *suite) handMadeClusterSecret(name, server, token, caData string) {
	s.t.Helper()
	s.loadDocs()
	text, err := s.docs.Text("cluster-secret-by-hand")
	if err != nil {
		s.t.Fatalf("%v", err)
	}
	for _, ph := range []string{"<cluster-name>", "<api-server-address>", "<token>", "<base64-ca-certificate>"} {
		if !strings.Contains(text, ph) {
			s.t.Fatalf("%s: the docs Secret no longer has the placeholder %s, and the suite fills it in", s.docs.Source("cluster-secret-by-hand"), ph)
		}
	}
	s.hide(token)
	text = strings.NewReplacer("<cluster-name>", name, "<api-server-address>", server, "<token>", token, "<base64-ca-certificate>", caData).Replace(text)
	if r := s.kubectlStdin(s.hub, text, "apply", "-f", "-"); r.Err != nil {
		s.t.Fatalf("%s: kubectl apply of the hand-made cluster Secret %s failed: %v\n%s", s.docs.Source("cluster-secret-by-hand"), name, r.Err, s.redact(tail(r.Out, 800)))
	}
}

var (
	kcServerRe = regexp.MustCompile(`(?m)^\s*server:\s*(\S+)`)
	kcCARe     = regexp.MustCompile(`(?m)^\s*certificate-authority-data:\s*(\S+)`)
)

// argoManager makes on spoke2 what `argocd cluster add` makes: the
// ServiceAccount argocd-manager in kube-system with a cluster-admin binding
// and a long-lived token. It returns the address, the token and the CA.
func (s *suite) argoManager() (server, token, ca string) {
	s.t.Helper()
	const manifest = `apiVersion: v1
kind: ServiceAccount
metadata:
  name: argocd-manager
  namespace: kube-system
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: argocd-manager-role-binding
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: cluster-admin
subjects:
- kind: ServiceAccount
  name: argocd-manager
  namespace: kube-system
---
apiVersion: v1
kind: Secret
metadata:
  name: argocd-manager-long-lived-token
  namespace: kube-system
  annotations:
    kubernetes.io/service-account.name: argocd-manager
type: kubernetes.io/service-account-token
`
	if r := s.kubectlStdin(s.spoke2, manifest, "apply", "-f", "-"); r.Err != nil {
		s.t.Fatalf("could not make argocd-manager on spoke2: %v\n%s", r.Err, tail(r.Out, 600))
	}
	s.waitFor(time.Minute, "the argocd-manager token is filled in on spoke2", func() string {
		r := s.kubectl(s.spoke2, "get", "secret", "argocd-manager-long-lived-token", "-n", "kube-system", "-o", "jsonpath={.data.token}")
		if r.Err != nil || strings.TrimSpace(r.Out) == "" {
			return "no token yet"
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(r.Out))
		if err != nil || len(raw) == 0 {
			return "token not readable"
		}
		token = string(raw)
		return ""
	})
	s.hide(token)
	// The address that the hub can reach (the control plane's Docker address)
	// and the CA come from the same kubeconfig that registration used.
	kc := harnessKubeconfig(s)
	sm, cm := kcServerRe.FindStringSubmatch(kc), kcCARe.FindStringSubmatch(kc)
	if sm == nil || cm == nil {
		s.t.Fatalf("could not read the address and the CA of spoke2 from its kubeconfig")
	}
	return sm[1], token, cm[1]
}

// Step 14 of TestInstallClustersAndPeople: adopt a cluster that ArgoCD
// already has.
func (s *suite) stepAdopt() {
	t := s.t
	server, token, ca := s.argoManager()
	s.handMadeClusterSecret("spoke2", server, token, ca)
	_, _, hashBefore, ok := s.argoClusterSecret("spoke2")
	if !ok {
		t.Fatalf("the hand-made Secret spoke2 is not in the argocd namespace after kubectl apply")
	}

	// Before adopt: the API lists it, and list-clusters says it is not managed yet.
	s.waitFor(2*time.Minute, "GET /api/v1/clusters/available lists spoke2", func() string {
		var doc any
		code, b, err := s.api.do("GET", "/api/v1/clusters/available", nil)
		if err != nil || code != 200 {
			return fmt.Sprintf("status %d err %v", code, err)
		}
		if jsonInto(b, &doc) != nil || findObject(doc, "name", "spoke2") == nil {
			return "spoke2 is not in the list: " + tail(string(b), 300)
		}
		return ""
	})
	s.waitFor(2*time.Minute, "list-clusters shows spoke2 as not managed yet", func() string {
		rows, raw := s.listClusters()
		if rows["spoke2"].Status != "not managed yet" {
			return fmt.Sprintf("spoke2 says %q:\n%s", rows["spoke2"].Status, raw)
		}
		return ""
	})

	// A blocked one: a Secret that Helm owns. Sharko says it would not adopt it,
	// and refuses the real adopt for the same reason. Git does not change.
	head := s.giteaHead()
	prs := len(s.giteaPRs())
	s.handMadeClusterSecret("owned-by-helm", "https://10.255.255.1", "not-a-real-token", ca)
	s.kubectlOK(s.hub, "label", "secret", "owned-by-helm", "-n", s.argoNS, "app.kubernetes.io/managed-by=Helm")
	s.sharkoAsSays(nil, "", 3*time.Minute, "", s.docCmd("cli-adopt", "dry-run", "cluster", "owned-by-helm"),
		"owned-by-helm: would NOT adopt", "Helm")
	r := s.sharkoAs(nil, "", 3*time.Minute, "", s.docCmd("cli-adopt", "yes", "cluster", "owned-by-helm"))
	if r.Err == nil || !strings.Contains(r.Out, "owned-by-helm: FAILED") || !strings.Contains(r.Out, "Helm") {
		t.Fatalf("the real adopt of a Secret that Helm owns should fail with the same reason (FAILED, Helm). err=%v\n%s", r.Err, s.redact(tail(r.Out, 1500)))
	}
	s.requireHeadUnchanged(head, "a blocked adopt must change nothing in Git")
	s.requirePRCount(prs, "a blocked adopt must open no pull request")
	s.kubectlOK(s.hub, "delete", "secret", "owned-by-helm", "-n", s.argoNS)

	// The real one. First look: `would adopt`, or warnings with ids.
	dry := s.sharkoAsSays(nil, "", 3*time.Minute, "", s.docCmd("cli-adopt", "dry-run", "cluster", "spoke2"))
	ids := adoptWarningIDs(dry)
	var out string
	switch {
	case len(ids) == 0:
		if !strings.Contains(dry, "spoke2: would adopt") {
			t.Fatalf("`sharko adopt spoke2 --dry-run` should say `would adopt` (or list warnings), but it said:\n%s", s.redact(tail(dry, 1500)))
		}
		out = s.sharkoAsSays(nil, "", 5*time.Minute, "", s.docCmd("cli-adopt", "yes", "cluster", "spoke2"))
	default:
		for _, id := range ids {
			if !contains(expectedAdoptWarnings, id) {
				t.Fatalf("the adopt of spoke2 shows a warning with the id %q, which this suite was not told to expect (%v). Read it, then decide; the suite never acknowledges a warning blindly.\n%s", id, expectedAdoptWarnings, s.redact(tail(dry, 1500)))
			}
		}
		// --yes does not skip warnings: the CLI stops, and nothing changes.
		stopped := s.sharkoAs(nil, "", 3*time.Minute, "", s.docCmd("cli-adopt", "yes", "cluster", "spoke2"))
		if stopped.Err == nil || !strings.Contains(stopped.Out, "Sharko did not adopt anything. There are warnings to read first.") {
			t.Fatalf("`--yes` must not skip warnings. The adopt should have stopped with `Sharko did not adopt anything. There are warnings to read first.`, err=%v\n%s", stopped.Err, s.redact(tail(stopped.Out, 1500)))
		}
		s.requireHeadUnchanged(head, "an adopt that stopped at its warnings must change nothing in Git")
		s.requirePRCount(prs, "an adopt that stopped at its warnings must open no pull request")
		out = s.sharkoAsSays(nil, "", 5*time.Minute, "", s.docCmd("cli-adopt", "ack", "cluster", "spoke2", "ack", strings.Join(ids, ",")))
	}
	s.finishPR(out)

	// What is true afterwards.
	s.waitFor(3*time.Minute, "managed-clusters.yaml lists spoke2 and cluster-addons/spoke2.yaml exists", func() string {
		if !strings.Contains(s.giteaFileText("managed-clusters.yaml"), "spoke2") {
			return "managed-clusters.yaml does not list spoke2"
		}
		if ok, _, _, _ := s.giteaGet("cluster-addons/spoke2.yaml"); !ok {
			return "cluster-addons/spoke2.yaml is not in Git"
		}
		return ""
	})
	var hashAfter string
	s.waitFor(2*time.Minute, "the ArgoCD Secret carries the adopted annotation and Sharko's label", func() string {
		labels, ann, h, found := s.argoClusterSecret("spoke2")
		hashAfter = h
		switch {
		case !found:
			return "the Secret spoke2 is gone"
		case ann[argosecrets.AnnotationAdopted] == "":
			return "no annotation " + argosecrets.AnnotationAdopted
		case labels[argosecrets.LabelManagedBy] != argosecrets.ManagedByValue:
			return fmt.Sprintf("label %s is %q", argosecrets.LabelManagedBy, labels[argosecrets.LabelManagedBy])
		}
		return ""
	})
	if hashAfter != hashBefore {
		t.Fatalf("adopting changed the data of the ArgoCD Secret spoke2 (the connection the user made). It must stay byte for byte the same. (hash before %s..., after %s...)", hashBefore[:8], hashAfter[:8])
	}
	s.sharkoAsSays(nil, "", 2*time.Minute, "", s.docCmd("cli-test-cluster", "", "cluster", "spoke2"), "Reachable: yes")

	// Adopting again does nothing.
	prs = len(s.giteaPRs())
	s.sharkoAsSays(nil, "", 3*time.Minute, "", s.docCmd("cli-adopt", "yes", "cluster", "spoke2"), "spoke2: already adopted, nothing to do")
	s.requirePRCount(prs, "adopting a cluster that is already adopted must open no pull request")

	// An adopted cluster is usable. ArgoCD takes over the objects that the
	// removal left on spoke2.
	s.sharkoAsSays(nil, "", 3*time.Minute, "", s.docCmd("cli-enable-addon-plain", "", "cluster", "spoke2", "addon", ksm),
		"Enabling "+ksm+" on spoke2"+dotsDone)
	s.waitAppsGood(8*time.Minute, ksm+"-spoke2")
	s.waitSpokePods(s.spoke2, ksmNS, ksm, 3*time.Minute)
	s.waitFor(3*time.Minute, "list-clusters shows spoke2 Successful with ADDONS 1", func() string {
		rows, raw := s.listClusters()
		if rows["spoke2"].Status != "Successful" || rows["spoke2"].Addons != 1 {
			return fmt.Sprintf("spoke2: %+v (the app is Healthy; an adopted cluster that stays Unknown is a finding)\n%s", rows["spoke2"], raw)
		}
		return ""
	})
}

var adoptWarnRe = regexp.MustCompile(`(?m)^\s+- \[([a-z0-9-]+)\]`)

// adoptWarningIDs reads the ids of the warnings under "Read these first:".
func adoptWarningIDs(out string) []string {
	i := strings.Index(out, "Read these first:")
	if i < 0 {
		return nil
	}
	var ids []string
	for _, m := range adoptWarnRe.FindAllStringSubmatch(out[i:], -1) {
		if !contains(ids, m[1]) {
			ids = append(ids, m[1])
		}
	}
	return ids
}

func contains(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// Step 15 of TestInstallClustersAndPeople: turn off and remove, nothing left.
// The adopted spoke2 stays registered; the teardown deletes the clusters.
func (s *suite) stepPeopleEnd() {
	s.stepKsmOffAndGone("spoke1", "spoke2")
}
