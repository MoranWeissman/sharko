// Package orchestrator — smart values layer.
//
// The smart values layer turns an upstream Helm chart's `values.yaml` into
// two things in a single Sharko-managed file:
//
//  1. A "global values" body — every field from the chart, except those
//     classified as cluster-specific, are kept at their original position
//     with their original value. Cluster-specific fields are commented-out
//     in place (placeholder `# <key>: <cluster-specific>`).
//
//  2. A trailing per-cluster template block — a YAML-shaped, fully
//     commented block at the bottom of the same file showing the
//     cluster-specific fields under the addon's stanza key, ready to be
//     uncommented and dropped into a cluster's overrides file
//     (`configuration/addons-clusters-values/<cluster>.yaml`).
//
// Both outputs are wrapped in a self-describing header (see header.go).
//
// Locked design (Moran, 2026-04-19, refined v1.21 Bundle 5):
//   - Heuristic-only when AI is not configured. The LLM call is additive
//     when available — it never replaces the heuristic, only adds paths.
//   - No ConfigMap/BoltDB cache. Git is the cache: once an addon is
//     processed, the annotated file lives in the user's addons repo.
//   - The global values file is written UNWRAPPED — top-level keys are
//     the chart's own values. The per-cluster file is the only place
//     that uses an `<addonName>:` namespace, because one per-cluster
//     file holds many addons. The per-cluster template block at the
//     bottom IS still wrapped under `<addonName>:` because that block
//     is meant to be copy-pasted INTO the per-cluster file.
//
// History note: v1.21 ≤ Bundle 4 wrote the global file under an
// `<addonName>:` root key. The ApplicationSet template (`addons-appset.yaml`)
// passes the global file directly to Helm via `valueFiles:` without
// extracting that root, so Helm silently ignored every value in the file.
// Bundle 5 fixes the writer to emit top-level keys; the legacy wrapped
// files are migrated through the unwrap-globals endpoint (opt-in).
//
// Tradeoff in this implementation: the splitter operates on the upstream
// values.yaml *line by line* rather than round-tripping through a YAML
// parser. The reason is that yaml.Unmarshal/Marshal strips comments and
// loses key ordering, both of which are part of the user-facing value of
// the generated file. Tests in smart_values_test.go cover the cases where
// this textual approach is fragile (deeply nested maps, list children,
// multi-line strings).
//
// The textual approach is intentionally conservative: when it sees a
// scalar leaf at a path that matches the heuristic, it comments out that
// single line and replaces the value with `<cluster-specific>`. After the
// leaf-level pass, a hollow-key post-processor (commentHollowMapKeys)
// recursively comments out any structural map key whose ENTIRE child block
// has been reduced to comments and blank lines — preventing those keys
// from emitting as `key: null` in the YAML, which Helm coalescing would
// interpret as a directive to delete the chart's own defaults.

package orchestrator

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// ─── Heuristic: cluster-specific field detection ────────────────────────────
//
// `clusterSpecificPatterns` is the closed list from the design doc §4.4.2.
// Each pattern is matched against the FULL dotted path of a leaf field
// (e.g. `ingress.tls[0].hosts[0]` or `controller.replicaCount`). Matching
// is case-insensitive and uses simple `*` glob semantics where `*` matches
// any non-`.` segment. We deliberately don't use full glob libraries —
// these patterns are short and the rules are explicit.
//
// The patterns mirror the ones documented in the design as the v1.21
// shipping default. A schema-PR can extend the list; until then this is
// the source of truth for what counts as "cluster-specific".
var clusterSpecificPatterns = []string{
	// Connection / ingress targets
	"*.host",
	"*.hostname",
	"*.domain",
	"*.endpoint",
	"*.url",
	// TLS / ingress structure
	"*.ingress.*",
	"*.ingress",
	"*.tls.*",
	"*.tls",
	// Sizing
	"*.replicacount",
	"*.replicas",
	// Resource sizing — almost always cluster-specific (cluster size, tier)
	"*.resources.*",
	"*.resources",
	// Storage
	"*.persistence.*",
	"*.persistence",
	"*.storageclass",
	"*.storageclassname",
	"*.pvc.*",
	"*.pvc",
	// Scheduling
	"*.nodeselector",
	"*.nodeselector.*",
	"*.tolerations",
	"*.tolerations.*",
	"*.affinity",
	"*.affinity.*",
	// Secrets / external integrations
	"*.externalsecret",
	"*.externalsecret.*",
	"*.externalsecrets",
	"*.externalsecrets.*",
	"*.existingsecret",
	"*.secretname",
	// Cluster identity
	"*.clustername",
	"*.region",
	"*.environment",
	// IRSA / Workload Identity
	"*.serviceaccount.annotations.*",
}

