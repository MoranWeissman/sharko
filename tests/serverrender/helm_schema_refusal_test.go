package serverrender

// helm_schema_refusal_test.go — read a values.schema.json refusal the same
// way whether Helm 3 or Helm 4 wrote it.
//
// Users install the chart with either version, and the two word the same
// refusal differently:
//
//	Helm 3: - ai.provider: ai.provider must be one of the following: "", "ollama", ...
//	Helm 4: - at '/ai/provider': value must be one of '', 'ollama', ...
//
//	Helm 3: - chartRepos.allowPrivateNetworks: Invalid type. Expected: boolean, given: string
//	Helm 4: - at '/chartRepos/allowPrivateNetworks': got string, want boolean
//
//	Helm 3: - ai.baseURL: String length must be greater than or equal to 1
//	Helm 4:   - at '/ai/baseURL': minLength: got 0, want 1
//
// A test that pins one wording fails on the other (CI installs Helm
// "latest", which is Helm 4). checkSchemaRefusal reads both, but stays
// strict about what matters: the refusal comes from the values schema, it is
// about the setting the test changed, it says the right thing about it, and
// it does not also refuse some other setting or for some other reason.

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// schemaRefusalHeader is the first line of a values schema refusal. Helm 3
// and Helm 4 both write it word for word.
const schemaRefusalHeader = "values don't meet the specifications of the schema"

// refusalMeaning is what a refusal must say about the setting.
type refusalMeaning struct {
	kind   string   // "enum", "boolean" or "minLength"
	values []string // enum: the allowed values the refusal must list
	n      int      // minLength: the shortest length allowed
}

func (m refusalMeaning) String() string {
	switch m.kind {
	case "enum":
		return fmt.Sprintf("it must be one of %q", m.values)
	case "boolean":
		return "it must be true or false"
	case "minLength":
		return fmt.Sprintf("it must be at least %d characters long", m.n)
	}
	return "(no meaning set)"
}

func listsExactly(values ...string) refusalMeaning {
	return refusalMeaning{kind: "enum", values: values}
}

func wantsABoolean() refusalMeaning { return refusalMeaning{kind: "boolean"} }

func wantsAtLeastChars(n int) refusalMeaning { return refusalMeaning{kind: "minLength", n: n} }

// schemaProblem is one "- <setting>: <message>" line of a refusal.
type schemaProblem struct {
	setting string // always in dotted form, e.g. "ai.provider"
	message string
}

var (
	// Helm 4: "- at '/ai/provider': value must be one of ..." (nested lines
	// are indented).
	helm4Problem = regexp.MustCompile(`^\s*- at '([^']*)': (.*)$`)
	// Helm 3: "- ai.provider: ai.provider must be one of ...".
	helm3Problem = regexp.MustCompile(`^\s*- ([^\s:]+): (.*)$`)

	quotedValue = regexp.MustCompile(`"([^"]*)"|'([^']*)'`)
	// The two below are not named want...: bf13_expectations_test.go reads
	// every want/expect assignment as an expectation and checks where it
	// came from.
	//
	// Helm 3 "Expected: boolean, given: string"; Helm 4 "got string, want boolean".
	booleanRefusal = regexp.MustCompile(`^(Invalid type\. Expected: boolean, given: \w+|got \w+, want boolean)$`)
	// Helm 3 "String length must be greater than or equal to 1"; Helm 4 "minLength: got 0, want 1".
	minLengthRefusal = regexp.MustCompile(`^(?:String length must be greater than or equal to|minLength: got \d+, want) (\d+)$`)
	// The lines that only say a combined rule failed (the real reason is on
	// its own line). Helm 3: `Must validate "then" as "if" was valid`,
	// `Must validate all the schemas (allOf)`. Helm 4: `'allOf' failed`.
	combinedRuleFailed = regexp.MustCompile(`^(Must validate "then" as "if" was valid|Must validate all the schemas \(allOf\)|'allOf' failed)$`)
)

