package serverrender

// lo_f_chart_test.go — the chart items of the no-leftovers epic, story F.
//
//	LO-115  the Git provider comment in values.yaml lists Gitea
//	LO-116  Sharko may "patch" events, not only "create" them: a repeat of an
//	        event is a patch, and with "create" alone it was refused
//	        ("forbidden") and the repair events were lost
//	LO-117  values.schema.json: an AI provider that is not one of the five,
//	        an enabled AI with no provider, or custom-openai with no baseURL
//	        now stops the install instead of installing without a word
//	LO-119  SHARKO_CATALOG_URLS has a chart value, and it is a Secret
//	        reference, never a plain value (the address can carry a token)
//
// Every render here goes through real `helm template`. helm is required: a
// missing binary fails the test rather than skipping it.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// LO-115
func TestChartValuesNameGiteaAsAGitProvider(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(repoRoot(t), "charts", "sharko", "values.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	want := `provider: ""      # "github" | "azuredevops" | "gitea"`
	if !strings.Contains(text, want) {
		t.Errorf("values.yaml does not list gitea as a Git provider; want the line %q", want)
	}
	old := `provider: ""      # "github" | "azuredevops"` + "\n"
	if strings.Contains(text, old) {
		t.Errorf("values.yaml still lists only github and azuredevops: %q", old)
	}
}

// eventVerbs returns the verbs the chart's Role grants on "events".
func eventVerbs(t *testing.T) []string {
	t.Helper()
	res := renderChart(t)
	var verbs []string
	for _, doc := range res.Docs {
		if doc["kind"] != "Role" {
			continue
		}
		rules, _ := doc["rules"].([]any)
		for _, r := range rules {
			rule, _ := r.(map[string]any)
			resources, _ := rule["resources"].([]any)
			for _, res := range resources {
				if res == "events" {
					vs, _ := rule["verbs"].([]any)
					for _, v := range vs {
						verbs = append(verbs, v.(string))
					}
				}
			}
		}
	}
	return verbs
}

// LO-116
func TestChartLetsSharkoPatchRepeatEvents(t *testing.T) {
	got := strings.Join(eventVerbs(t), ",")
	if got != "create,patch" {
		t.Errorf("the Role's verbs on events are %q; want exactly create,patch (a repeat event is a patch, and \"create\" alone is refused with \"forbidden\")", got)
	}
}

// LO-117
func TestChartRefusesAnAIProviderThatCannotWork(t *testing.T) {
	const providerMsg = "ai.provider must be one of the following"
	cases := []struct {
		name    string
		set     []string
		refused bool
		want    string // a piece of helm's message, when refused
	}{
		{"default values install", nil, false, ""},
		{"provider is not one of the five", []string{"--set", "ai.provider=nonsense"}, true, providerMsg},
		{"provider is not one of the five, AI on", []string{"--set", "ai.enabled=true", "--set", "ai.provider=chatgpt"}, true, providerMsg},
		{"AI on with no provider", []string{"--set", "ai.enabled=true"}, true, providerMsg},
		{"custom-openai with no baseURL", []string{"--set", "ai.enabled=true", "--set", "ai.provider=custom-openai"}, true, "ai.baseURL: String length must be greater than or equal to 1"},
		{"custom-openai with a baseURL installs", []string{"--set", "ai.enabled=true", "--set", "ai.provider=custom-openai", "--set", "ai.baseURL=https://gateway.example.com/api"}, false, ""},
		{"claude installs", []string{"--set", "ai.enabled=true", "--set", "ai.provider=claude"}, false, ""},
		{"openai installs", []string{"--set", "ai.enabled=true", "--set", "ai.provider=openai"}, false, ""},
		{"gemini installs", []string{"--set", "ai.enabled=true", "--set", "ai.provider=gemini"}, false, ""},
		{"ollama installs", []string{"--set", "ai.enabled=true", "--set", "ai.provider=ollama"}, false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, errText, err := runHelmTemplate(t, c.set...)
			if c.refused {
				if err == nil {
					t.Fatalf("the chart installed with %v and said nothing", c.set)
				}
				if !strings.Contains(errText, "values don't meet the specifications of the schema") {
					t.Errorf("the refusal does not come from the values schema:\n%s", errText)
				}
				if !strings.Contains(errText, c.want) {
					t.Errorf("the refusal does not say %q:\n%s", c.want, errText)
				}
				return
			}
			if err != nil {
				t.Fatalf("the chart refused a good setting %v: %v\n%s", c.set, err, errText)
			}
			if out == "" {
				t.Fatal("nothing rendered")
			}
		})
	}
}