// matchesClusterSpecific returns true when the dotted path matches at least
// one pattern in clusterSpecificPatterns. Both pattern and path are
// lowercased before comparison; `*` matches one path segment.
func matchesClusterSpecific(dottedPath string) bool {
	hay := strings.ToLower(dottedPath)
	for _, pat := range clusterSpecificPatterns {
		if globMatch(strings.ToLower(pat), hay) {
			return true
		}
	}
	return false
}

// globMatch implements a dotted-glob matcher with three rules for `*`:
//
//   - Leading `*` (e.g. `*.host`)  — matches any prefix of zero or more
//     segments. So `*.host` matches both `host` and `service.host`.
//   - Trailing `*` (e.g. `*.ingress.*`) — matches any suffix of zero or
//     more segments. So `*.ingress.*` matches `ingress`, `ingress.tls`,
//     and `controller.ingress.tls.hosts`.
//   - Interior `*` (e.g. `*.serviceaccount.annotations.*`) — also
//     follows the prefix-zero-or-more semantic when at position 0.
//
// We pick this slightly liberal interpretation deliberately — the
// "leading `*` matches zero segments" rule lets the design's pattern
// list cover top-level chart fields (`domain`, `clusterName`,
// `replicaCount`) without forcing every entry to be doubled with a no-`*`
// version. The patterns and the matcher are co-designed; tests pin both.
func globMatch(pattern, candidate string) bool {
	pp := strings.Split(pattern, ".")
	cp := strings.Split(candidate, ".")
	return globMatchSegments(pp, cp)
}

// globMatchSegments returns true when pp matches cp. It handles leading
// and trailing `*` as zero-or-more segment wildcards.
func globMatchSegments(pp, cp []string) bool {
	// Leading `*` — try matching zero, one, two… segments greedily.
	if len(pp) > 0 && pp[0] == "*" {
		// Trailing-only `*` (single-segment pattern `*`) → match anything.
		if len(pp) == 1 {
			return true
		}
		// Try every prefix of cp (including empty) for the leading `*`.
		for skip := 0; skip <= len(cp); skip++ {
			if globMatchSegments(pp[1:], cp[skip:]) {
				return true
			}
		}
		return false
	}
	// Trailing `*` — accepts any suffix at this point.
	if len(pp) == 1 && pp[0] == "*" {
		return true
	}
	// Both empty → match.
	if len(pp) == 0 && len(cp) == 0 {
		return true
	}
	// One empty, other not → no match.
	if len(pp) == 0 || len(cp) == 0 {
		return false
	}
	if pp[0] != cp[0] {
		return false
	}
	return globMatchSegments(pp[1:], cp[1:])
}

// ClassifyClusterSpecificFields runs the heuristic over a chart's
// values.yaml bytes and returns the sorted set of dotted paths that
// matched. Used by callers that want the classification list for logging,
// audit detail, or a UI preview without doing the full split.
//
// The function is pure: no I/O, no AI call. It's the same engine the
// splitter uses, exposed independently for testability.
func ClassifyClusterSpecificFields(valuesYAML []byte) []string {
	if len(valuesYAML) == 0 {
		return nil
	}
	hits := map[string]struct{}{}
	for _, p := range walkLeafPaths(valuesYAML) {
		if matchesClusterSpecific(p) {
			hits[p] = struct{}{}
		}
	}
	out := make([]string, 0, len(hits))
	for p := range hits {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// smartFrame is the parser stack entry shared between walkLeafPaths and
// the splitter. Defined at package scope so helper functions can take
// `[]smartFrame` without redeclaring the anonymous struct each time.
type smartFrame struct {
	indent int
	key    string
}

// walkLeafPaths returns every leaf dotted path in the YAML. Lines are
// parsed textually so we keep ordering and comments stable for the split
// step; the parse here is intentionally simple (top-level + map nesting,
// no list-element tracking — list elements all share their parent path).
func walkLeafPaths(valuesYAML []byte) []string {
	var stack []smartFrame
	var paths []string

	for _, raw := range strings.Split(string(valuesYAML), "\n") {
		line := raw
		// Skip blank lines and comments.
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}

		indent := leadingSpaces(line)
		// Pop any stack frames at the same or deeper indent.
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}

		colonIdx := strings.Index(trim, ":")
		// Lines like "- name: foo" — list child; treat the key as a leaf
		// under the parent path.
		if strings.HasPrefix(trim, "-") {
			afterDash := strings.TrimSpace(strings.TrimPrefix(trim, "-"))
			if afterDash == "" {
				continue
			}
			cIdx := strings.Index(afterDash, ":")
			if cIdx == -1 {
				continue
			}
			key := afterDash[:cIdx]
			parent := buildPath(stack, "")
			full := parent
			if full == "" {
				full = key
			} else {
				full = full + "." + key
			}
			paths = append(paths, full)
			continue
		}
		if colonIdx == -1 {
			continue
		}
		key := strings.TrimSpace(trim[:colonIdx])
		value := strings.TrimSpace(trim[colonIdx+1:])

		full := buildPath(stack, key)
		// Map / sequence parents (no inline value) — push frame, also emit
		// the path so patterns like `*.ingress` (without `.*`) match the
		// parent itself.
		if value == "" || value == "{}" || value == "[]" {
			paths = append(paths, full)
			stack = append(stack, smartFrame{indent: indent, key: key})
			continue
		}
		// Scalar leaf.
		paths = append(paths, full)
	}
	return paths
}