// pointerToDotted turns Helm 4's "/ai/provider" into "ai.provider".
func pointerToDotted(pointer string) string {
	if pointer == "" {
		return "(root)"
	}
	parts := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
	for i, p := range parts {
		parts[i] = strings.NewReplacer("~1", "/", "~0", "~").Replace(p)
	}
	return strings.Join(parts, ".")
}

// parseSchemaProblems reads every problem line of a refusal, in either
// Helm's wording.
func parseSchemaProblems(errText string) []schemaProblem {
	var out []schemaProblem
	for line := range strings.SplitSeq(errText, "\n") {
		line = strings.TrimRight(line, " \r")
		if m := helm4Problem.FindStringSubmatch(line); m != nil {
			out = append(out, schemaProblem{setting: pointerToDotted(m[1]), message: m[2]})
			continue
		}
		if m := helm3Problem.FindStringSubmatch(line); m != nil {
			out = append(out, schemaProblem{setting: m[1], message: m[2]})
		}
	}
	return out
}

// enumValues returns the allowed values a "must be one of" message lists,
// and false when the message is not that kind of refusal.
func enumValues(message string) ([]string, bool) {
	_, rest, ok := strings.Cut(message, "must be one of ")
	if !ok {
		return nil, false
	}
	rest = strings.TrimPrefix(rest, "the following: ")
	var values []string
	for _, m := range quotedValue.FindAllStringSubmatch(rest, -1) {
		if strings.HasPrefix(m[0], `"`) {
			values = append(values, m[1])
		} else {
			values = append(values, m[2])
		}
	}
	return values, len(values) > 0
}

// says reports whether one message about the setting says the meaning:
// exact is the full match (for an enum, exactly the wanted values), kindOK is
// a refusal of the same kind (for an enum, a shorter list taken from the
// wanted values, which Helm adds when a narrower rule also failed).
func (m refusalMeaning) says(message string) (exact, kindOK bool) {
	switch m.kind {
	case "enum":
		got, ok := enumValues(message)
		if !ok {
			return false, false
		}
		for _, v := range got {
			if !slices.Contains(m.values, v) {
				return false, false
			}
		}
		a, b := slices.Clone(got), slices.Clone(m.values)
		slices.Sort(a)
		slices.Sort(b)
		return slices.Equal(a, b), true
	case "boolean":
		ok := booleanRefusal.MatchString(message)
		return ok, ok
	case "minLength":
		g := minLengthRefusal.FindStringSubmatch(message)
		if g == nil {
			return false, false
		}
		n, _ := strconv.Atoi(g[1])
		return n == m.n, n == m.n
	}
	return false, false
}

// isAbove reports whether parent is the setting itself or a setting that
// holds it ("ai" holds "ai.provider"; "(root)" holds everything).
func isAbove(parent, setting string) bool {
	return parent == "(root)" || strings.HasPrefix(setting, parent+".")
}

// checkSchemaRefusal returns nil when errText is a values schema refusal
// about setting that says meaning, in Helm 3's or Helm 4's wording. Any line
// that is about another setting, or about this setting for another reason,
// makes it fail.
func checkSchemaRefusal(errText, setting string, meaning refusalMeaning) error {
	if !strings.Contains(errText, schemaRefusalHeader) {
		return fmt.Errorf("the refusal does not come from the values schema (no %q)", schemaRefusalHeader)
	}
	problems := parseSchemaProblems(errText)
	if len(problems) == 0 {
		return fmt.Errorf("the refusal lists no setting at all, in Helm 3 or Helm 4 form")
	}
	found := false
	for _, p := range problems {
		switch {
		case p.setting == setting:
			exact, kindOK := meaning.says(p.message)
			if !kindOK {
				return fmt.Errorf("the refusal is about %s, but not because %s: %q", setting, meaning, p.message)
			}
			found = found || exact
		case isAbove(p.setting, setting) && combinedRuleFailed.MatchString(p.message):
			// Only says a combined rule on a setting above failed; the
			// reason is on its own line.
		default:
			return fmt.Errorf("the refusal is also about something else (%s: %q); it should be about %s only", p.setting, p.message, setting)
		}
	}
	if !found {
		return fmt.Errorf("the refusal does not name %s (as %s or %s) and say %s",
			setting, setting, "/"+strings.ReplaceAll(setting, ".", "/"), meaning)
	}
	return nil
}

