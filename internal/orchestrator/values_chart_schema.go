// Package orchestrator — check an upgraded values file against the new
// chart's own rules (values.schema.json) before the pull request opens.
//
// WHY (launch readiness walk R2, D2). A chart that ships values.schema.json
// makes Helm refuse every values file that breaks it. ArgoCD then shows a
// ComparisonError, nothing is synced, and the old version keeps running —
// while Sharko had already said the upgrade was done. So the all-clusters
// upgrade now checks values/global/<addon>.yaml, laid over the new chart's
// defaults the way Helm lays them, against the new chart's schema.
//
// WHAT COUNTS. Helm also lays the per-cluster values file and the catalog's
// extraHelmValues over the global file, and Sharko does not check every
// cluster's mix. So only a problem that the global file brings in counts: a
// problem the chart's defaults alone already have (a value the chart wants
// set per cluster, like a cluster name) is never the global file's fault.
// And a problem about a setting that a per-cluster file or extraHelmValues
// also sets may be fixed there. Both are named in a "not checked" warning,
// never refused.
//
// WHAT IT DOES WHEN THE CHECK FAILS: it REFUSES, and opens no pull request.
// A warning would still open a pull request that Helm cannot render; with
// auto-merge on, that is a stuck cluster with nobody asked. Refusing names
// the settings, says which file, and changes nothing; the person fixes the
// file and runs the upgrade again. The check runs only when the chart has a
// schema, and a schema Sharko cannot read (one that points at other files on
// the internet, for one) is never a reason to refuse: the upgrade goes on and
// says the file was not checked.
package orchestrator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v5"
	sigsyaml "sigs.k8s.io/yaml"
)

// ChartSchemaFn returns a chart version's values.schema.json. found is false
// (with no error) when the chart has none.
type ChartSchemaFn func(ctx context.Context, repoURL, chart, version string) (schema []byte, found bool, err error)

// SetChartSchemaFetcher wires in the values.schema.json download. Optional:
// nil means the check is skipped, the same nil-means-off rule the other
// chart lookups follow.
func (o *Orchestrator) SetChartSchemaFetcher(fn ChartSchemaFn) {
	o.chartSchemaFn = fn
}

// ErrUpgradeValuesRefusedBySchema marks an upgrade Sharko stopped because the
// new chart's values.schema.json refuses the addon's values file. The
// caller's to fix — a 422-class answer.
var ErrUpgradeValuesRefusedBySchema = errors.New("the new chart refuses the values file")

// UpgradeValuesRefusedBySchemaMessage is the sentence for
// ErrUpgradeValuesRefusedBySchema.
func UpgradeValuesRefusedBySchemaMessage(addon, version, valuesPath string, problems []string) string {
	const maxListed = 5
	listed := problems
	more := ""
	if len(problems) > maxListed {
		listed = problems[:maxListed]
		more = fmt.Sprintf(" (and %d more)", len(problems)-maxListed)
	}
	return fmt.Sprintf(
		"The %s chart %s does not accept %s, so Sharko did not open a pull request. Helm would refuse that file, ArgoCD would stop at a ComparisonError, and the old version would keep running. What the chart refuses: %s%s. Change these settings in %s, then run the upgrade again.",
		addon, version, valuesPath, strings.Join(listed, "; "), more, valuesPath)
}

// UpgradeValuesRefusedBySchemaChosenMessage is the same refusal for an
// upgrade of chosen clusters. The global file also feeds the clusters that
// stay on their current version, so the advice is to move the settings, not
// to delete them.
func UpgradeValuesRefusedBySchemaChosenMessage(addon, version, valuesPath string, problems []string) string {
	const maxListed = 5
	listed := problems
	more := ""
	if len(problems) > maxListed {
		listed = problems[:maxListed]
		more = fmt.Sprintf(" (and %d more)", len(problems)-maxListed)
	}
	return fmt.Sprintf(
		"The %s chart %s does not accept %s, so Sharko did not open a pull request. Helm would refuse that file, ArgoCD would stop at a ComparisonError, and the old version would keep running. What the chart refuses: %s%s. That file is shared by every cluster, including the ones that stay on their current version. Move these settings into the own values file of each cluster that stays behind (values/clusters/<cluster>/%s.yaml), remove them from %s, then run the upgrade again.",
		addon, version, valuesPath, strings.Join(listed, "; "), more, addon, valuesPath)
}

// ValuesSchemaNotCheckedWarning is said when the new chart has a
// values.schema.json that Sharko could not download or read.
func ValuesSchemaNotCheckedWarning(addon, version, valuesPath string) string {
	return fmt.Sprintf(
		"Sharko could not read the settings rules (values.schema.json) of the %s chart %s, so it did not check %s against them. If ArgoCD shows a ComparisonError after the merge, the file has a setting that chart does not accept.",
		addon, version, valuesPath)
}