func leadingSpaces(s string) int {
	n := 0
	for _, r := range s {
		if r == ' ' {
			n++
			continue
		}
		break
	}
	return n
}

func buildPath(stack []smartFrame, leaf string) string {
	parts := make([]string, 0, len(stack)+1)
	for _, f := range stack {
		parts = append(parts, f.key)
	}
	if leaf != "" {
		parts = append(parts, leaf)
	}
	return strings.Join(parts, ".")
}

// ─── Splitter: emit global file + trailing template block ───────────────────

// SmartValuesInput is the input to SplitUpstreamValues.
type SmartValuesInput struct {
	AddonName      string
	Chart          string
	Version        string
	RepoURL        string
	UpstreamValues []byte // raw chart values.yaml bytes (comments preserved)
	AIAnnotated    bool   // true if an AI annotation pass also ran
	AIOptOut       bool   // true if the user opted out per-addon

	// ExtraClusterSpecificPaths is the optional union-additive set of
	// dotted paths the AI annotator returned. These paths are merged
	// into the heuristic's classification — never subtractive. Empty
	// when AI was skipped.
	ExtraClusterSpecificPaths []string

	// UnwrappedTemplate switches the trailing per-cluster template block
	// (perClusterTemplate) from v3's `<addonName>:`-wrapped shape to the
	// v4 shape: plain, flat commented keys with no addon-name stanza.
	//
	// Why: v3's per-cluster file is one file holding EVERY addon
	// (`configuration/addons-clusters-values/<cluster>.yaml`), so the
	// template has to be wrapped under the addon's own key to show where
	// it goes. v4's per-cluster file is already scoped to one addon
	// (`values/clusters/<cluster>/<addon>.yaml`) — wrapping it there
	// would just add a redundant level nothing reads. Default false so
	// every existing v3 caller (GenerateGlobalValuesFile) is byte-for-
	// byte unchanged; v4 callers go through GenerateGlobalValuesFileV4,
	// which sets this true.
	UnwrappedTemplate bool
}

// SmartValuesOutput is the result of SplitUpstreamValues.
type SmartValuesOutput struct {
	// File is the bytes to commit at
	// `configuration/addons-global-values/<addon>.yaml`.
	File []byte
	// ClusterSpecificPaths is the sorted list of dotted paths that were
	// classified as cluster-specific (used for audit detail).
	ClusterSpecificPaths []string
}