// These are the real refusals of both Helm versions (Helm v3.16.4 and Helm
// v4.3.2, captured from `helm template` of this chart). CI runs only one
// Helm, so this test is what proves the reader understands the other one.
const (
	h3Nonsense = `Error: values don't meet the specifications of the schema(s) in the following chart(s):
sharko:
- ai.provider: ai.provider must be one of the following: "", "ollama", "claude", "openai", "gemini", "custom-openai"
`
	h4Nonsense = `Error: values don't meet the specifications of the schema(s) in the following chart(s):
sharko:
- at '/ai/provider': value must be one of '', 'ollama', 'claude', 'openai', 'gemini', 'custom-openai'
`
	h3Chatgpt = `Error: values don't meet the specifications of the schema(s) in the following chart(s):
sharko:
- ai: Must validate "then" as "if" was valid
- ai.provider: ai.provider must be one of the following: "ollama", "claude", "openai", "gemini", "custom-openai"
- ai: Must validate all the schemas (allOf)
- ai.provider: ai.provider must be one of the following: "", "ollama", "claude", "openai", "gemini", "custom-openai"
`
	h4Chatgpt = `Error: values don't meet the specifications of the schema(s) in the following chart(s):
sharko:
- at '/ai/provider': value must be one of '', 'ollama', 'claude', 'openai', 'gemini', 'custom-openai'
- at '/ai': 'allOf' failed
  - at '/ai/provider': value must be one of 'ollama', 'claude', 'openai', 'gemini', 'custom-openai'
`
	h3NoProvider = `Error: values don't meet the specifications of the schema(s) in the following chart(s):
sharko:
- ai: Must validate "then" as "if" was valid
- ai.provider: ai.provider must be one of the following: "ollama", "claude", "openai", "gemini", "custom-openai"
- ai: Must validate all the schemas (allOf)
`
	h4NoProvider = `Error: values don't meet the specifications of the schema(s) in the following chart(s):
sharko:
- at '/ai': 'allOf' failed
  - at '/ai/provider': value must be one of 'ollama', 'claude', 'openai', 'gemini', 'custom-openai'
`
	h3NoBaseURL = `Error: values don't meet the specifications of the schema(s) in the following chart(s):
sharko:
- ai: Must validate "then" as "if" was valid
- ai.baseURL: String length must be greater than or equal to 1
- ai: Must validate all the schemas (allOf)
`
	h4NoBaseURL = `Error: values don't meet the specifications of the schema(s) in the following chart(s):
sharko:
- at '/ai': 'allOf' failed
  - at '/ai/baseURL': minLength: got 0, want 1
`
	h3Yes = `Error: values don't meet the specifications of the schema(s) in the following chart(s):
sharko:
- chartRepos.allowPrivateNetworks: Invalid type. Expected: boolean, given: string
`
	h4Yes = `Error: values don't meet the specifications of the schema(s) in the following chart(s):
sharko:
- at '/chartRepos/allowPrivateNetworks': got string, want boolean
`
	h3One = `Error: values don't meet the specifications of the schema(s) in the following chart(s):
sharko:
- chartRepos.allowPrivateNetworks: Invalid type. Expected: boolean, given: integer
`
	h4One = `Error: values don't meet the specifications of the schema(s) in the following chart(s):
sharko:
- at '/chartRepos/allowPrivateNetworks': got number, want boolean
`
)

