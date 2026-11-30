package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// LO-108, the case with no secrets store set up: `sharko add-clusters` and
// its dry run said "no login found", but Sharko did not look for a login at
// all. The server now adds the step "credentials_no_store" for it, and the
// CLI says no secrets store is set up.

const (
	lo108NoStorePlanLine   = "- b  -- no secrets store is set up, so Sharko did not look for a login"
	lo108NoStoreWarning    = "WARNING: no secrets store is set up, so Sharko did not look for a login (secret) for: b"
	lo108NoStoreWarningWhy = "These would be registered with no connection. Sharko cannot reach them until a secrets store is set up and holds a login for each."
	lo108NoStoreResultLine = "[ok] b — registered with no connection (no secrets store is set up)"
)

func lo108NoStoreServer(t *testing.T, realBody func(names []string) map[string]any) {
	t.Helper()
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		var req batchRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		if len(req.Clusters) > 0 && !req.Clusters[0].DryRun {
			names := []string{}
			for _, c := range req.Clusters {
				names = append(names, c.Name)
			}
			_ = json.NewEncoder(w).Encode(realBody(names))
			return
		}
		results := []map[string]any{}
		for _, c := range req.Clusters {
			a := previewAnswer(c.Name, c.Name == "a")
			if c.Name == "b" {
				a["completed_steps"] = []string{"skip_credentials", "credentials_no_store"}
			}
			results = append(results, a)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"total": len(results), "succeeded": len(results), "results": results})
	})
}

func TestAddClusters_SaysWhenNoSecretsStoreIsSetUp_LO108(t *testing.T) {
	lo108NoStoreServer(t, allOK)
	out, _ := runAddClusters(t, "n\n", nil, "a,b,c")
	for _, want := range []string{
		"- a  -- login found",
		lo108NoStorePlanLine,
		"- c  -- no login found",
		lo108NoStoreWarning,
		lo108NoStoreWarningWhy,
		"WARNING: no login (secret) was found for: c",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for _, banned := range []string{
		"- b  -- no login found",
		"was found for: b",
		"was found for: c, b",
		"- b  -- Sharko could not read its login",
	} {
		if strings.Contains(out, banned) {
			t.Errorf("with no secrets store, b is still described as %q:\n%s", banned, out)
		}
	}
}

func TestAddClustersHelp_NamesTheNoSecretsStoreCase_LO108(t *testing.T) {
	want := "If no secrets store is set up, it says that, because then Sharko did\nnot look for a login at all."
	if !strings.Contains(addClustersCmd.Long, want) {
		t.Errorf("help lacks %q:\n%s", want, addClustersCmd.Long)
	}
}

func TestAddClusters_ResultSaysNoSecretsStoreIsSetUp_LO108(t *testing.T) {
	lo108NoStoreServer(t, func(names []string) map[string]any {
		return map[string]any{"total": 1, "succeeded": 1, "results": []map[string]any{
			{"status": "success", "cluster": map[string]any{"name": "b"}, "completed_steps": []string{"skip_credentials", "credentials_no_store"}},
		}}
	})
	out, err := runAddClusters(t, "", map[string]string{"yes": "true"}, "b")
	if err != nil {
		t.Fatalf("unexpected error: %v\n%s", err, out)
	}
	if !strings.Contains(out, lo108NoStoreResultLine) {
		t.Errorf("output lacks %q:\n%s", lo108NoStoreResultLine, out)
	}
	if strings.Contains(out, "(no login was found)") {
		t.Errorf("the result still says no login was found:\n%s", out)
	}
}