// SplitUpstreamValues runs the smart-values pipeline:
//  1. Classify cluster-specific paths via the heuristic.
//  2. Emit the global file with cluster-specific scalar leaves
//     commented out at their original position.
//  3. Append a per-cluster template block under the addon name,
//     ready to be copied into `addons-clusters-values/<cluster>.yaml`.
//  4. Stamp the self-describing header on the front.
//
// The function is pure: no I/O, no AI call. AI annotation is layered
// orthogonally by the caller.
//
// Some upstream chart values.yaml files (Velero, a few Bitnami-style
// charts) put all of their settings under a single top-level key that
// matches the chart name (`velero:`). Without unwrapping, we'd add
// another `<addon>:` line on top, producing `velero:\n  velero:\n    …`.
// We detect that case textually (single non-comment top-level key equal
// to the addon or chart name) and unwrap one level of indentation
// before re-wrapping.
func SplitUpstreamValues(in SmartValuesInput) SmartValuesOutput {
	in.UpstreamValues = unwrapChartNameRoot(in.UpstreamValues, in.AddonName, in.Chart)
	clusterPaths := ClassifyClusterSpecificFields(in.UpstreamValues)

	// Union AI-suggested cluster-specific paths into the heuristic set.
	// We require the path to actually exist as a leaf in the upstream
	// values (via walkLeafPaths) before honoring it — the LLM
	// occasionally hallucinates paths and we don't want to inject
	// `<cluster-specific>` markers under keys that aren't there.
	if len(in.ExtraClusterSpecificPaths) > 0 {
		valid := map[string]struct{}{}
		for _, p := range walkLeafPaths(in.UpstreamValues) {
			valid[p] = struct{}{}
		}
		seen := map[string]struct{}{}
		for _, p := range clusterPaths {
			seen[p] = struct{}{}
		}
		for _, p := range in.ExtraClusterSpecificPaths {
			if _, ok := valid[p]; !ok {
				continue
			}
			if _, dup := seen[p]; dup {
				continue
			}
			seen[p] = struct{}{}
			clusterPaths = append(clusterPaths, p)
		}
		sort.Strings(clusterPaths)
	}

	// Step 2: emit the global body at TOP LEVEL — no `<addonName>:`
	// wrapper. The ApplicationSet template passes this file directly to
	// Helm via `valueFiles:`, so Helm needs the chart's own keys
	// (e.g. `installCRDs:`, `replicaCount:`) at the document root.
	// Cluster-specific scalar leaves are commented out with a
	// `<cluster-specific>` placeholder so the file remains a sane
	// "applies to all clusters" default.
	//
	// The body is first accumulated into bodyLines (a []string, one entry
	// per logical line) rather than directly into the builder, so that the
	// hollow-key post-processor (commentHollowMapKeys) can run a bottom-up
	// pass before we join the lines. This step ensures that a structural
	// map key whose ALL non-blank children ended up as comments is itself
	// commented out — preventing `limits: null` semantics in the emitted
	// YAML that would cause Helm value coalescing to wipe chart defaults.
	var b strings.Builder
	header := WriteSmartValuesHeader(SmartValuesHeader{
		Chart:       in.Chart,
		Version:     in.Version,
		RepoURL:     in.RepoURL,
		AIAnnotated: in.AIAnnotated,
		AIOptOut:    in.AIOptOut,
	})
	b.WriteString(header)
	// Format-shape comment so a hand reader of the file knows the
	// top-level keys are chart values, not addon-name wrapped.
	b.WriteString("# Helm values for ")
	b.WriteString(in.AddonName)
	b.WriteString(" — applied to all clusters (top-level keys are chart values).\n\n")

	clusterSet := map[string]struct{}{}
	for _, p := range clusterPaths {
		clusterSet[p] = struct{}{}
	}

	// Track current map nesting so we can rebuild the dotted path per line.
	var stack []smartFrame
	// bodyLines collects the global-body lines before hollow-key processing.
	var bodyLines []string

	for _, raw := range strings.Split(string(in.UpstreamValues), "\n") {
		line := raw
		trim := strings.TrimSpace(line)

		// Blank lines / comments are passed through verbatim — no
		// re-indent, no wrap.
		if trim == "" {
			bodyLines = append(bodyLines, "")
			continue
		}
		if strings.HasPrefix(trim, "#") {
			bodyLines = append(bodyLines, line)
			continue
		}

		indent := leadingSpaces(line)
		// Pop frames at same/deeper indent.
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}

		// Compute the dotted path for THIS line.
		var full string
		if strings.HasPrefix(trim, "-") {
			// List child (e.g. "- name: foo") — path uses parent + element key
			afterDash := strings.TrimSpace(strings.TrimPrefix(trim, "-"))
			if cIdx := strings.Index(afterDash, ":"); cIdx != -1 {
				key := afterDash[:cIdx]
				parent := framePath(stack)
				if parent == "" {
					full = key
				} else {
					full = parent + "." + key
				}
			}
			// We never comment-out individual list children — list shape
			// matters more than item-level annotation, and the per-cluster
			// template carries the full sub-tree below. Pass through verbatim.
			bodyLines = append(bodyLines, line)
			continue
		}
		colonIdx := strings.Index(trim, ":")
		if colonIdx == -1 {
			// Continuation of a multi-line scalar (block literal etc.) —
			// pass through verbatim.
			bodyLines = append(bodyLines, line)
			continue
		}
		key := strings.TrimSpace(trim[:colonIdx])
		value := strings.TrimSpace(trim[colonIdx+1:])

		full = framePathWith(stack, key)

		_, isClusterSpecific := clusterSet[full]

		if value == "" || value == "{}" || value == "[]" {
			// Map parent. If the parent itself matches (e.g. `*.ingress`
			// without a `.*` suffix is in the patterns), we DO NOT comment
			// it out — sub-map children carry the cluster-specific bits
			// via the template block. Pass through verbatim and push the frame.
			bodyLines = append(bodyLines, line)
			stack = append(stack, smartFrame{indent: indent, key: key})
			continue
		}

		// Scalar leaf.
		if isClusterSpecific {
			// Replace the line with a `# <key>: <cluster-specific>`
			// comment that preserves indentation. The original value is
			// dropped from the global file because it's not a sane
			// cluster-default.
			leadingPad := strings.Repeat(" ", indent)
			bodyLines = append(bodyLines, leadingPad+"# "+key+": <cluster-specific>")
			continue
		}

		// Pass-through verbatim.
		bodyLines = append(bodyLines, line)
	}

	// Post-process: comment out any structural map key whose entire
	// subtree consists only of comments and blank lines (hollow keys).
	// This prevents `limits: null` semantics in the emitted YAML that
	// Helm coalescing would misinterpret as "delete this key from the
	// chart's defaults". See V2-cleanup-41 for the keda failure mode.
	bodyLines = commentHollowMapKeys(bodyLines)

	for _, bl := range bodyLines {
		b.WriteString(bl)
		b.WriteString("\n")
	}

	// Step 3: per-cluster template block at the bottom. In the v3 shape
	// (UnwrappedTemplate false) this stays wrapped under `<addonName>:`
	// because it's intended to be copy-pasted INTO
	// `configuration/addons-clusters-values/<cluster>.yaml`, which IS
	// namespaced (one per-cluster file holds many addons). In the v4
	// shape the wrapper is dropped — see UnwrappedTemplate's doc comment.
	tpl := perClusterTemplate(in.AddonName, clusterPaths, in.UnwrappedTemplate)
	b.WriteString("\n")
	b.WriteString(tpl)

	return SmartValuesOutput{
		File:                 []byte(b.String()),
		ClusterSpecificPaths: clusterPaths,
	}
}

