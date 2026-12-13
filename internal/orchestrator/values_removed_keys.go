// Package orchestrator — drop the settings a new chart version no longer has.
//
// WHY THIS FILE EXISTS (launch readiness walk R2, D2). cert-manager was added
// from the Marketplace at v1.20.5, so values/global/cert-manager.yaml was
// written as a copy of that chart's values.yaml. `sharko upgrade-addon
// cert-manager --version 1.21.3` then changed only the header line of that
// file. Chart 1.21 no longer has prometheus.servicemonitor.targetPort,
// prometheus.servicemonitor.path and prometheus.podmonitor.path, and its
// values.schema.json refuses any setting it does not know. Helm refused the
// file, ArgoCD stopped at a ComparisonError, the old pods kept running, and
// the CLI said "done" with no warning.
//
// The cause: values_follow_defaults.go only looks at settings BOTH charts
// have (walkStaleDefaults skips a key the new chart does not have). A
// setting the new chart removed was never looked at, so it stayed.
//
// THE RULE, for a file Sharko generated:
//
//	setting the new chart removed, file value == old default -> removed from the file
//	setting the new chart removed, file value != old default -> kept, and named in a warning
//
// A setting that is still the old chart's default was never changed by a
// person — it is Sharko's own copy, so it goes, exactly like a fresh add of
// the new version would not have it. A setting a person changed is never
// removed without asking: the upgrade names it in a warning and in the pull
// request, and the person decides.
//
// HOW IT EDITS. Whole lines, in place: the key's line, the lines of its value,
// and the comment lines right above it at the same indent (the chart's own
// description of that setting). Everything else stays byte for byte. When
// removing a setting would leave its parent with no settings at all, the
// parent goes too, so the file never says `parent:` (null), which Helm reads
// as "delete the chart's defaults here".
//
// IT CHECKS ITS OWN WORK, the same way followChartDefaults does: the edited
// file is parsed again and must equal "the original, with exactly these
// settings removed". If not, nothing is removed and every setting is reported
// instead.
package orchestrator

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"strings"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/models"
	"gopkg.in/yaml.v3"
)

// removedSetting is one setting in the values file that the new chart
// version no longer has.
type removedSetting struct {
	path []string
	key  *yaml.Node
	val  *yaml.Node
	// unchanged is true when the file still holds the OLD chart's default
	// for it: nobody changed it.
	unchanged bool
}

// RemovedSettingsResult is what dropRemovedChartSettings hands back.
type RemovedSettingsResult struct {
	// File is the edited file. Equal to the input when nothing was removed.
	File []byte
	// Dropped lists the settings removed from the file, sorted.
	Dropped []string
	// Changed lists the settings a person changed that the new chart no
	// longer has. They are kept in the file. Sorted.
	Changed []string
	// NotDropped lists settings nobody changed that the new chart no longer
	// has, but that could not be removed safely one line at a time (a flow
	// style `{...}` block, for one). They are kept in the file. Sorted.
	NotDropped []string
}

// findRemovedSettings walks the file next to the two charts' defaults and
// returns every setting in the file that the old chart had and the new chart
// does not.
func findRemovedSettings(file, oldDefaults, newDefaults []byte) []removedSetting {
	return findRemovedSettingsIn(yamlDocRoot(file), oldDefaults, newDefaults)
}

// findRemovedSettingsIn is findRemovedSettings on an already parsed file, so
// the nodes it hands back are the caller's own.
func findRemovedSettingsIn(fileRoot *yaml.Node, oldDefaults, newDefaults []byte) []removedSetting {
	oldRoot := yamlDocRoot(oldDefaults)
	newRoot := yamlDocRoot(newDefaults)
	if fileRoot == nil || oldRoot == nil || newRoot == nil {
		return nil
	}
	var out []removedSetting
	walkRemovedSettings(nil, fileRoot, oldRoot, newRoot, false, &out)
	return out
}

