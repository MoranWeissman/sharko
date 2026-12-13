//go:build e2e && install

package install

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/tests/e2e/harness"
)

// The two add-ons, and the versions the docs and fixtures already use. Both
// are small, well known, and in catalog/addons.yaml.
const (
	metricsServer    = "metrics-server"
	metricsServerVer = "3.12.1"
	ksm              = "kube-state-metrics"
	ksmVer           = "5.20.0"
	// The quickstart's first add-on, run on spoke2 as an extra (the name the
	// docs example uses; the suite checks it really runs).
	quickAddon = "cert-manager"
)

type clusterRow struct {
	Name, Status string
	Addons       int
}

// listClusters runs `sharko list-clusters` and reads the table a user sees.
func (s *suite) listClusters() (map[string]clusterRow, string) {
	r := s.sharko(time.Minute, "", s.docCmd("cli-list-clusters", ""))
	out := map[string]clusterRow{}
	if r.Err != nil {
		return out, "list-clusters failed: " + r.Err.Error() + " " + tail(r.Out, 300)
	}
	lines := strings.Split(strings.TrimSpace(r.Out), "\n")
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) < 3 || f[0] == "NAME" {
			continue
		}
		// NAME  STATUS(1+ words)  REGION  ADDONS: the last field is the count,
		// the one before it is the region.
		n, err := strconv.Atoi(f[len(f)-1])
		if err != nil {
			continue
		}
		out[f[0]] = clusterRow{Name: f[0], Status: strings.Join(f[1:len(f)-2], " "), Addons: n}
	}
	return out, r.Out
}

// ---------------------------------------------------------------------------
// Step 9: register 2 clusters with a stored kubeconfig, the way the docs
// recommend. The kubeconfigs are Secrets in the sharko namespace of the hub.
// ---------------------------------------------------------------------------

func (s *suite) storeSpokeKubeconfig(c harness.KindCluster, name string) {
	s.t.Helper()
	harness.CreateServiceAccountToken(s.t, c, spokeSA)
	kc := harness.BuildKubeconfig(s.t, c, spokeSA)
	s.hide(kcToken(kc))
	f := filepath.Join(s.runDir, name+".kubeconfig.tmp")
	must(s.t, os.WriteFile(f, []byte(kc), 0o600))
	defer os.Remove(f)
	s.docKubectlOK(s.hub, s.docCmd("cluster-kubeconfig-secret", "", "cluster", name, "file", f))
}

func kcToken(kc string) string {
	for _, l := range strings.Split(kc, "\n") {
		if i := strings.Index(l, "token: "); i >= 0 {
			return strings.TrimSpace(l[i+len("token: "):])
		}
	}
	return ""
}