// framePath renders the current dotted path captured by the parser stack.
func framePath(stack []smartFrame) string {
	parts := make([]string, 0, len(stack))
	for _, f := range stack {
		parts = append(parts, f.key)
	}
	return strings.Join(parts, ".")
}

// framePathWith renders parent stack + leaf key.
func framePathWith(stack []smartFrame, leaf string) string {
	parts := make([]string, 0, len(stack)+1)
	for _, f := range stack {
		parts = append(parts, f.key)
	}
	parts = append(parts, leaf)
	return strings.Join(parts, ".")
}

// perClusterTemplate returns the trailing commented block. Format matches
// design §4.4.1 step 4 for the v3 (wrapped) shape; the v4 (unwrapped)
// shape is the one-file-per-addon adaptation documented on
// SmartValuesInput.UnwrappedTemplate.
//
// The block renders ONLY the cluster-specific paths, as nested YAML the
// user copies into a per-cluster overrides file. It is nested, not flat
// dotted keys: Helm reads a quoted "a.b" as one key with a dot in its name,
// so a flat hint did nothing once uncommented (LO-14).
func perClusterTemplate(addonName string, clusterPaths []string, unwrapped bool) string {
	var b strings.Builder
	b.WriteString("# --- per-cluster overrides template ---\n")
	if unwrapped {
		fmt.Fprintf(&b, "# Copy these into values/clusters/<cluster>/%s.yaml for any cluster that needs an override.\n", addonName)
	} else {
		b.WriteString("# Copy under the addon's stanza in configuration/addons-clusters-values/<cluster>.yaml.\n")
	}
	if len(clusterPaths) == 0 {
		b.WriteString("# (no cluster-specific fields detected — no overrides expected)\n")
		return b.String()
	}
	if !unwrapped {
		b.WriteString("# ")
		b.WriteString(addonName)
		b.WriteString(":\n")
	}
	for _, line := range renderPlaceholderLines(clusterPaths) {
		b.WriteString("#   ")
		b.WriteString(line)
		b.WriteString("\n")
	}
	return b.String()
}

// hintPlaceholder is the value every override hint carries until a person
// sets a real one.
const hintPlaceholder = "<set per cluster>"

// hintKeyPlain matches a values key that needs no quotes in YAML.
var hintKeyPlain = regexp.MustCompile(`^[A-Za-z0-9_\-]+$`)

// hintNode is one key in the nested hint tree.
type hintNode struct {
	key      string
	path     string // the dotted path of this node
	leaf     bool
	children []*hintNode
}