// LO-119
func TestChartTakesCatalogAddressesFromASecretOnly(t *testing.T) {
	// Not set: the pod has no SHARKO_CATALOG_URLS at all.
	out, errText, err := runHelmTemplate(t)
	if err != nil {
		t.Fatalf("default render failed: %v\n%s", err, errText)
	}
	if strings.Contains(out, "SHARKO_CATALOG_URLS") {
		t.Error("the default render sets SHARKO_CATALOG_URLS; with no Secret named there must be no such setting")
	}

	// Set: it is a reference to the Secret, with the key given.
	out, errText, err = runHelmTemplate(t,
		"--set", "catalog.urlsSecret.name=my-catalogs",
		"--set", "catalog.urlsSecret.key=addresses")
	if err != nil {
		t.Fatalf("render with a catalog Secret failed: %v\n%s", err, errText)
	}
	wantRef := "- name: SHARKO_CATALOG_URLS\n" +
		"              valueFrom:\n" +
		"                secretKeyRef:\n" +
		"                  name: \"my-catalogs\"\n" +
		"                  key: \"addresses\""
	if !strings.Contains(out, wantRef) {
		t.Errorf("the render does not read SHARKO_CATALOG_URLS from the named Secret; want:\n%s\ngot the env block around it:\n%s", wantRef, around(out, "SHARKO_CATALOG_URLS"))
	}

	// The key defaults to "urls".
	out, _, err = runHelmTemplate(t, "--set", "catalog.urlsSecret.name=my-catalogs")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "key: \"urls\"") {
		t.Errorf("the Secret key does not default to urls:\n%s", around(out, "SHARKO_CATALOG_URLS"))
	}

	// There is no plain-value way in: a catalog address can carry a token.
	body, err := os.ReadFile(filepath.Join(repoRoot(t), "charts", "sharko", "templates", "deployment.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if i := strings.Index(string(body), "- name: SHARKO_CATALOG_URLS\n"); i < 0 {
		t.Fatal("deployment.yaml does not set SHARKO_CATALOG_URLS")
	} else if rest := string(body)[i:]; !strings.HasPrefix(rest, "- name: SHARKO_CATALOG_URLS\n              valueFrom:") {
		t.Errorf("SHARKO_CATALOG_URLS is not read through valueFrom:\n%s", rest[:200])
	}
}

// around returns the few lines near the first hit of needle, for a failure
// message that shows what was really rendered.
func around(text, needle string) string {
	i := strings.Index(text, needle)
	if i < 0 {
		return "(not rendered at all)"
	}
	start := max(0, i-80)
	end := min(len(text), i+260)
	return text[start:end]
}

// DOCS-12: chartRepos.allowPrivateNetworks is a true/false value. A word or a
// number used to install with no error while the setting stayed off.
func TestChartRefusesAChartReposSettingThatIsNotTrueOrFalse(t *testing.T) {
	const env = "SHARKO_CHART_REPOS_ALLOW_PRIVATE"
	refused := []struct{ name, setJSON string }{
		{"the word yes", `chartRepos.allowPrivateNetworks="yes"`},
		{"the number 1", `chartRepos.allowPrivateNetworks=1`},
		{"the word True", `chartRepos.allowPrivateNetworks="True"`},
		{"a quoted false", `chartRepos.allowPrivateNetworks="false"`},
	}
	for _, c := range refused {
		t.Run("refuses "+c.name, func(t *testing.T) {
			_, errText, err := runHelmTemplate(t, "--set-json", c.setJSON)
			if err == nil {
				t.Fatalf("the chart installed with %s and said nothing", c.setJSON)
			}
			if !strings.Contains(errText, "values don't meet the specifications of the schema") {
				t.Errorf("the refusal does not come from the values schema:\n%s", errText)
			}
			if !strings.Contains(errText, "chartRepos.allowPrivateNetworks: Invalid type. Expected: boolean") {
				t.Errorf("the refusal does not name the setting and say it must be true or false:\n%s", errText)
			}
		})
	}
	t.Run("true turns it on", func(t *testing.T) {
		out, errText, err := runHelmTemplate(t, "--set", "chartRepos.allowPrivateNetworks=true")
		if err != nil {
			t.Fatalf("the chart refused true: %v\n%s", err, errText)
		}
		if !strings.Contains(out, env) {
			t.Errorf("true did not turn %s on", env)
		}
	})
	t.Run("false and the default leave it off", func(t *testing.T) {
		for _, args := range [][]string{nil, {"--set", "chartRepos.allowPrivateNetworks=false"}} {
			out, errText, err := runHelmTemplate(t, args...)
			if err != nil {
				t.Fatalf("the chart refused %v: %v\n%s", args, err, errText)
			}
			if strings.Contains(out, env) {
				t.Errorf("%v turned %s on", args, env)
			}
		}
	})
}