// walkRemovedSettings looks at one mapping of the file. newMap is nil when
// the new chart does not have this mapping at all (inRemoved is then true).
func walkRemovedSettings(path []string, fileMap, oldMap, newMap *yaml.Node, inRemoved bool, out *[]removedSetting) {
	if fileMap == nil || fileMap.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(fileMap.Content); i += 2 {
		keyNode := fileMap.Content[i]
		valNode := fileMap.Content[i+1]
		key := keyNode.Value
		next := append(append([]string{}, path...), key)

		oldChild := mappingChild(oldMap, key)
		if oldChild == nil {
			// Not in the old chart: a person added it. Inside a block the
			// new chart removed, that is a person's setting the new chart
			// does not have. Anywhere else it is not this pass's business
			// (a free-form map such as podLabels holds such keys).
			if inRemoved {
				*out = append(*out, removedSetting{path: next, key: keyNode, val: valNode})
			}
			continue
		}
		if !inRemoved {
			if newChild := mappingChild(newMap, key); newChild != nil {
				if valNode.Kind == yaml.MappingNode && oldChild.Kind == yaml.MappingNode && newChild.Kind == yaml.MappingNode {
					walkRemovedSettings(next, valNode, oldChild, newChild, false, out)
				}
				continue
			}
		}
		// The new chart does not have this setting.
		if yamlNodesEqual(valNode, oldChild) {
			*out = append(*out, removedSetting{path: next, key: keyNode, val: valNode, unchanged: true})
			continue
		}
		if valNode.Kind == yaml.MappingNode && oldChild.Kind == yaml.MappingNode {
			// Part of it was changed: look inside, so the parts nobody
			// changed still go and only the changed ones are named.
			walkRemovedSettings(next, valNode, oldChild, nil, true, out)
			continue
		}
		*out = append(*out, removedSetting{path: next, key: keyNode, val: valNode})
	}
}

// mappingOwner records where a mapping value sits in the file: its key, the
// mapping that holds it, and its path.
type mappingOwner struct {
	key    *yaml.Node
	parent *yaml.Node
	path   []string
}

func indexMappingOwners(path []string, m *yaml.Node, idx map[*yaml.Node]mappingOwner) {
	if m == nil || m.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		v := m.Content[i+1]
		if v.Kind == yaml.MappingNode {
			next := append(append([]string{}, path...), m.Content[i].Value)
			idx[v] = mappingOwner{key: m.Content[i], parent: m, path: next}
			indexMappingOwners(next, v, idx)
		}
	}
}

// dropRemovedChartSettings applies THE RULE at the top of this file.
func dropRemovedChartSettings(file, oldDefaults, newDefaults []byte) RemovedSettingsResult {
	res := RemovedSettingsResult{File: file}
	root := yamlDocRoot(file)
	found := findRemovedSettingsIn(root, oldDefaults, newDefaults)
	if len(found) == 0 {
		return res
	}

	// What to remove, keyed by the key node. A mapping left with no
	// settings at all is removed as a whole instead (see the file comment).
	type removal struct {
		path []string
		key  *yaml.Node
		val  *yaml.Node
	}
	removals := map[*yaml.Node]removal{}
	for _, f := range found {
		if f.unchanged {
			removals[f.key] = removal{path: f.path, key: f.key, val: f.val}
		} else {
			res.Changed = append(res.Changed, strings.Join(f.path, "."))
		}
	}
	if len(removals) == 0 {
		sort.Strings(res.Changed)
		return res
	}

	owners := map[*yaml.Node]mappingOwner{}
	indexMappingOwners(nil, root, owners)
	for {
		grew := false
		for m, owner := range owners {
			if _, already := removals[owner.key]; already || len(m.Content) == 0 {
				continue
			}
			all := true
			for i := 0; i < len(m.Content); i += 2 {
				if _, ok := removals[m.Content[i]]; !ok {
					all = false
					break
				}
			}
			if !all {
				continue
			}
			for i := 0; i < len(m.Content); i += 2 {
				delete(removals, m.Content[i])
			}
			removals[owner.key] = removal{path: owner.path, key: owner.key, val: m}
			grew = true
		}
		if !grew {
			break
		}
	}

	lines := strings.Split(string(file), "\n")
	drop := make([]bool, len(lines))
	var dropped, notDropped []removal
	for _, r := range removals {
		start, end, ok := settingLineRange(lines, r.key, r.val)
		if !ok || parentIsFlow(root, owners, r.key) {
			notDropped = append(notDropped, r)
			continue
		}
		for i := start; i < end; i++ {
			drop[i] = true
		}
		dropped = append(dropped, r)
	}

	if len(dropped) > 0 {
		edited := []byte(strings.Join(keepLines(lines, drop), "\n"))
		paths := make([][]string, 0, len(dropped))
		for _, r := range dropped {
			paths = append(paths, r.path)
		}
		if removedSettingsEditIsExact(file, edited, paths) {
			res.File = edited
		} else {
			notDropped = append(notDropped, dropped...)
			dropped = nil
		}
	}

	for _, r := range dropped {
		res.Dropped = append(res.Dropped, strings.Join(r.path, "."))
	}
	for _, r := range notDropped {
		res.NotDropped = append(res.NotDropped, strings.Join(r.path, "."))
	}
	sort.Strings(res.Dropped)
	sort.Strings(res.NotDropped)
	sort.Strings(res.Changed)
	return res
}

