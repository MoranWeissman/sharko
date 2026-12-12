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
	"sort"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v5"
	"gopkg.in/yaml.v3"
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

// ValuesSchemaNotCheckedWarning is said when the new chart has a
// values.schema.json that Sharko could not download or read.
func ValuesSchemaNotCheckedWarning(addon, version, valuesPath string) string {
	return fmt.Sprintf(
		"Sharko could not read the settings rules (values.schema.json) of the %s chart %s, so it did not check %s against them. If ArgoCD shows a ComparisonError after the merge, the file has a setting that chart does not accept.",
		addon, version, valuesPath)
}

// chartSchemaResourceURL is the name the schema is compiled under. Nothing
// is ever fetched from it.
const chartSchemaResourceURL = "https://values-schema.sharko.invalid/values.schema.json"

// errRemoteSchemaRef is what a schema pointing at another file gets: Sharko
// never fetches it.
var errRemoteSchemaRef = errors.New("values.schema.json points at another file, which Sharko does not download")

// checkValuesAgainstChartSchema lays file over the chart's defaults the way
// Helm does and checks the result against schema. problems is empty when
// the values pass. err is set when the check could not be done (a schema
// that does not compile, a file that does not parse); that is never a
// refusal.
func checkValuesAgainstChartSchema(schema, defaults, file []byte) (problems []string, err error) {
	c := jsonschema.NewCompiler()
	// Helm's default when a schema does not name its draft.
	c.Draft = jsonschema.Draft7
	c.LoadURL = func(string) (io.ReadCloser, error) { return nil, errRemoteSchemaRef }
	if err := c.AddResource(chartSchemaResourceURL, bytes.NewReader(schema)); err != nil {
		return nil, fmt.Errorf("reading values.schema.json: %w", err)
	}
	compiled, err := c.Compile(chartSchemaResourceURL)
	if err != nil {
		return nil, fmt.Errorf("compiling values.schema.json: %w", err)
	}

	var base, over interface{}
	if err := yaml.Unmarshal(defaults, &base); err != nil {
		return nil, fmt.Errorf("reading the chart's values.yaml: %w", err)
	}
	if err := yaml.Unmarshal(file, &over); err != nil {
		return nil, fmt.Errorf("reading the values file: %w", err)
	}
	merged := coalesceHelmValues(toStringMap(base), toStringMap(over))

	// The validator wants what encoding/json hands back.
	raw, err := json.Marshal(merged)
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
	seen := map[string]bool{}
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			loc := strings.ReplaceAll(strings.TrimPrefix(e.InstanceLocation, "/"), "/", ".")
			msg := e.Message
			if loc != "" {
				msg = loc + ": " + msg
			}
			if !seen[msg] {
				seen[msg] = true
				problems = append(problems, msg)
			}
			return
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(ve)
	sort.Strings(problems)
	if len(problems) == 0 {
		problems = []string{ve.Error()}
	}
	return problems, nil
}

// coalesceHelmValues lays user over defaults the way Helm does: maps merge
// key by key, anything else in user wins, and a null in user removes the key.
func coalesceHelmValues(defaults, user map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(defaults)+len(user))
	for k, v := range defaults {
		out[k] = v
	}
	for k, v := range user {
		if v == nil {
			delete(out, k)
			continue
		}
		um, uIsMap := v.(map[string]interface{})
		dm, dIsMap := out[k].(map[string]interface{})
		if uIsMap && dIsMap {
			out[k] = coalesceHelmValues(dm, um)
			continue
		}
		out[k] = v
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