// ValuesSchemaSettingsNotCheckedWarning names the settings Sharko did not
// hold against the new chart's values.schema.json, and says why.
func ValuesSchemaSettingsNotCheckedWarning(addon, version, valuesPath string, problems []string, reason string) string {
	const maxListed = 5
	listed := problems
	more := ""
	if len(problems) > maxListed {
		listed = problems[:maxListed]
		more = fmt.Sprintf(" (and %d more)", len(problems)-maxListed)
	}
	return fmt.Sprintf(
		"Sharko did not check these settings against the rules (values.schema.json) of the %s chart %s: %s%s. The reason: %s. If ArgoCD shows a ComparisonError after the merge, look at these settings first, in %s and in the per-cluster values files.",
		addon, version, strings.Join(listed, "; "), more, reason, valuesPath)
}

// SchemaNotCheckedReasonChartDefaults is the reason when the chart's own
// defaults already break the rule: the chart expects the value from a file
// laid over its defaults.
const SchemaNotCheckedReasonChartDefaults = "the chart's own defaults do not pass these rules either, so the chart expects these values from another file, most often a per-cluster values file"

// SchemaNotCheckedReasonLaterFiles is the reason when a file Helm lays over
// the global values file sets the same settings.
func SchemaNotCheckedReasonLaterFiles(sources []string) string {
	return fmt.Sprintf("Helm lays %s over this file, and that sets them too", listSettings(sources))
}

// SchemaNotCheckedReasonLaterFilesUnread is the reason when Sharko could not
// read the files Helm lays over the global values file.
const SchemaNotCheckedReasonLaterFilesUnread = "Sharko could not read the per-cluster values files, which Helm lays over this file and which may set them"

// chartSchemaResourceURL is the name the schema is compiled under. Nothing
// is ever fetched from it.
const chartSchemaResourceURL = "https://values-schema.sharko.invalid/values.schema.json"

// errRemoteSchemaRef is what a schema pointing at another file gets: Sharko
// never fetches it.
var errRemoteSchemaRef = errors.New("values.schema.json points at another file, which Sharko does not download")

// schemaProblem is one thing the chart's values.schema.json refuses.
type schemaProblem struct {
	// text is the sentence shown to the person: "<setting>: <what is wrong>".
	text string
	// paths are the settings the problem is about, as key lists. For a
	// missing or not-allowed setting it is that setting itself, not the
	// block that holds it, so a later values file that sets exactly that
	// setting can be matched.
	paths [][]string
}

// schemaCheck is what checkValuesAgainstChartSchema found.
type schemaCheck struct {
	// fromFile are the problems the values file brings in: the chart's
	// defaults laid under the file have them, the chart's defaults alone
	// do not.
	fromFile []schemaProblem
	// fromDefaults are the problems the chart's own defaults already
	// have. The chart expects those values from another file (a
	// per-cluster values file, most often), so they are never a reason to
	// refuse: Sharko cannot see them all.
	fromDefaults []schemaProblem
}

func problemTexts(ps []schemaProblem) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.text)
	}
	return out
}

// checkValuesAgainstChartSchema lays file over the chart's defaults the way
// Helm does and checks the result against schema. It also checks the
// chart's defaults alone, and only the problems the file brings in count as
// the file's (schemaCheck.fromFile). err is set when the check could not be
// done (a schema that does not compile, a file that does not parse); that
// is never a refusal.
//
// Both files are read with sigs.k8s.io/yaml, the reader Helm uses. It reads
// YAML 1.1, where yes, no, on and off are booleans. gopkg.in/yaml.v3 reads
// YAML 1.2, where they are strings, and that refused files Helm accepts.
func checkValuesAgainstChartSchema(schema, defaults, file []byte) (schemaCheck, error) {
	c := jsonschema.NewCompiler()
	// Helm's default when a schema does not name its draft.
	c.Draft = jsonschema.Draft7
	c.LoadURL = func(string) (io.ReadCloser, error) { return nil, errRemoteSchemaRef }
	if err := c.AddResource(chartSchemaResourceURL, bytes.NewReader(schema)); err != nil {
		return schemaCheck{}, fmt.Errorf("reading values.schema.json: %w", err)
	}
	compiled, err := c.Compile(chartSchemaResourceURL)
	if err != nil {
		return schemaCheck{}, fmt.Errorf("compiling values.schema.json: %w", err)
	}

	base, err := readHelmValues(defaults)
	if err != nil {
		return schemaCheck{}, fmt.Errorf("reading the chart's values.yaml: %w", err)
	}
	over, err := readHelmValues(file)
	if err != nil {
		return schemaCheck{}, fmt.Errorf("reading the values file: %w", err)
	}

	onlyDefaults, err := validateHelmValues(compiled, coalesceHelmValues(base, map[string]interface{}{}))
	if err != nil {
		return schemaCheck{}, err
	}
	// coalesceHelmValues does not change its arguments, so base can be
	// used twice.
	merged, err := validateHelmValues(compiled, coalesceHelmValues(base, over))
	if err != nil {
		return schemaCheck{}, err
	}
	inDefaults := make(map[string]bool, len(onlyDefaults))
	for _, p := range onlyDefaults {
		inDefaults[p.text] = true
	}
	var out schemaCheck
	for _, p := range merged {
		if inDefaults[p.text] {
			out.fromDefaults = append(out.fromDefaults, p)
			continue
		}
		out.fromFile = append(out.fromFile, p)
	}
	return out, nil
}