func (s *suite) stepRegister() {
	t := s.t
	s.storeSpokeKubeconfig(s.spoke1, "spoke1")
	s.storeSpokeKubeconfig(s.spoke2, "spoke2")

	// spoke1 with the CLI.
	s.sharkoSays(3*time.Minute, "", s.docCmd("cli-add-cluster", "", "cluster", "spoke1", "secret", "spoke1"),
		"Registering cluster spoke1... done")
	// spoke2 with the API.
	var res struct{ Status string }
	s.api.call("POST", "/api/v1/clusters", map[string]any{
		"name": "spoke2", "creds_source": "secret-kubeconfig", "secret_path": "spoke2",
	}, &res, 200, 201, 207)
	if res.Status != "success" {
		t.Fatalf("registering spoke2 through the API did not succeed: status %q", res.Status)
	}

	// Both show up, and neither says "missing" or "not managed yet".
	s.waitFor(2*time.Minute, "sharko list-clusters shows spoke1 and spoke2", func() string {
		rows, raw := s.listClusters()
		for _, n := range []string{"spoke1", "spoke2"} {
			r, ok := rows[n]
			if !ok {
				return n + " is not in the list:\n" + raw
			}
			if r.Status == "missing" || r.Status == "not managed yet" {
				return fmt.Sprintf("%s says %q:\n%s", n, r.Status, raw)
			}
		}
		return ""
	})
	s.sharkoSays(2*time.Minute, "", s.docCmd("cli-test-cluster", "", "cluster", "spoke1"))

	// ArgoCD cluster Secrets exist. Only names and labels are read, never the data.
	r := s.kubectl(s.hub, "get", "secrets", "-n", s.argoNS, "-l", "argocd.argoproj.io/secret-type=cluster",
		"-o", `jsonpath={range .items[*]}{.metadata.name}{"\n"}{end}`)
	if r.Err != nil {
		t.Fatalf("could not list ArgoCD cluster Secrets: %v %s", r.Err, r.Out)
	}
	for _, n := range []string{"spoke1", "spoke2"} {
		if !strings.Contains(r.Out, n) {
			t.Fatalf("no ArgoCD cluster Secret for %s. Secrets found:\n%s", n, r.Out)
		}
	}
	s.waitGiteaFile(time.Minute, "managed-clusters.yaml")
	mc := s.giteaFileText("managed-clusters.yaml")
	for _, n := range []string{"spoke1", "spoke2"} {
		if !strings.Contains(mc, n) {
			t.Fatalf("managed-clusters.yaml in Git does not list %s:\n%s", n, mc)
		}
	}

	// ArgoCD says Unknown for a cluster until an app targets it, so the check
	// comes after the connectivity-check apps are good.
	s.waitAppsGood(5*time.Minute, "connectivity-check-spoke1", "connectivity-check-spoke2")
	s.waitFor(2*time.Minute, "STATUS reads Successful for both clusters", func() string {
		rows, raw := s.listClusters()
		for _, n := range []string{"spoke1", "spoke2"} {
			if rows[n].Status != "Successful" {
				return fmt.Sprintf("%s STATUS is %q:\n%s", n, rows[n].Status, raw)
			}
		}
		return ""
	})
}

// ---------------------------------------------------------------------------
// Step 10: two add-ons into the catalog, one with the CLI and one with the API.
// ---------------------------------------------------------------------------

func (s *suite) stepCatalog() {
	t := s.t
	s.sharkoSays(3*time.Minute, "", s.docCmd("cli-add-to-catalog", "", "addon", metricsServer, "version", metricsServerVer),
		metricsServer+" added to catalog.yaml.")
	s.api.call("POST", "/api/v1/catalog/addons", map[string]any{
		"addons": []map[string]any{{"name": ksm, "from_marketplace": true, "version": ksmVer}},
	}, nil, 200, 201)

	s.waitFor(2*time.Minute, "sharko list-addons shows both", func() string {
		r := s.sharko(time.Minute, "", s.docCmd("cli-list-addons", ""))
		if r.Err != nil {
			return r.Err.Error()
		}
		var missing []string
		for _, w := range []string{metricsServer, metricsServerVer, ksm, ksmVer} {
			if !strings.Contains(r.Out, w) {
				missing = append(missing, w)
			}
		}
		if len(missing) > 0 {
			return fmt.Sprintf("list-addons does not show %v:\n%s", missing, r.Out)
		}
		return ""
	})
	s.waitGiteaFile(time.Minute, "catalog.yaml")
	cat := s.giteaFileText("catalog.yaml")
	for _, n := range []string{metricsServer, ksm} {
		if !strings.Contains(cat, n) {
			t.Fatalf("catalog.yaml in Git does not list %s:\n%s", n, cat)
		}
		s.waitGiteaFile(time.Minute, "values/global/"+n+".yaml")
	}
	s.waitFor(3*time.Minute, "ApplicationSets for both add-ons exist", func() string {
		sets, err := s.argoAppSets()
		if err != nil {
			return err.Error()
		}
		var missing []string
		for _, n := range []string{"sharko-" + metricsServer, "sharko-" + ksm} {
			if !sets[n] {
				missing = append(missing, n)
			}
		}
		if len(missing) == 0 {
			return ""
		}
		return strings.Join(missing, ", ") + " missing"
	})
	// Nothing is on yet, so there is no add-on Application.
	apps, err := s.argoApps()
	must(t, err)
	for n := range apps {
		if strings.HasPrefix(n, metricsServer+"-") || strings.HasPrefix(n, ksm+"-") {
			t.Fatalf("ArgoCD already has the app %s, but no add-on is turned on yet", n)
		}
	}

	// The quickstart's own first add-on, exactly as quickstart.md shows it:
	// into the catalog and on for one cluster, in one pull request.
	s.sharkoSays(3*time.Minute, "", s.docCmd("quickstart-first-addon", "", "cluster", "spoke2"),
		quickAddon+" added to catalog.yaml and switched on for spoke2.")
	s.waitFor(3*time.Minute, "the ApplicationSet of the quickstart add-on exists", func() string {
		sets, err := s.argoAppSets()
		if err != nil {
			return err.Error()
		}
		if !sets["sharko-"+quickAddon] {
			return "sharko-" + quickAddon + " missing"
		}
		return ""
	})
}