func TestSchemaRefusalReaderKnowsHelm3AndHelm4(t *testing.T) {
	anyProvider := listsExactly("", "ollama", "claude", "openai", "gemini", "custom-openai")
	aRealProvider := listsExactly("ollama", "claude", "openai", "gemini", "custom-openai")
	const apn = "chartRepos.allowPrivateNetworks"

	accepted := []struct {
		name, text, setting string
		meaning             refusalMeaning
	}{
		{"helm 3 wrong provider", h3Nonsense, "ai.provider", anyProvider},
		{"helm 4 wrong provider", h4Nonsense, "ai.provider", anyProvider},
		{"helm 3 wrong provider, AI on", h3Chatgpt, "ai.provider", anyProvider},
		{"helm 4 wrong provider, AI on", h4Chatgpt, "ai.provider", anyProvider},
		{"helm 3 AI on with no provider", h3NoProvider, "ai.provider", aRealProvider},
		{"helm 4 AI on with no provider", h4NoProvider, "ai.provider", aRealProvider},
		{"helm 3 no baseURL", h3NoBaseURL, "ai.baseURL", wantsAtLeastChars(1)},
		{"helm 4 no baseURL", h4NoBaseURL, "ai.baseURL", wantsAtLeastChars(1)},
		{"helm 3 the word yes", h3Yes, apn, wantsABoolean()},
		{"helm 4 the word yes", h4Yes, apn, wantsABoolean()},
		{"helm 3 the number 1", h3One, apn, wantsABoolean()},
		{"helm 4 the number 1", h4One, apn, wantsABoolean()},
	}
	for _, c := range accepted {
		t.Run("reads "+c.name, func(t *testing.T) {
			if err := checkSchemaRefusal(c.text, c.setting, c.meaning); err != nil {
				t.Errorf("a real refusal was not understood: %v\n%s", err, c.text)
			}
		})
	}

	refused := []struct {
		name, text, setting string
		meaning             refusalMeaning
	}{
		{"helm 3: a different setting", h3Yes, "ai.provider", anyProvider},
		{"helm 4: a different setting", h4Yes, "ai.provider", anyProvider},
		{"helm 3: the right setting, a different reason", h3Nonsense, "ai.provider", wantsABoolean()},
		{"helm 4: the right setting, a different reason", h4Nonsense, "ai.provider", wantsABoolean()},
		{"helm 3: the wrong list of providers", h3NoProvider, "ai.provider", anyProvider},
		{"helm 4: the wrong list of providers", h4NoProvider, "ai.provider", anyProvider},
		{"helm 3: a different minimum length", h3NoBaseURL, "ai.baseURL", wantsAtLeastChars(2)},
		{"helm 4: a different minimum length", h4NoBaseURL, "ai.baseURL", wantsAtLeastChars(2)},
		{"helm 3: another setting refused too", h3Yes + "- ai.provider: ai.provider must be one of the following: \"\"\n", apn, wantsABoolean()},
		{"helm 4: another setting refused too", h4Yes + "- at '/ai/provider': value must be one of ''\n", apn, wantsABoolean()},
		{"helm 4: a combined rule failed on a setting that does not hold it", "Error: values don't meet the specifications of the schema(s) in the following chart(s):\nsharko:\n- at '/chartRepos': 'allOf' failed\n  - at '/ai/baseURL': minLength: got 0, want 1\n", "ai.baseURL", wantsAtLeastChars(1)},
		{"not a schema refusal", "Error: execution error at (sharko/templates/deployment.yaml:1:1): ai.provider must be one of the following: \"\"\n", "ai.provider", listsExactly("")},
		{"no problem lines", "Error: values don't meet the specifications of the schema(s) in the following chart(s):\nsharko:\n", apn, wantsABoolean()},
	}
	for _, c := range refused {
		t.Run("does not accept "+c.name, func(t *testing.T) {
			if err := checkSchemaRefusal(c.text, c.setting, c.meaning); err == nil {
				t.Errorf("accepted a refusal it should not have:\n%s", c.text)
			}
		})
	}
}