// renderTemplateLines turns dotted paths into NESTED YAML lines, two spaces
// per level, with no comment prefix:
//
//	ingress:
//	  host: <set per cluster>
//	replicaCount: <set per cluster>
//
// A dotted key in quotes ("ingress.host": x) is NOT the same thing to Helm: it
// is one key whose name contains a dot, so a hint written that way did
// nothing once uncommented (LO-14). valueFor gives the text after the colon for
// a leaf, given its full dotted path.
func renderTemplateLines(dottedPaths []string, valueFor func(dottedPath string) string) []string {
	root := &hintNode{}
	for _, p := range dottedPaths {
		if p == "" {
			continue
		}
		node := root
		var path []string
		for _, seg := range strings.Split(p, ".") {
			path = append(path, seg)
			var next *hintNode
			for _, c := range node.children {
				if c.key == seg {
					next = c
					break
				}
			}
			if next == nil {
				next = &hintNode{key: seg, path: strings.Join(path, ".")}
				node.children = append(node.children, next)
			}
			node = next
		}
		node.leaf = true
	}
	var lines []string
	var walk func(n *hintNode, depth int)
	walk = func(n *hintNode, depth int) {
		for _, c := range n.children {
			key := c.key
			if !hintKeyPlain.MatchString(key) {
				key = fmt.Sprintf("%q", key)
			}
			indent := strings.Repeat("  ", depth)
			if len(c.children) == 0 {
				lines = append(lines, fmt.Sprintf("%s%s: %s", indent, key, valueFor(c.path)))
				continue
			}
			// A key that is both a value and a parent shows as the parent:
			// a setting cannot be a scalar and a block at the same time.
			lines = append(lines, fmt.Sprintf("%s%s:", indent, key))
			walk(c, depth+1)
		}
	}
	walk(root, 0)
	return lines
}

// renderPlaceholderLines renders paths with the standard placeholder on every leaf.
func renderPlaceholderLines(dottedPaths []string) []string {
	return renderTemplateLines(dottedPaths, func(string) string { return hintPlaceholder })
}

// ─── Helpers used by the orchestrator add-flow ──────────────────────────────

// GenerateGlobalValuesFile is the orchestrator-facing entry point. It
// returns the bytes ready to commit at `<paths.GlobalValues>/<name>.yaml`.
//
// Pure function — caller is responsible for fetching upstream values and
// committing the result. Keeping HTTP/Git out makes it trivial to unit-
// test the splitter.
//
// `extraClusterPaths` is the optional set of LLM-suggested dotted paths
// to UNION with the heuristic's classification. Pass nil for the
// heuristic-only path (no AI, AI skipped, etc.).
func GenerateGlobalValuesFile(addonName, chart, version, repoURL string, upstream []byte, aiAnnotated, aiOptOut bool, extraClusterPaths ...string) []byte {
	out := SplitUpstreamValues(SmartValuesInput{
		AddonName:                 addonName,
		Chart:                     chart,
		Version:                   version,
		RepoURL:                   repoURL,
		UpstreamValues:            upstream,
		AIAnnotated:               aiAnnotated,
		AIOptOut:                  aiOptOut,
		ExtraClusterSpecificPaths: extraClusterPaths,
	})
	return out.File
}

// GenerateGlobalValuesFileV4 is the v4-layout counterpart to
// GenerateGlobalValuesFile: identical heuristic classification, identical
// header, identical cluster-specific comment-out pass. The ONE difference
// is the trailing per-cluster template block, which is emitted UNWRAPPED
// (see SmartValuesInput.UnwrappedTemplate) because a v4 per-cluster values
// file already lives at values/clusters/<cluster>/<addon>.yaml — one file
// per addon, not v3's one file holding every addon on a cluster. Used by
// AddToCatalog (catalog_ops.go) and the AI annotate endpoints once the
// connected repo is v4 (v4 smartvalues wave).
func GenerateGlobalValuesFileV4(addonName, chart, version, repoURL string, upstream []byte, aiAnnotated, aiOptOut bool, extraClusterPaths ...string) []byte {
	out := SplitUpstreamValues(SmartValuesInput{
		AddonName:                 addonName,
		Chart:                     chart,
		Version:                   version,
		RepoURL:                   repoURL,
		UpstreamValues:            upstream,
		AIAnnotated:               aiAnnotated,
		AIOptOut:                  aiOptOut,
		ExtraClusterSpecificPaths: extraClusterPaths,
		UnwrappedTemplate:         true,
	})
	return out.File
}

// UnwrapChartNameRoot is the exported alias of unwrapChartNameRoot so the
// API layer's preview-merge endpoint can apply the same root-key detection
// the smart-values writer uses internally. Keeps double-wrap behaviour
// consistent across the seed flow and the diff-and-merge flow.
func UnwrapChartNameRoot(values []byte, addonName, chartName string) []byte {
	return unwrapChartNameRoot(values, addonName, chartName)
}

