package serverrender

import (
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