// removedSettingsReport lists the settings in a file the new chart no longer
// has, without changing anything. Used for a file a person wrote.
func removedSettingsReport(file, oldDefaults, newDefaults []byte) []string {
	found := findRemovedSettings(file, oldDefaults, newDefaults)
	out := make([]string, 0, len(found))
	for _, f := range found {
		out = append(out, strings.Join(f.path, "."))
	}
	sort.Strings(out)
	return out
}

// parentIsFlow reports whether the mapping holding key is written in flow
// style (`{a: 1, b: 2}`), which cannot be edited one line at a time.
func parentIsFlow(root *yaml.Node, owners map[*yaml.Node]mappingOwner, key *yaml.Node) bool {
	holder := root
	for m := range owners {
		for i := 0; i < len(m.Content); i += 2 {
			if m.Content[i] == key {
				holder = m
			}
		}
	}
	return holder != nil && holder.Style&yaml.FlowStyle != 0
}

// settingLineRange is the block of lines that holds one setting: the comment
// lines right above it at the same indent, its key line, and every following
// line indented deeper (its value). end is exclusive.
func settingLineRange(lines []string, key, val *yaml.Node) (start, end int, ok bool) {
	l := key.Line - 1
	indent := key.Column - 1
	if l < 0 || l >= len(lines) || indent < 0 || indent > len(lines[l]) {
		return 0, 0, false
	}
	if strings.TrimLeft(lines[l][:indent], " ") != "" {
		// Something other than spaces before the key ("- name: x"): not a
		// plain block mapping line.
		return 0, 0, false
	}
	if val.Style&yaml.FlowStyle != 0 && val.Line != key.Line {
		// A flow block that starts on a later line: leave it alone.
		return 0, 0, false
	}

	start = l
	for j := l - 1; j >= 0; j-- {
		t := strings.TrimSpace(lines[j])
		if !strings.HasPrefix(t, "#") || leadingSpaces(lines[j]) != indent {
			break
		}
		start = j
	}

	end = l + 1
	for j := l + 1; j < len(lines); j++ {
		t := strings.TrimSpace(lines[j])
		if t == "" {
			continue
		}
		ind := leadingSpaces(lines[j])
		if ind > indent {
			end = j + 1
			continue
		}
		// A list may sit at the same indent as its key ("key:\n- a").
		if ind == indent && val.Kind == yaml.SequenceNode && (t == "-" || strings.HasPrefix(t, "- ")) {
			end = j + 1
			continue
		}
		break
	}
	return start, end, true
}

// keepLines drops the marked lines. Where that leaves two blank lines next
// to each other, one goes, so a removed block does not leave a gap behind.
func keepLines(lines []string, drop []bool) []string {
	out := make([]string, 0, len(lines))
	skipped := false
	for i, l := range lines {
		if drop[i] {
			skipped = true
			continue
		}
		blank := strings.TrimSpace(l) == ""
		if skipped && blank && len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
			continue
		}
		out = append(out, l)
		if !blank {
			skipped = false
		}
	}
	return out
}

// removedSettingsEditIsExact proves the edited file is the original with
// exactly these settings removed, and nothing else.
func removedSettingsEditIsExact(original, edited []byte, paths [][]string) bool {
	var want, got interface{}
	if err := yaml.Unmarshal(original, &want); err != nil {
		return false
	}
	if err := yaml.Unmarshal(edited, &got); err != nil {
		return false
	}
	for _, p := range paths {
		if !deleteAtPath(want, p) {
			return false
		}
	}
	if m, ok := want.(map[string]interface{}); ok && len(m) == 0 && got == nil {
		// Every setting went: the file is comments only now, which is the
		// same as an empty map to Helm.
		return true
	}
	return reflect.DeepEqual(want, got)
}

func deleteAtPath(root interface{}, path []string) bool {
	cur, ok := root.(map[string]interface{})
	if !ok || len(path) == 0 {
		return false
	}
	for _, key := range path[:len(path)-1] {
		next, ok := cur[key].(map[string]interface{})
		if !ok {
			return false
		}
		cur = next
	}
	last := path[len(path)-1]
	if _, exists := cur[last]; !exists {
		return false
	}
	delete(cur, last)
	return true
}