// unwrapChartNameRoot detects the case where the upstream values.yaml has
// a single top-level key matching the chart or addon name, and returns the
// inner content unwrapped (one indentation level removed).
//
// Why this exists: a few popular charts (notably Velero, some Bitnami-style
// charts) ship a values.yaml that already begins with `<chartName>:` at the
// top level. Sharko's smart-values writer wraps the upstream file under
// `<addonName>:` to match the v1.20 convention used by SetGlobalAddonValues
// — without this unwrap, the result is a double-wrap (`velero:\n  velero:\n
// …`) which is wrong shape for the Helm chart.
//
// The detector is intentionally textual and conservative:
//   - It walks lines, ignoring blanks and comment-only lines, until it
//     finds the FIRST non-comment line at indent==0.
//   - It must be a `key:` line (no inline value).
//   - The key must match (case-insensitive) the addon or chart name.
//   - There must be NO OTHER top-level non-comment keys further down.
//
// When all three are true, every non-blank, non-comment line beneath that
// root key is shifted left by the detected child indent (typically 2 spaces).
// Comment-only lines and blank lines pass through unchanged.
//
// When ANY check fails, the input is returned verbatim (no-op).
func unwrapChartNameRoot(values []byte, addonName, chartName string) []byte {
	if len(values) == 0 {
		return values
	}
	// Pass 1: find the candidate root and verify uniqueness.
	lines := strings.Split(string(values), "\n")
	var (
		rootIdx     = -1
		rootKey     string
		rootKeyLine string
		// childIndent is the indent of the first child line under the root.
		childIndent = -1
	)
	for i, raw := range lines {
		trim := strings.TrimSpace(raw)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		indent := leadingSpaces(raw)
		colonIdx := strings.Index(trim, ":")
		if rootIdx == -1 {
			// First non-blank/non-comment line — must be at indent 0 and
			// look like a parent map key (key: with no inline value).
			if indent != 0 || colonIdx == -1 {
				return values
			}
			key := strings.TrimSpace(trim[:colonIdx])
			value := strings.TrimSpace(trim[colonIdx+1:])
			if value != "" && value != "{}" && value != "[]" {
				return values
			}
			matches := strings.EqualFold(key, addonName) ||
				(chartName != "" && strings.EqualFold(key, chartName))
			if !matches {
				return values
			}
			rootIdx = i
			rootKey = key
			rootKeyLine = raw
			continue
		}
		// We found the root already — any other top-level key disqualifies.
		if indent == 0 {
			return values
		}
		if childIndent == -1 {
			childIndent = indent
		}
	}
	if rootIdx == -1 || childIndent <= 0 {
		// No root found, or no children under it — leave as-is.
		_ = rootKey
		_ = rootKeyLine
		return values
	}

	// Pass 2: rewrite. Drop the root key line; for every other line, strip
	// up to childIndent spaces of leading indentation. Lines that already
	// have less leading whitespace (comments at file edges, etc.) are
	// passed through untouched.
	var b strings.Builder
	for i, raw := range lines {
		if i == rootIdx {
			continue
		}
		if strings.TrimSpace(raw) == "" {
			b.WriteString(raw)
			if i < len(lines)-1 {
				b.WriteString("\n")
			}
			continue
		}
		// Comment-only lines that sit ABOVE the root key (file header
		// comments, license blurbs) — keep verbatim. We detect them by
		// position: anything before rootIdx.
		if i < rootIdx {
			b.WriteString(raw)
			if i < len(lines)-1 {
				b.WriteString("\n")
			}
			continue
		}
		// Strip up to childIndent leading spaces.
		out := raw
		strip := childIndent
		for strip > 0 && len(out) > 0 && out[0] == ' ' {
			out = out[1:]
			strip--
		}
		b.WriteString(out)
		if i < len(lines)-1 {
			b.WriteString("\n")
		}
	}
	return []byte(b.String())
}

// ─── Hollow-key post-processor ─────────────────────────────────────────────

