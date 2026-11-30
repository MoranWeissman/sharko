package serverrender

import "testing"

// lo20_chart_repos_test.go — leftover LO-20 (2026-11-29). The Helm value
// chartRepos.allowPrivateNetworks is off unless it is a real true.

func chartReposAllowPrivateValue(t *testing.T, args ...string) (string, bool) {
	t.Helper()
	for _, spec := range podSpecs(renderServerChart(t, args...)) {
		if !spec.runsSharko() {
			continue
		}
		for _, c := range spec.Containers {
			for _, e := range c.Env {
				if e.Name == "SHARKO_CHART_REPOS_ALLOW_PRIVATE" {
					return e.Value, true
				}
			}
		}
	}
	return "", false
}

func TestLO20_ChartReposAllowPrivateNetworks(t *testing.T) {
	if v, found := chartReposAllowPrivateValue(t); found {
		t.Errorf("the default install sets SHARKO_CHART_REPOS_ALLOW_PRIVATE=%q; it must not be set at all", v)
	}
	if v, found := chartReposAllowPrivateValue(t, "--set", "chartRepos.allowPrivateNetworks=true"); !found || v != "true" {
		t.Errorf("chartRepos.allowPrivateNetworks=true rendered %q (found=%v), want \"true\"", v, found)
	}
	if v, found := chartReposAllowPrivateValue(t, "--set-string", "chartRepos.allowPrivateNetworks=false"); found {
		t.Errorf("a quoted \"false\" turned the setting on (%q)", v)
	}
}
