package serverrender

// lo24_initial_secret_rbac_test.go — leftover LO-24. After the first admin
// picks a new password, Sharko deletes its own sharko-initial-admin-secret.
// The chart's Role has to let it read that Secret (to see that Sharko made
// it) and delete it. Without the delete the change still works, but the old
// password stays in the cluster.

import (
	"strings"
	"testing"
)

func TestChartLetsSharkoDeleteItsFirstPasswordSecret(t *testing.T) {
	res := renderChart(t)
	var verbs []string
	for _, doc := range res.Docs {
		if doc["kind"] != "Role" {
			continue
		}
		rules, _ := doc["rules"].([]any)
		for _, r := range rules {
			rule, _ := r.(map[string]any)
			names, _ := rule["resourceNames"].([]any)
			for _, n := range names {
				if n != "sharko-initial-admin-secret" {
					continue
				}
				vs, _ := rule["verbs"].([]any)
				for _, v := range vs {
					verbs = append(verbs, v.(string))
				}
			}
		}
	}
	got := "," + strings.Join(verbs, ",") + ","
	for _, want := range []string{"get", "delete"} {
		if !strings.Contains(got, ","+want+",") {
			t.Errorf("the Role's verbs on sharko-initial-admin-secret are %v; want %q in them (Sharko reads the Secret, then deletes it after the first password change)", verbs, want)
		}
	}
}
