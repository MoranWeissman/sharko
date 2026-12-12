package orchestrator

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/catalog"
)

// certManagerNeedingCRDs is a Marketplace list whose cert-manager entry
// needs the installCRDs value, like the real one in catalog/addons.yaml.
func certManagerNeedingCRDs(t *testing.T) *catalog.Catalog {
	t.Helper()
	y := "version: \"1\"\naddons:\n" +
		"  - name: cert-manager\n" +
		"    description: Test entry.\n" +
		"    chart: cert-manager\n" +
		"    repo: https://charts.jetstack.io\n" +
		"    default_namespace: cert-manager\n" +
		"    license: Apache-2.0\n" +
		"    category: security\n" +
		"    maintainers: [\"test\"]\n" +
		"    curated_by: [\"cncf-graduated\"]\n" +
		"    required_values:\n" +
		"      - key: installCRDs\n" +
		"        description: Set to true so the chart installs its own CRDs.\n"
	c, err := catalog.LoadBytes([]byte(y))
	if err != nil {
		t.Fatalf("building the test Marketplace list: %v", err)
	}
	return c
}

func comboReq(values map[string]interface{}) AddToCatalogRequest {
	return AddToCatalogRequest{
		Addons: []CatalogAddonInput{{
			Name: "cert-manager", FromMarketplace: true, Version: "1.14.5", Values: values,
		}},
		EnableOnCluster: "prod-eu",
		Yes:             true,
	}
}

// Without the needed value the combined add is refused, and nothing is written.
func TestAddToCatalog_ComboRefusesMissingRequiredValue(t *testing.T) {
	git := newMockGitProvider()
	registerV4Cluster(t, git, "prod-eu")
	o := newTestOrchestratorForCatalog(t, git)
	o.SetCuratedCatalog(certManagerNeedingCRDs(t))

	_, err := o.AddToCatalog(context.Background(), comboReq(nil))
	var sem *V4SemanticValidationError
	if !errors.As(err, &sem) || !strings.Contains(strings.Join(sem.Problems, " "), `missing required value "installCRDs"`) {
		t.Fatalf("expected a missing installCRDs refusal, got %v", err)
	}
}

// With the value sent on the same call, the pull request holds the value in
// the cluster's values file and the combined add goes through.
func TestAddToCatalog_ComboValuesSatisfyRequiredValue(t *testing.T) {
	git := newMockGitProvider()
	registerV4Cluster(t, git, "prod-eu")
	o := newTestOrchestratorForCatalog(t, git)
	o.SetCuratedCatalog(certManagerNeedingCRDs(t))

	if _, err := o.AddToCatalog(context.Background(), comboReq(map[string]interface{}{"installCRDs": true})); err != nil {
		t.Fatalf("AddToCatalog: %v", err)
	}
	body := string(git.files["values/clusters/prod-eu/cert-manager.yaml"])
	if !strings.Contains(body, "installCRDs: true") {
		t.Fatalf("cluster values file should hold installCRDs: true, got %q", body)
	}
}

// A value already in the cluster's file is kept; the new one is merged in.
func TestAddToCatalog_ComboValuesMergeOntoExistingFile(t *testing.T) {
	git := newMockGitProvider()
	registerV4Cluster(t, git, "prod-eu")
	git.files["values/clusters/prod-eu/cert-manager.yaml"] = []byte("replicaCount: 2\n")
	o := newTestOrchestratorForCatalog(t, git)
	o.SetCuratedCatalog(certManagerNeedingCRDs(t))

	if _, err := o.AddToCatalog(context.Background(), comboReq(map[string]interface{}{"installCRDs": true})); err != nil {
		t.Fatalf("AddToCatalog: %v", err)
	}
	body := string(git.files["values/clusters/prod-eu/cert-manager.yaml"])
	if !strings.Contains(body, "replicaCount: 2") || !strings.Contains(body, "installCRDs: true") {
		t.Fatalf("expected both values, got %q", body)
	}
}

// Settings with no cluster to put them on are refused in plain words.
func TestAddToCatalog_ValuesWithoutClusterRefused(t *testing.T) {
	git := newMockGitProvider()
	o := newTestOrchestratorForCatalog(t, git)
	req := comboReq(map[string]interface{}{"installCRDs": true})
	req.EnableOnCluster = ""
	_, err := o.AddToCatalog(context.Background(), req)
	if !errors.Is(err, ErrCatalogRequestInvalid) || !strings.Contains(err.Error(), CatalogValuesNeedClusterMessage) {
		t.Fatalf("expected the values-need-a-cluster refusal, got %v", err)
	}
	if CatalogValuesNeedClusterMessage != "settings are written to the cluster's own values file, so name the cluster to switch the addon on for. Without a cluster there is nowhere to put them." {
		t.Errorf("sentence changed: %q", CatalogValuesNeedClusterMessage)
	}
}

// The preview shows the cluster values file that holds the sent value.
func TestAddToCatalog_ComboDryRunShowsValuesFile(t *testing.T) {
	git := newMockGitProvider()
	registerV4Cluster(t, git, "prod-eu")
	o := newTestOrchestratorForCatalog(t, git)
	o.SetCuratedCatalog(certManagerNeedingCRDs(t))
	req := comboReq(map[string]interface{}{"installCRDs": true})
	req.DryRun = true
	res, err := o.AddToCatalog(context.Background(), req)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	found := false
	for _, f := range res.DryRun.FilesToWrite {
		if f.Path == "values/clusters/prod-eu/cert-manager.yaml" {
			found = true
		}
	}
	if !found {
		t.Errorf("preview must list the cluster values file")
	}
}

// The global values file this same pull request writes counts: once merged, a
// plain enable would read it, so the combined add must read it too.
func TestAddToCatalog_ComboCountsGlobalValuesFileFromSamePR(t *testing.T) {
	git := newMockGitProvider()
	registerV4Cluster(t, git, "prod-eu")
	o := newTestOrchestratorForCatalog(t, git)
	o.SetCuratedCatalog(certManagerNeedingCRDs(t))
	o.SetChartValuesFetcher(fakeChartValuesFetcher([]byte("installCRDs: false\n"), nil))

	if _, err := o.AddToCatalog(context.Background(), comboReq(nil)); err != nil {
		t.Fatalf("the generated global file holds installCRDs, so the add should pass: %v", err)
	}
}