// commentHollowMapKeys walks a slice of emitted global-body lines and
// comments out any structural map key whose entire child block contains
// only comment lines and blank lines (i.e. no live YAML values remain).
//
// Why: after the leaf-level comment-out pass, a map parent like `limits:`
// whose only children are `# cpu: <cluster-specific>` and
// `# memory: <cluster-specific>` would be emitted as `limits:` with no
// real children — which is valid YAML for `limits: null`. Helm's value
// coalescing treats null user-values as a DELETE signal, wiping the
// chart's own defaults, which causes downstream errors (see keda bug in
// V2-cleanup-41 for the concrete failure mode).
//
// Algorithm (bottom-up):
//  1. Identify map-key lines: non-comment, non-blank, non-list-item lines
//     where the trimmed content has a colon with no inline value (the
//     parent-key shape in YAML).
//  2. For each such key at indent I, collect its child block — all
//     immediately-following lines whose leading indent is > I (stopping
//     when we hit a line at indent ≤ I or the end of slice).
//  3. If every non-blank line in the child block is already a comment
//     (starts with `#` after trimming), the key is hollow. Mark it and
//     all its child lines to be prefixed with `# `.
//  4. After commenting out a key, re-check its own parent — the newly
//     commented key might hollow out the parent too. The bottom-up
//     iteration order ensures parents are checked after their children.
//
// Pre-existing comment lines within a hollow subtree DO receive an extra
// `# ` prefix (resulting in `# # -- Manage …` for chart doc comments).
// Choice rationale: this keeps the implementation simple and the output
// unambiguous — the entire subtree is visibly commented and the file
// parses with zero null values. The double-# is readable and the
// alternative (stripping existing `#` during re-comment) risks
// mangling user content.
//
// List-item lines (`- …`) and multi-line-scalar continuations are
// treated as opaque live content: a map key that has ANY list-item
// child is NOT hollow (lists are never commented by the heuristic and
// must not be touched here).
func commentHollowMapKeys(lines []string) []string {
	out := make([]string, len(lines))
	copy(out, lines)

	// Iterate bottom-up so that when we comment a child key, its parent
	// is re-evaluated correctly on a subsequent (higher-index) pass.
	// We repeat until no changes occur, which handles arbitrary depth.
	for {
		changed := false
		for i := 0; i < len(out); i++ {
			line := out[i]
			trim := strings.TrimSpace(line)

			// Only process live (non-comment, non-blank) map-key lines.
			if trim == "" || strings.HasPrefix(trim, "#") {
				continue
			}
			// List items are not map keys — skip.
			if strings.HasPrefix(trim, "-") {
				continue
			}
			colonIdx := strings.Index(trim, ":")
			if colonIdx == -1 {
				continue
			}
			value := strings.TrimSpace(trim[colonIdx+1:])
			// Skip scalar leaves (they have an inline value). Also skip
			// `{}` and `[]` inline-empty forms — Helm treats those as
			// real empty values, not null, so they are not hollow in the
			// problematic sense.
			if value != "" {
				continue
			}

			keyIndent := leadingSpaces(line)

			// Collect the child block: all following lines that are
			// strictly more indented than keyIndent.
			childStart := i + 1
			childEnd := childStart
			for j := childStart; j < len(out); j++ {
				cl := out[j]
				ctrim := strings.TrimSpace(cl)
				if ctrim == "" {
					// Blank lines are inside the block (they don't
					// reset the nesting context).
					childEnd = j + 1
					continue
				}
				if leadingSpaces(cl) > keyIndent {
					childEnd = j + 1
					continue
				}
				break
			}

			if childEnd <= childStart {
				// No children at all — empty map key with no content.
				// Not hollow in the problematic sense; leave as-is.
				continue
			}

			// Check whether every non-blank child line is a comment.
			hollow := true
			for j := childStart; j < childEnd; j++ {
				ctrim := strings.TrimSpace(out[j])
				if ctrim == "" {
					continue // blank — not a live value
				}
				if strings.HasPrefix(ctrim, "#") {
					continue // already a comment
				}
				// Live content — key is not hollow.
				hollow = false
				break
			}

			if !hollow {
				continue
			}

			// Comment out the key line itself.
			pad := strings.Repeat(" ", keyIndent)
			keyContent := strings.TrimSpace(line)
			out[i] = pad + "# " + keyContent
			// Prefix every child line with `# ` (preserving blank lines
			// as blank). Pre-existing comment lines get double-# which is
			// the documented choice (see function doc above).
			for j := childStart; j < childEnd; j++ {
				cl := out[j]
				ctrim := strings.TrimSpace(cl)
				if ctrim == "" {
					// Keep blank lines blank; do not prefix.
					continue
				}
				childIndent := leadingSpaces(cl)
				childContent := strings.TrimSpace(cl)
				out[j] = strings.Repeat(" ", childIndent) + "# " + childContent
			}
			changed = true
		}
		if !changed {
			break
		}
	}
	return out
}

// GlobalValuesPath returns the canonical path inside the user's repo
// where the global values file for an addon lives.
func GlobalValuesPath(globalDir, addonName string) string {
	dir := strings.TrimSuffix(globalDir, "/")
	if dir == "" {
		dir = "configuration/addons-global-values"
	}
	return path.Join(dir, addonName+".yaml")
}
