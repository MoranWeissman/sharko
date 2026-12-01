package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// LO-108: `sharko add-clusters` and its dry run said "no login found" both
// for a secret that is not there and for one the secrets store refused (or
// never answered about). The second may well be stored. The server now adds
// the step "credentials_unreadable" for it, and the CLI says Sharko could not
// read the login.

const (
	lo108PlanLine    = "- b  -- Sharko could not read its login"
	lo108Warning     = "WARNING: Sharko could not read the login (secret) for: b"
	lo108WarningWhy  = "The login may be stored, but the secrets store refused Sharko or did not answer. These would be registered with no connection. Check that Sharko may read the secret, then run this again."
	lo108ResultLine  = "[ok] b — registered with no connection (Sharko could not read its login)"
	lo108OldPlanLine = "- b  -- no login found"
)

func lo108Server(t *testing.T, realBody func(names []string) map[string]any) {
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
			switch c.Name {
			case "b":
				a["completed_steps"] = []string{"skip_credentials", "credentials_unreadable"}
			}
			results = append(results, a)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"total": len(results), "succeeded": len(results), "results": results})
	})
}

func TestAddClusters_SaysWhenALoginCouldNotBeRead_LO108(t *testing.T) {
	lo108Server(t, allOK)
	out, _ := runAddClusters(t, "n\n", nil, "a,b,c")
	for _, want := range []string{
		"- a  -- login found",
		lo108PlanLine,
		"- c  -- no login found",
		lo108Warning,
		lo108WarningWhy,
		"WARNING: no login (secret) was found for: c",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, lo108OldPlanLine) {
		t.Errorf("a login that could not be read is still called missing:\n%s", out)
	}
	if strings.Contains(out, "was found for: b") || strings.Contains(out, "was found for: c, b") {
		t.Errorf("b is named in the no-login warning:\n%s", out)
	}
}

func TestAddClustersHelp_NamesALoginThatCouldNotBeRead_LO108(t *testing.T) {
	want := "If Sharko could not read a\ncluster's login (the secrets store refused it or did not answer), it says that\ninstead."
	if !strings.Contains(addClustersCmd.Long, want) {
		t.Errorf("help lacks %q:\n%s", want, addClustersCmd.Long)
	}
}

func TestAddClusters_ResultSaysTheLoginCouldNotBeRead_LO108(t *testing.T) {
	lo108Server(t, func(names []string) map[string]any {
		return map[string]any{"total": 1, "succeeded": 1, "results": []map[string]any{
			{"status": "success", "cluster": map[string]any{"name": "b"}, "completed_steps": []string{"skip_credentials", "credentials_unreadable"}},
		}}
	})
	out, err := runAddClusters(t, "", map[string]string{"yes": "true"}, "b")
	if err != nil {
		t.Fatalf("unexpected error: %v\n%s", err, out)
	}
	if !strings.Contains(out, lo108ResultLine) {
		t.Errorf("output lacks %q:\n%s", lo108ResultLine, out)
	}
	if strings.Contains(out, "(no login was found)") {
		t.Errorf("the result still says no login was found:\n%s", out)
	}
}