// pinnedVersionsOfAddon lists every version a cluster with addon switched on
// has pinned to itself. files are the cluster files to read (path -> bytes);
// when empty they are read from Git, the same listing valuesLaidOverGlobal
// uses. Any file that cannot be listed, read or parsed is an error: the
// caller then removes nothing.
func (o *Orchestrator) pinnedVersionsOfAddon(ctx context.Context, addon string, files map[string][]byte) (versions []string, failedPath string, err error) {
	if len(files) == 0 {
		files = map[string][]byte{}
		names, err := o.git.ListDirectory(ctx, V4ClustersDir, o.gitops.BaseBranch)
		if err != nil {
			if errors.Is(err, gitprovider.ErrFileNotFound) {
				return nil, "", nil
			}
			return nil, V4ClustersDir, err
		}
		for _, name := range names {
			if !strings.HasSuffix(name, ".yaml") {
				continue
			}
			p := V4ClustersDir + "/" + name
			data, found, err := o.readFileForRewrite(ctx, p)
			if err != nil {
				return nil, p, err
			}
			if found {
				files[p] = data
			}
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range sortedByteMapKeys(files) {
		data := files[p]
		if yamlFileHasNoDocument(data) {
			continue
		}
		spec, err := models.LoadClusterAddons(data)
		if err != nil {
			return nil, p, err
		}
		a, has := spec.Addons[addon]
		if !has || !a.Enabled || a.Version == "" || seen[a.Version] {
			continue
		}
		seen[a.Version] = true
		out = append(out, a.Version)
	}
	sort.Strings(out)
	return out, "", nil
}

// keepSettingsOtherVersionsNeed is the safety rule for removing a setting
// from a values file that clusters staying on another chart version share. A
// setting is removed only when its value is also that version's own default
// (or that version's chart does not have it), for EVERY version that stays:
// then those clusters get the same value from their chart. versions are the
// versions that stay (every cluster's pin, and the catalog's version when a
// cluster follows it); staying behind is never guessed, so when a version's
// defaults cannot be fetched nothing is removed. A setting that is not removed
// moves to NotDropped, which the caller names in a warning.
func (o *Orchestrator) keepSettingsOtherVersionsNeed(ctx context.Context, entry config.AddonCatalogEntry, file []byte, removed RemovedSettingsResult, versions []string, skipVersions ...string) RemovedSettingsResult {
	if len(removed.Dropped) == 0 {
		return removed
	}
	keepAll := func() RemovedSettingsResult { return keepRemovedSettings(file, removed) }
	fileVals := map[string]interface{}{}
	if err := yaml.Unmarshal(file, &fileVals); err != nil {
		return keepAll()
	}
	seen := map[string]bool{}
	for _, v := range versions {
		skip := v == "" || seen[v]
		for _, sk := range skipVersions {
			if sameChartVersion(v, sk) {
				skip = true
			}
		}
		if skip {
			continue
		}
		seen[v] = true
		if o.chartDefaultsFn == nil {
			return keepAll()
		}
		def, err := o.chartDefaultsFn(ctx, entry.RepoURL, entry.Chart, v)
		if err != nil {
			logging.LoggerFromContext(ctx).Warn("could not fetch a chart's default values to check what removing settings would change", "chart", entry.Chart, "version", v, "error", err)
			return keepAll()
		}
		defVals := map[string]interface{}{}
		if err := yaml.Unmarshal(def, &defVals); err != nil {
			return keepAll()
		}
		for _, d := range removed.Dropped {
			fv, ok := lookupDotted(fileVals, d)
			if !ok {
				return keepAll()
			}
			if dv, has := lookupDotted(defVals, d); has && !reflect.DeepEqual(fv, dv) {
				return keepAll()
			}
		}
	}
	return removed
}

// lookupDotted reads the value at "a.b.c" in a decoded values file.
func lookupDotted(m map[string]interface{}, dotted string) (interface{}, bool) {
	var cur interface{} = m
	for _, k := range strings.Split(dotted, ".") {
		mm, ok := cur.(map[string]interface{})
		if !ok {
			return nil, false
		}
		cur, ok = mm[k]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

// keepRemovedSettings turns every setting a removal would have dropped into
// one that is kept and named (NotDropped), and gives the file back as it was.
func keepRemovedSettings(file []byte, removed RemovedSettingsResult) RemovedSettingsResult {
	removed.NotDropped = append(append([]string{}, removed.NotDropped...), removed.Dropped...)
	sort.Strings(removed.NotDropped)
	removed.Dropped = nil
	removed.File = file
	return removed
}