// ---------------------------------------------------------------------------
// Step 11: turn on. metrics-server on spoke1 only (with the CLI), and
// kube-state-metrics on both (with the API).
// ---------------------------------------------------------------------------

func (s *suite) stepEnable() {
	t := s.t
	// kind's kubelet has no certificate the add-on trusts, so this flag is
	// needed on kind (the playground does the same).
	s.sharkoSays(3*time.Minute, "", s.docCmd("cli-enable-addon", "", "cluster", "spoke1", "addon", metricsServer,
		"version", metricsServerVer, "values-json", `{"args":["--kubelet-insecure-tls"]}`),
		"Enabling "+metricsServer+" on spoke1... done")
	for _, c := range []string{"spoke1", "spoke2"} {
		s.api.call("POST", "/api/v1/v4/clusters/"+c+"/addons/"+ksm, map[string]any{"yes": true}, nil, 200, 201)
	}

	s.waitAppsGood(8*time.Minute, metricsServer+"-spoke1", ksm+"-spoke1", ksm+"-spoke2", quickAddon+"-spoke2")
	s.waitSpokePods(s.spoke1, "kube-system", metricsServer, 3*time.Minute)
	s.waitSpokePods(s.spoke1, "monitoring", ksm, 3*time.Minute)
	s.waitSpokePods(s.spoke2, "monitoring", ksm, 3*time.Minute)
	s.waitSpokePods(s.spoke2, quickAddon, quickAddon, 4*time.Minute)

	// metrics-server was NOT turned on for spoke2.
	apps, err := s.argoApps()
	must(t, err)
	if a, ok := apps[metricsServer+"-spoke2"]; ok {
		t.Fatalf("ArgoCD has the app %s, but %s was turned on for spoke1 only", a.Name, metricsServer)
	}
	if left := s.spokeLeftovers(s.spoke2, metricsServer); len(left) > 0 {
		t.Fatalf("spoke2 has objects of %s, but it was turned on for spoke1 only: %v", metricsServer, left)
	}

	// What Sharko shows for each cluster.
	for cl, want := range map[string][]string{"spoke1": {metricsServer, ksm}, "spoke2": {ksm, quickAddon}} {
		var d struct {
			Addons []struct {
				AddonName          string `json:"addon_name"`
				Enabled            bool   `json:"enabled"`
				ArgocdHealthStatus string `json:"argocd_health_status"`
			} `json:"addons"`
		}
		s.waitFor(2*time.Minute, "Sharko shows the add-ons healthy on "+cl, func() string {
			s.api.call("GET", "/api/v1/clusters/"+cl, nil, &d, 200)
			var bad []string
			for _, w := range want {
				found := false
				for _, a := range d.Addons {
					if a.AddonName == w && a.Enabled {
						found = true
						if a.ArgocdHealthStatus != "Healthy" {
							bad = append(bad, fmt.Sprintf("%s health=%q", w, a.ArgocdHealthStatus))
						}
					}
				}
				if !found {
					bad = append(bad, w+" is not shown as enabled")
				}
			}
			return strings.Join(bad, "; ")
		})
	}

	// The list-clusters ADDONS column: 2 and 2. (The count skips label keys
	// with a slash. If it shows 0 on this layout, that is a finding for F,
	// not something to work around here.)
	rows, raw := s.listClusters()
	if rows["spoke1"].Addons != 2 || rows["spoke2"].Addons != 2 {
		t.Fatalf("sharko list-clusters should show ADDONS 2 for spoke1 and 2 for spoke2, but it shows:\n%s", raw)
	}
}

