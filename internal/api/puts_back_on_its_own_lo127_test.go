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
//
// For this minor version the old name is still sent next to the new one,
// with the same value, and the API description marks it deprecated, so a
// caller that reads self_heals does not break in a minor release.

const lo127OldField = `"self_heals"`
const lo127NewField = `"puts_back_on_its_own"`

// lo127DeprecatedSentence is the exact description the old field carries
// in the generated API description.
const lo127DeprecatedSentence = "Deprecated: self_heals is the old name of puts_back_on_its_own. It is kept for this minor version only, always carries the same value, and will be removed. Read puts_back_on_its_own."

func TestManagedSecretRows_SendBothNamesWithTheSameValue_LO127(t *testing.T) {
	for _, want := range []bool{true, false} {
		for name, v := range map[string]interface{}{
			"connection row": connectionSecretRow{PutsBackOnItsOwn: want},
			"values row":     addonValuesSecretRow{PutsBackOnItsOwn: want},
			"merged row":     managedSecretRow{PutsBackOnItsOwn: want},
			// A row built with the two out of step still goes out with the
			// old name copied from the new one.
			"connection row, old name wrong": connectionSecretRow{PutsBackOnItsOwn: want, SelfHeals: !want},
			"values row, old name wrong":     addonValuesSecretRow{PutsBackOnItsOwn: want, SelfHeals: !want},
			"merged row, old name wrong":     managedSecretRow{PutsBackOnItsOwn: want, SelfHeals: !want},
		} {
			raw, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]interface{}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if got["puts_back_on_its_own"] != want {
				t.Errorf("%s (want %v): puts_back_on_its_own = %v: %s", name, want, got["puts_back_on_its_own"], raw)
			}
			if got["self_heals"] != want {
				t.Errorf("%s (want %v): self_heals = %v, it must carry the same value as puts_back_on_its_own: %s", name, want, got["self_heals"], raw)
			}
		}
	}
}

func TestManagedSecretsEndpoint_SendsBothNames_LO127(t *testing.T) {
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
	if !strings.Contains(body, lo127NewField) || !strings.Contains(body, lo127OldField) {
		t.Fatalf("the answer must carry both %s and %s:\n%s", lo127NewField, lo127OldField, body)
	}
	var resp struct {
		Conn []map[string]interface{} `json:"cluster_connection_secrets"`
		Rows []map[string]interface{} `json:"rows"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Conn) == 0 || len(resp.Rows) == 0 {
		t.Fatalf("expected rows to check, got %s", body)
	}
	for _, list := range [][]map[string]interface{}{resp.Conn, resp.Rows} {
		for _, row := range list {
			if _, ok := row["self_heals"]; !ok {
				t.Errorf("a row lacks self_heals: %v", row)
			}
			if row["self_heals"] != row["puts_back_on_its_own"] {
				t.Errorf("self_heals %v and puts_back_on_its_own %v differ on row %v", row["self_heals"], row["puts_back_on_its_own"], row)
			}
		}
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

// The setting's own words say that rows already count it, by the new name,
// and the old row field is marked deprecated on each of the three rows.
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

	var spec struct {
		Definitions map[string]struct {
			Properties map[string]struct {
				Type        string `json:"type"`
				Description string `json:"description"`
			} `json:"properties"`
		} `json:"definitions"`
		Paths map[string]map[string]struct {
			Description string `json:"description"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	for _, def := range []string{"internal_api.connectionSecretRow", "internal_api.addonValuesSecretRow", "internal_api.managedSecretRow"} {
		props := spec.Definitions[def].Properties
		if _, ok := props["puts_back_on_its_own"]; !ok {
			t.Errorf("%s lacks puts_back_on_its_own", def)
		}
		old, ok := props["self_heals"]
		if !ok {
			t.Errorf("%s lacks the deprecated self_heals field", def)
			continue
		}
		if old.Type != "boolean" || old.Description != lo127DeprecatedSentence {
			t.Errorf("%s self_heals must be a boolean marked deprecated with:\n%s\ngot type %q:\n%s", def, lo127DeprecatedSentence, old.Type, old.Description)
		}
	}
	// The setting's own route descriptions point only at the new name.
	for _, method := range []string{"get", "put"} {
		d := spec.Paths["/settings/managed-cluster-self-heal"][method].Description
		if d == "" {
			t.Errorf("no %s description for the self-heal setting", method)
		}
		if strings.Contains(d, "self_heals") {
			t.Errorf("the self-heal setting's %s description still names self_heals:\n%s", method, d)
		}
	}
}
