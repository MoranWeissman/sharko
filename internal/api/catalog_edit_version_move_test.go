package api

// Review of launch readiness R2, fix 2: PATCH /api/v1/catalog/addons/{name}
// that changes the version answers like an upgrade on all clusters. A
// values file the new chart's values.schema.json refuses is 422
// values_refused_by_chart_schema with no pull request, and a lower version
// needs confirm_downgrade (400 downgrade_needs_confirmation without it).

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// podinfo 6.9.0 has a schema that allows only image and replicaCount.
const walkPodinfoSchema690 = `{"type":"object","additionalProperties":false,"properties":{"image":{"type":"object"},"replicaCount":{"type":"integer"}}}`

func TestEditCatalogEntryRoute_SchemaRefusal_Is422(t *testing.T) {
	for _, tc := range []struct {
		name string
		body map[string]interface{}
	}{
		{"version only", map[string]interface{}{"version": "6.9.0"}},
		// With repo_url the version is looked up through the guarded client
		// (wireTypedChartChecks). That wiring used to leave the schema out.
		{"with repo_url", map[string]interface{}{"version": "6.9.0", "repo_url": walkPodinfoRepo}},
	} {
		t.Run(tc.name, func(t *testing.T) { editSchemaRefusal(t, tc.body) })
	}
}

func editSchemaRefusal(t *testing.T, body map[string]interface{}) {
	t.Helper()
	srv, git := newUpgradeWalkServer(t)
	srv.chartSchemaFn = func(_ context.Context, _, _, version string) ([]byte, bool, error) {
		if version == "6.9.0" {
			return []byte(walkPodinfoSchema690), true, nil
		}
		return nil, false, nil
	}
	// A person added a setting chart 6.9.0 does not allow.
	git.files["values/global/podinfo.yaml"] = append(git.files["values/global/podinfo.yaml"], []byte("oldSetting: true\n")...)

	w := patchCatalogEntry(t, srv, "podinfo", body)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body=%s)", w.Code, w.Body.String())
	}
	msg, code, _ := decodeErrorBody(t, w)
	if code != CodeValuesRefusedBySchema {
		t.Errorf("code = %q, want %q", code, CodeValuesRefusedBySchema)
	}
	if !strings.Contains(msg, "The podinfo chart 6.9.0 does not accept values/global/podinfo.yaml") || !strings.Contains(msg, "oldSetting") {
		t.Errorf("message must name the file and the setting: %s", msg)
	}
	if len(git.prs) != 0 || git.catalogVersion(t, "podinfo") != "6.7.1" {
		t.Fatal("a refused edit must change nothing")
	}
}

func TestEditCatalogEntryRoute_Downgrade_NeedsConfirmDowngrade(t *testing.T) {
	srv, git := newUpgradeWalkServer(t)
	if w := patchCatalogEntry(t, srv, "podinfo", map[string]interface{}{"version": "6.9.0"}); w.Code != http.StatusOK {
		t.Fatalf("setup edit to 6.9.0: status = %d (body=%s)", w.Code, w.Body.String())
	}
	prsBefore := len(git.prs)

	w := patchCatalogEntry(t, srv, "podinfo", map[string]interface{}{"version": "6.8.0"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body=%s)", w.Code, w.Body.String())
	}
	msg, code, _ := decodeErrorBody(t, w)
	if code != CodeDowngradeNeedsConfirmation {
		t.Errorf("code = %q, want %q", code, CodeDowngradeNeedsConfirmation)
	}
	if want := orchestrator.CatalogEditDowngradeNeedsConfirmationMessage("podinfo", "6.9.0", "6.8.0"); msg != want {
		t.Errorf("message =\n  %q\nwant\n  %q", msg, want)
	}
	if len(git.prs) != prsBefore || git.catalogVersion(t, "podinfo") != "6.9.0" {
		t.Fatal("a downgrade that was not confirmed must change nothing")
	}

	w = patchCatalogEntry(t, srv, "podinfo", map[string]interface{}{"version": "6.8.0", "confirm_downgrade": true})
	if w.Code != http.StatusOK {
		t.Fatalf("confirmed: status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	if got := git.catalogVersion(t, "podinfo"); got != "6.8.0" {
		t.Errorf("confirmed downgrade: catalog = %q, want 6.8.0", got)
	}
}