// readHelmValues reads a values file the way Helm does (sigs.k8s.io/yaml),
// with numbers kept as written. A file that is not a map is an empty one.
func readHelmValues(data []byte) (map[string]interface{}, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]interface{}{}, nil
	}
	raw, err := sigsyaml.YAMLToJSON(data)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return toStringMap(v), nil
}

// validateHelmValues checks values against compiled and returns every
// problem, sorted by its text.
func validateHelmValues(compiled *jsonschema.Schema, values map[string]interface{}) ([]schemaProblem, error) {
	// The validator wants what encoding/json hands back.
	raw, err := json.Marshal(values)
	if err != nil {
		return nil, fmt.Errorf("converting the values: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc interface{}
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("converting the values: %w", err)
	}

	verr := compiled.Validate(doc)
	if verr == nil {
		return nil, nil
	}
	var ve *jsonschema.ValidationError
	if !errors.As(verr, &ve) {
		return nil, fmt.Errorf("checking the values: %w", verr)
	}
	var problems []schemaProblem
	seen := map[string]bool{}
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			loc := jsonPointerKeys(e.InstanceLocation)
			msg := e.Message
			if len(loc) > 0 {
				msg = strings.Join(loc, ".") + ": " + msg
			}
			if seen[msg] {
				return
			}
			seen[msg] = true
			problems = append(problems, schemaProblem{text: msg, paths: problemPaths(loc, e)})
			return
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(ve)
	sort.Slice(problems, func(i, j int) bool { return problems[i].text < problems[j].text })
	if len(problems) == 0 {
		problems = []schemaProblem{{text: ve.Error(), paths: [][]string{{}}}}
	}
	return problems, nil
}

// jsonPointerKeys turns "/a/b~1c" into ["a", "b/c"].
func jsonPointerKeys(ptr string) []string {
	ptr = strings.TrimPrefix(ptr, "/")
	if ptr == "" {
		return nil
	}
	parts := strings.Split(ptr, "/")
	for i, p := range parts {
		parts[i] = strings.ReplaceAll(strings.ReplaceAll(p, "~1", "/"), "~0", "~")
	}
	return parts
}

// quotedNameRe finds the 'name' parts of a jsonschema message.
var quotedNameRe = regexp.MustCompile(`'((?:[^'\\]|\\.)*)'`)

// problemPaths is the settings a problem is about. A missing setting
// ("required") and a setting that is not allowed ("additionalProperties")
// are named in the message; the location is the block that holds them.
func problemPaths(loc []string, e *jsonschema.ValidationError) [][]string {
	kw := e.KeywordLocation
	if i := strings.LastIndex(kw, "/"); i >= 0 {
		kw = kw[i+1:]
	}
	if kw == "required" || kw == "additionalProperties" {
		var out [][]string
		for _, m := range quotedNameRe.FindAllStringSubmatch(e.Message, -1) {
			name := strings.ReplaceAll(m[1], `\'`, `'`)
			out = append(out, append(append([]string{}, loc...), name))
		}
		if len(out) > 0 {
			return out
		}
	}
	return [][]string{append([]string{}, loc...)}
}

// coalesceHelmValues lays user over defaults the way Helm does
// (pkg/chart/common/util/coalesce.go): maps merge key by key, anything else
// in user wins, a null in user removes a key the defaults have, and a value
// that is not a map never replaces a map in the defaults (Helm warns and
// keeps the map). Neither argument is changed.
func coalesceHelmValues(defaults, user map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(defaults)+len(user))
	for k, v := range defaults {
		out[k] = v
	}
	for k, v := range user {
		dv, inDefaults := out[k]
		if v == nil {
			if inDefaults {
				delete(out, k)
			} else {
				// Helm keeps a null the chart has no default for.
				out[k] = nil
			}
			continue
		}
		um, uIsMap := v.(map[string]interface{})
		dm, dIsMap := dv.(map[string]interface{})
		switch {
		case uIsMap && dIsMap:
			out[k] = coalesceHelmValues(dm, um)
		case dIsMap:
			// Helm: "cannot overwrite table with non table".
		default:
			out[k] = v
		}
	}
	return out
}

// toStringMap turns a decoded YAML value into maps with string keys all the
// way down, so encoding/json can write it. A document that is not a map is
// an empty one.
func toStringMap(v interface{}) map[string]interface{} {
	m, ok := stringKeys(v).(map[string]interface{})
	if !ok {
		return map[string]interface{}{}
	}
	return m
}

func stringKeys(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(t))
		for k, x := range t {
			out[k] = stringKeys(x)
		}
		return out
	case map[interface{}]interface{}:
		out := make(map[string]interface{}, len(t))
		for k, x := range t {
			out[fmt.Sprint(k)] = stringKeys(x)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, x := range t {
			out[i] = stringKeys(x)
		}
		return out
	}
	return v
}
