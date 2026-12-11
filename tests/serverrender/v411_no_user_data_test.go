package serverrender

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// V411 Story U. A render with no live cluster is what an ArgoCD sync applies
// and what a Helm revision saves. If it carried users or a password hash, a
// sync would reset them and a rollback would put an old copy back. Sharko
// makes and owns those objects itself, so no render may carry them.
func TestV411NoRenderCarriesUsersOrPasswordHashes(t *testing.T) {
	cases := map[string][]string{
		"default":           nil,
		"inline password":   {"--set", "bootstrapAdmin.password=v411-inline-pw"},
		"existing Secret":   {"--set", "bootstrapAdmin.existingSecret.name=op-secret"},
		"no initial Secret": {"--set", "bootstrapAdmin.writeInitialSecret=false"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			render := renderChart(t, args...)
			for _, banned := range []string{"admin.password", "admin.initialPassword", "accounts:"} {
				if strings.Contains(render.Raw, banned) {
					t.Errorf("the render carries %q; users and hashes must only be made by Sharko", banned)
				}
			}
			for _, doc := range render.Docs {
				meta, _ := doc["metadata"].(map[string]any)
				n, _ := meta["name"].(string)
				if doc["kind"] == "ConfigMap" && strings.HasSuffix(n, "-users") {
					t.Errorf("the chart renders a users ConfigMap %q", n)
				}
				if doc["kind"] == "Secret" && strings.HasSuffix(n, "-auth") {
					t.Errorf("the chart renders the Secret Sharko owns, %q", n)
				}
			}
		})
	}
}

// The one-time carry. During the upgrade that installs 4.1.1, Helm's
// three-way patch would drop admin.password from the chart Secret (the old
// revision had it, the new manifest would not), before Sharko has copied it.
// So it is carried exactly as it is live, but ONLY until Sharko has made
// "<fullname>-auth". Both lookups are replaced by values stand-ins in a
// scratch copy of the chart.
func TestV411AdminHashIsCarriedOnlyUntilSharkoOwnsIt(t *testing.T) {
	chart := copyChartWithLookupStandIn(t, false)
	secretPath := filepath.Join(chart, "templates", "secret.yaml")
	body, err := os.ReadFile(secretPath)
	if err != nil {
		t.Fatal(err)
	}
	const ownedLookup = `(lookup "v1" "Secret" .Release.Namespace (printf "%s-auth" $secretName))`
	if strings.Count(string(body), ownedLookup) != 1 {
		t.Fatalf("secret.yaml no longer looks up the Secret Sharko owns exactly once:\n%s", ownedLookup)
	}
	text := strings.Replace(string(body), ownedLookup, `.Values.simOwned`, 1)
	if err := os.WriteFile(secretPath, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	render := func(owned bool) string {
		args := []string{"template", "sharko", chart,
			"--set-string", `simExisting.data.admin\.password=T0xESEFTSA==`,
			"--set-string", `simExisting.data.admin\.initialPassword=b2xkcGxhaW4=`}
		if owned {
			args = append(args, "--set", "simOwned.data.x=eA==")
		} else {
			args = append(args, "--set", "simOwned=null")
		}
		out, err := exec.Command("helm", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("render: %v\n%s", err, out)
		}
		return string(out)
	}
	before := render(false)
	if !strings.Contains(before, "admin.password: T0xESEFTSA==") ||
		!strings.Contains(before, "admin.initialPassword: b2xkcGxhaW4=") {
		t.Error("before Sharko owns the store, the live admin hash is not carried exactly; " +
			"the 4.1.1 upgrade would delete it before Sharko copies it")
	}
	after := render(true)
	if strings.Contains(after, "admin.password") || strings.Contains(after, "admin.initialPassword") {
		t.Error("after Sharko owns the store, the chart still renders the admin hash, so a rollback " +
			"or a sync could put an old one back")
	}
}

// The upgrade doc says what a rollback really does. Pinned by exact text, and
// the old promise is banned.
func TestV411UpgradeDocSaysWhatARollbackDoes(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "site", "operator", "upgrading-and-rollback.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := strings.Join(strings.Fields(string(raw)), " ")
	for _, want := range []string{
		"Helm does not hold a copy of them, so a rollback between 4.1.1 and a newer version, or an ArgoCD sync, leaves them as they are.",
		"So the old version comes up with the users and the admin password it had back then: users added later are missing, and an admin password you have since changed works again.",
		"Change the admin password again after such a rollback.",
		"| Users and their roles | the `sharko-auth-users` ConfigMap (made by Sharko, not by the chart) |",
		"| Passwords (stored as hashes) | the `sharko-auth` Secret (made by Sharko, not by the chart) |",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("the upgrade doc lost this sentence:\n%s", want)
		}
	}
	for _, banned := range []string{
		"| Users and their roles | the `sharko-users` ConfigMap |",
		"| Passwords (stored as hashes) | the `sharko` Secret |",
	} {
		if strings.Contains(doc, banned) {
			t.Errorf("the upgrade doc still makes the old promise:\n%s", banned)
		}
	}
}
