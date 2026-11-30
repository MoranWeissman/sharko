package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// LO-107: `sharko add-clusters --from-provider` registered a secret whose
// cluster Sharko already had under another name, because the server's list
// matched names only. The server now marks it registered and says the other
// name, and the CLI skips it and says why.

const lo107SkipLine = "Skipping prod-eu: it is already registered as prod."

func TestAlreadyRegisteredAsLine_Words_LO107(t *testing.T) {
	if got := alreadyRegisteredAsLine("prod-eu", "prod"); got != lo107SkipLine {
		t.Errorf("got %q, want %q", got, lo107SkipLine)
	}
}

func TestAddClustersHelp_SaysAClusterUnderAnotherNameIsSkipped_LO107(t *testing.T) {
	want := "A cluster Sharko already has under\nanother name is skipped, and the command says which name."
	if !strings.Contains(addClustersCmd.Long, want) {
		t.Errorf("help lacks %q:\n%s", want, addClustersCmd.Long)
	}
}

func TestAddClustersFromProvider_SkipsAClusterKnownUnderAnotherName_LO107(t *testing.T) {
	var asked []string
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/providers/clusters":
			_ = json.NewEncoder(w).Encode(map[string]any{"clusters": []map[string]any{
				{"name": "prod-eu", "region": "eu-west-1", "registered": true, "registered_as": "prod"},
				{"name": "staging", "region": "", "registered": true},
				{"name": "brand-new", "region": "", "registered": false},
			}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/clusters/batch":
			var req batchRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			results := []map[string]any{}
			for _, c := range req.Clusters {
				asked = append(asked, c.Name)
				results = append(results, previewAnswer(c.Name, true))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"total": len(results), "succeeded": len(results), "results": results})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected", 500)
		}
	})

	out, err := runAddClusters(t, "", map[string]string{"from-provider": "true", "dry-run": "true"})
	if err != nil {
		t.Fatalf("unexpected error: %v\n%s", err, out)
	}
	if strings.Join(asked, ",") != "brand-new" {
		t.Errorf("the check was asked about %v, want only brand-new", asked)
	}
	if !strings.Contains(out, lo107SkipLine) {
		t.Errorf("output lacks %q:\n%s", lo107SkipLine, out)
	}
	if strings.Contains(out, "Skipping staging") {
		t.Errorf("a cluster registered under its own name needs no line:\n%s", out)
	}
}