// ---------------------------------------------------------------------------
// Step 12: turn off, remove from the catalog, and look for leftovers.
// ---------------------------------------------------------------------------

func (s *suite) stepRemove() {
	t := s.t
	s.sharkoSays(3*time.Minute, "", s.docCmd("cli-disable-addon", "", "cluster", "spoke1", "addon", metricsServer),
		"Disabling "+metricsServer+" on spoke1... done")
	s.sharkoSays(3*time.Minute, "", s.docCmd("cli-disable-addon", "", "cluster", "spoke2", "addon", quickAddon),
		"Disabling "+quickAddon+" on spoke2... done")
	for _, c := range []string{"spoke1", "spoke2"} {
		s.api.call("DELETE", "/api/v1/v4/clusters/"+c+"/addons/"+ksm, map[string]any{"yes": true}, nil, 200, 201)
	}
	s.waitAppsGone(5*time.Minute, metricsServer+"-spoke1", ksm+"-spoke1", ksm+"-spoke2", quickAddon+"-spoke2")

	s.sharkoSays(3*time.Minute, "", s.docCmd("cli-remove-addon", "", "addon", ksm), "Addon "+ksm+" removed from the catalog.")
	s.sharkoSays(3*time.Minute, "", s.docCmd("cli-remove-addon", "", "addon", quickAddon), "Addon "+quickAddon+" removed from the catalog.")
	s.api.call("DELETE", "/api/v1/catalog/addons/"+metricsServer+"?confirm=true", nil, nil, 200)

	s.waitFor(4*time.Minute, "both ApplicationSets are gone", func() string {
		sets, err := s.argoAppSets()
		if err != nil {
			return err.Error()
		}
		var left []string
		for _, n := range []string{"sharko-" + metricsServer, "sharko-" + ksm, "sharko-" + quickAddon} {
			if sets[n] {
				left = append(left, n)
			}
		}
		if len(left) == 0 {
			return ""
		}
		return strings.Join(left, ", ") + " still there"
	})

	// Nothing of them runs on the spokes. The monitoring namespace may stay
	// (user-guide/addons.md says so), but it must be empty of the add-on.
	s.waitSpokeEmpty(s.spoke1, metricsServer, 3*time.Minute)
	s.waitSpokeEmpty(s.spoke1, ksm, 3*time.Minute)
	s.waitSpokeEmpty(s.spoke2, ksm, 3*time.Minute)
	s.waitSpokeEmpty(s.spoke2, quickAddon, 3*time.Minute)
	s.waitSpokeEmpty(s.spoke2, metricsServer, time.Second)

	// And nothing of them in Git.
	s.waitFor(2*time.Minute, "Git has no trace of the add-ons", func() string {
		var left []string
		cat := s.giteaFileText("catalog.yaml")
		for _, n := range []string{metricsServer, ksm, quickAddon} {
			if strings.Contains(cat, n) {
				left = append(left, "catalog.yaml still lists "+n)
			}
			if ok, _, _, _ := s.giteaGet("values/global/" + n + ".yaml"); ok {
				left = append(left, "values/global/"+n+".yaml is still there")
			}
		}
		for _, c := range []string{"spoke1", "spoke2"} {
			if ok, _, _, txt := s.giteaGet("cluster-addons/" + c + ".yaml"); ok {
				_ = txt
				body := s.giteaFileText("cluster-addons/" + c + ".yaml")
				for _, n := range []string{metricsServer, ksm, quickAddon} {
					if strings.Contains(body, n) {
						left = append(left, "cluster-addons/"+c+".yaml still lists "+n)
					}
				}
			}
		}
		return strings.Join(left, "; ")
	})

	rows, raw := s.listClusters()
	if rows["spoke1"].Addons != 0 || rows["spoke2"].Addons != 0 {
		t.Fatalf("sharko list-clusters should show ADDONS 0 for both clusters, but it shows:\n%s", raw)
	}
	var _ = json.Marshal
}
