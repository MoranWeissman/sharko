package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/clusterreconciler"
	"github.com/MoranWeissman/sharko/internal/connectioncompare"
	"github.com/MoranWeissman/sharko/internal/models"
)

// LO-127: the managed secrets rows carried a field called self_heals, and the
// setting is called managed_cluster_self_heal. On a v4 repo every row said
// "self_heals: true" next to the setting's "false", which read like Sharko
// ignoring its own setting. The row field now says what it means:
// puts_back_on_its_own. The setting text says that rows already count it.

const lo127OldField = `"self_heals"`
const lo127NewField = `"puts_back_on_its_own"`

func TestManagedSecretRows_SayPutsBackOnItsOwn_NotSelfHeals_LO127(t *testing.T) {
	for name, v := range map[string]interface{}{
		"connection row": connectionSecretRow{PutsBackOnItsOwn: true},
		"values row":     addonValuesSecretRow{PutsBackOnItsOwn: true},
		"merged row":     managedSecretRow{PutsBackOnItsOwn: true},
	} {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), lo127NewField+":true") {
			t.Errorf("%s lacks %s: %s", name, lo127NewField, raw)
		}
		if strings.Contains(string(raw), lo127OldField) {
			t.Errorf("%s still says %s: %s", name, lo127OldField, raw)
		}
	}
}

func TestManagedSecretsEndpoint_HasNoSelfHealsField_LO127(t *testing.T) {
	argo := newStubArgoSrv(t, []map[string]interface{}{
		{"name": "prod-eu", "server": "https://prod-eu.example.com"},
	}, http.StatusOK)
	_, router := reconcileTestServer(t, &reconcileFakeGP{
		managedYAML: []byte("clusters:\n- name: prod-eu\n  labels:\n    datadog: enabled\n"),
	}, argo.URL)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/managed-secrets", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body=%s)", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, lo127NewField) {
		t.Errorf("the answer lacks %s:\n%s", lo127NewField, body)
	}
	if strings.Contains(body, lo127OldField) {
		t.Errorf("the answer still says %s:\n%s", lo127OldField, body)
	}
}

// A deleted connection Sharko manages comes back on the next check whatever
// the setting says, so its row says so, and the page does not say it is
// waiting for a click. Taken through the real row builder, so the rule must
// see the row's final state.
func TestConnectionRow_ADeletedConnectionComesBack_LO127(t *testing.T) {
	missing := func(v *connectionComparisonView) {
		v.Status = string(connectioncompare.StatusMissing)
	}

	srv := newTestServer()
	v := fleetView("prod-eu", missing)
	row := fleetRowFor(t, srv, fleetCluster("prod-eu"), &v)
	if row.State != "missing" {
		t.Fatalf("state = %q, want missing", row.State)
	}
	if !row.PutsBackOnItsOwn {
		t.Error("a deleted connection Sharko manages comes back on its own, but the row says it does not")
	}

	srv = newTestServer()
	guest := models.Cluster{Name: "guest", Managed: true, ConnectionManagedBy: models.ConnectionManagedByUser}
	v = fleetView("guest", func(v *connectionComparisonView) {
		missing(v)
		v.OwnershipMode = string(connectioncompare.ModeSelfManaged)
	})
	if row := fleetRowFor(t, srv, guest, &v); row.PutsBackOnItsOwn {
		t.Errorf("Sharko never makes a self-managed connection again, but the row (state %q) says it does", row.State)
	}

	srv = newTestServer()
	v = fleetView("someone-elses", func(v *connectionComparisonView) {
		v.Status = string(connectioncompare.StatusOwnershipConflict)
		v.Scope = string(connectioncompare.ScopeOwnershipConflict)
		v.OwnershipMode = string(connectioncompare.ModeForeignOwned)
	})
	// On a v4 repo, where label drift is always put back, so only the
	// foreign rule keeps this row false.
	v4 := fleetCluster("someone-elses")
	v4.LastReconcile = &models.ClusterLastReconcile{ComparedPath: clusterreconciler.V4ManagedClustersPath}
	if row := fleetRowFor(t, srv, v4, &v); row.State != "foreign" || row.PutsBackOnItsOwn {
		t.Errorf("a Secret Sharko does not own is left alone: state %q, puts_back_on_its_own %v", row.State, row.PutsBackOnItsOwn)
	}
}

// The setting's own words say that rows already count it, by the new name.
func TestSelfHealSetting_PointsAtTheRowField_LO127(t *testing.T) {
	raw, err := os.ReadFile("../../docs/swagger/swagger.json")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	for _, want := range []string{
		"Each row of GET /system/managed-secrets says in puts_back_on_its_own whether Sharko puts that secret back on its own. That answer already counts this setting, so a row on a v4 repo can say true while this says false.",
		"The puts_back_on_its_own field on each managed-secrets row already counts this setting. Admin only.",
		// LO-127's product call: the setting says plainly that on v4 add-on labels always come back.
		"On a repo in the v4 layout this setting does not matter for add-on labels: Sharko always puts them back on its own",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("the generated API description is missing:\n%s", want)
		}
	}
	if strings.Contains(doc, lo127OldField) {
		t.Errorf("the generated API description still names %s", lo127OldField)
	}
}
