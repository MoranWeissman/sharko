// Package gitops — cluster-side managed-clusters.yaml mutators.
//
// These use parse-mutate-marshal via models.LoadManagedClusters +
// SaveManagedClusters instead of line-level string manipulation.
// Line-level mutators would have to be indent-aware to handle the
// apiVersion/kind/metadata/spec envelope (cluster entries at indent 4
// under `spec.clusters:`) — parse-mutate-marshal sidesteps that entire
// class of brittleness.
//
// Trade-off: the mutators no longer preserve inline comments, blank-line
// separators, or original key ordering inside cluster entries — the
// yaml.v3 marshaller emits canonical formatting. The comment block at the
// very top of the file is kept (saveKeepingHeader), and the schema line
// (models.ManagedClustersSchemaHeader) is always there because
// SaveManagedClusters prepends it on every emit.
//
// Behavioural contract (matches the legacy mutators where possible):
//
//   - AddClusterEntry is idempotent on duplicate name (silent skip) to
//     preserve the adoption-after-partial-failure retry semantics that
//     internal/orchestrator/cluster.go and adopt.go relied on.
//   - RemoveClusterEntry returns an error when the cluster is not found
//     (callers in orchestrator/remove.go and unadopt.go treat the error
//     as a warning, not a fatal — same as before).
//   - EnableAddonLabel / DisableAddonLabel return an error when the
//     cluster is not found (same caller contract as before).
//   - UpdateClusterSecretPath: empty secretPath removes the field;
//     non-empty sets/replaces it. Returns an error when the cluster is
//     not found.
//
// Output bytes always carry the envelope (the canonical Save emission).
// Legacy bare-YAML inputs are accepted on read (back-compat per
// LoadManagedClusters contract) and silently upgraded to the envelope
// on the next emit.
package gitops

import (
	"fmt"
	"strings"

	"github.com/MoranWeissman/sharko/internal/models"
)

// ClusterEntryInput holds the fields for a new managed-clusters.yaml
// entry. Region and SecretPath are optional (zero value means not set).
// Labels use the canonical "enabled"/"disabled" addon vocabulary
// (models.LabelEnabled / models.LabelDisabled) — the orchestrator builds
// this map via models.AddonLabelValue. The schema accepts any label shape.
type ClusterEntryInput struct {
	Name       string
	Region     string            // optional
	SecretPath string            // optional
	Labels     map[string]string // addon labels, e.g. {"cert-manager": "enabled"}
	// ConnectionManagedBy: "" (omit — Sharko-managed default) or
	// models.ConnectionManagedByUser for a self-managed ArgoCD connection
	// (user-created cluster Secret; Sharko syncs addon labels only).
	// V2-cleanup-57.2. Writers pass "" for Sharko-managed so pre-field
	// files stay byte-identical on re-emit.
	ConnectionManagedBy string
	// CredsSource records where the cluster's credentials live
	// (V2-cleanup-60.4): models.CredsSourceInlineKubeconfig /
	// models.CredsSourceSecretKubeconfig / models.CredsSourceEKSToken.
	// The credential-fetch router keys off this so inline-registered
	// clusters are read via the ArgoCD provider under any backend
	// connection. "" omits the field (legacy shape preserved).
	CredsSource string
	// RoleARN records the per-cluster IAM role for EKS token minting
	// (V2-cleanup-62.2, eks-token creds source only). "" omits the field
	// (legacy shape preserved).
	RoleARN string
	// AddedBy marks an entry written by an adopt or a take over (LO-99):
	// models.EntryAddedByAdopt / models.EntryAddedByTakeover. "" omits the
	// field (a cluster Sharko registered itself).
	AddedBy string
}

// AddClusterEntry adds a new cluster to the managed-clusters.yaml spec.
// Idempotent on duplicate name (silent skip, no error) to preserve the
// retry-after-partial-failure semantics the orchestrator relied on with
// any legacy line-level behavior. Returns the canonical enveloped
// document.
func AddClusterEntry(data []byte, entry ClusterEntryInput) ([]byte, error) {
	spec, err := loadOrBootstrap(data)
	if err != nil {
		return nil, fmt.Errorf("AddClusterEntry: %w", err)
	}

	// Idempotent: silently skip duplicates so retries after partial
	// failures (orchestrator.RegisterCluster's "values file landed but
	// secret creation failed" path) don't surface a misleading error.
	for _, c := range spec.Clusters {
		if c.Name == entry.Name {
			return saveKeepingHeader(data, spec)
		}
	}

	newEntry := models.ManagedClusterEntry{
		Name:                entry.Name,
		Region:              entry.Region,
		SecretPath:          entry.SecretPath,
		ConnectionManagedBy: entry.ConnectionManagedBy,
		CredsSource:         entry.CredsSource,
		RoleARN:             entry.RoleARN,
		AddedBy:             entry.AddedBy,
	}
	// Always set Labels to a non-nil map when labels are provided, so
	// the emitted YAML carries `labels: { ... }` rather than `labels: null`.
	// When entry.Labels is nil/empty, omit the field entirely — the
	// reader treats absent labels and `labels: []` and `labels: {}`
	// identically (config.parseLabels returns an empty map for all three).
	if len(entry.Labels) > 0 {
		newEntry.Labels = copyLabels(entry.Labels)
	}
	spec.Clusters = append(spec.Clusters, newEntry)

	return saveKeepingHeader(data, spec)
}

// RemoveClusterEntry removes the named cluster from the spec. Returns an
// error when the cluster is not found (caller contract preserved).
func RemoveClusterEntry(data []byte, name string) ([]byte, error) {
	spec, err := models.LoadManagedClusters(data)
	if err != nil {
		return nil, fmt.Errorf("RemoveClusterEntry: %w", err)
	}

	filtered := spec.Clusters[:0]
	found := false
	for _, c := range spec.Clusters {
		if c.Name == name {
			found = true
			continue
		}
		filtered = append(filtered, c)
	}
	if !found {
		return nil, &ClusterNotInFileError{Name: name}
	}
	spec.Clusters = filtered

	return saveKeepingHeader(data, spec)
}

// ClusterNotInFileError means the cluster has no entry in
// managed-clusters.yaml. Its text is Sharko's own, so an answer may carry
// it as it is; the type lets a caller tell it from a file that does not
// parse, whose error quotes lines of the file.
type ClusterNotInFileError struct {
	Name string
}

func (e *ClusterNotInFileError) Error() string {
	return fmt.Sprintf("cluster %q not found in managed-clusters.yaml", e.Name)
}

// EnableAddonLabel sets addonName to the canonical "enabled" value
// (models.LabelEnabled) in the labels block of the given cluster. This is
// the value the live ArgoCD ApplicationSet selector + GetEnabledAddons
// require for the addon to deploy.
func EnableAddonLabel(data []byte, clusterName, addonName string) ([]byte, error) {
	return setClusterAddonLabel(data, clusterName, addonName, models.LabelEnabled)
}

// DisableAddonLabel sets addonName to the canonical "disabled" value
// (models.LabelDisabled) in the labels block of the given cluster.
func DisableAddonLabel(data []byte, clusterName, addonName string) ([]byte, error) {
	return setClusterAddonLabel(data, clusterName, addonName, models.LabelDisabled)
}

// setClusterAddonLabel is the shared implementation behind Enable / Disable.
// Replaces the legacy setAddonLabel byte-level scanner.
func setClusterAddonLabel(data []byte, clusterName, addonName, value string) ([]byte, error) {
	spec, err := models.LoadManagedClusters(data)
	if err != nil {
		return nil, fmt.Errorf("setClusterAddonLabel: %w", err)
	}

	found := false
	for i := range spec.Clusters {
		if spec.Clusters[i].Name != clusterName {
			continue
		}
		found = true
		labels := normaliseLabels(spec.Clusters[i].Labels)
		labels[addonName] = value
		spec.Clusters[i].Labels = labels
		break
	}
	if !found {
		return nil, &ClusterNotInFileError{Name: clusterName}
	}

	return saveKeepingHeader(data, spec)
}

// UpdateClusterSecretPath sets or clears the secretPath field for a
// cluster entry. Empty secretPath removes the field (yaml omitempty);
// non-empty sets/replaces it. Returns an error when the cluster is not
// found.
func UpdateClusterSecretPath(data []byte, clusterName, secretPath string) ([]byte, error) {
	spec, err := models.LoadManagedClusters(data)
	if err != nil {
		return nil, fmt.Errorf("UpdateClusterSecretPath: %w", err)
	}

	found := false
	for i := range spec.Clusters {
		if spec.Clusters[i].Name != clusterName {
			continue
		}
		found = true
		spec.Clusters[i].SecretPath = secretPath
		break
	}
	if !found {
		return nil, &ClusterNotInFileError{Name: clusterName}
	}

	return saveKeepingHeader(data, spec)
}

// loadOrBootstrap parses an existing managed-clusters.yaml body or
// returns an empty spec when the body is empty / whitespace-only.
// SaveManagedClusters will emit the full envelope on save.
func loadOrBootstrap(data []byte) (models.ManagedClustersSpec, error) {
	if len(trimSpace(data)) == 0 {
		return models.ManagedClustersSpec{}, nil
	}
	return models.LoadManagedClusters(data)
}

// trimSpace is a byte-level whitespace check that avoids allocating a
// string just to ask "is this body empty/whitespace?".
func trimSpace(data []byte) []byte {
	start := 0
	end := len(data)
	for start < end && isYAMLSpace(data[start]) {
		start++
	}
	for end > start && isYAMLSpace(data[end-1]) {
		end--
	}
	return data[start:end]
}

func isYAMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

// normaliseLabels converts the labels-field interface{} (which may be
// nil, a map[string]interface{} from yaml.Unmarshal, a map[string]string,
// or the legacy []interface{} sentinel for empty-array) into a fresh
// map[string]string suitable for in-place mutation + remarshal.
//
// Mirrors internal/config.parseLabels — kept package-local rather than
// importing config because importing config from gitops would invert
// the dependency direction (config already loads via the same models).
func normaliseLabels(raw interface{}) map[string]string {
	if raw == nil {
		return map[string]string{}
	}
	switch v := raw.(type) {
	case models.ClusterLabels:
		// V2-cleanup-22: ManagedClusterEntry.Labels is now the named
		// models.ClusterLabels (underlying map[string]string). A type switch
		// does not match the named type against the unnamed map case, so it
		// gets its own arm.
		out := make(map[string]string, len(v))
		for k, val := range v {
			out[k] = val
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(v))
		for k, val := range v {
			out[k] = val
		}
		return out
	case map[string]interface{}:
		out := make(map[string]string, len(v))
		for k, val := range v {
			out[k] = fmt.Sprintf("%v", val)
		}
		return out
	case []interface{}:
		// Legacy `labels: []` empty-array sentinel.
		return map[string]string{}
	default:
		return map[string]string{}
	}
}

// copyLabels duplicates a map so writes to the returned map cannot
// mutate the caller's. Used by AddClusterEntry to take ownership of
// the caller's label map.
func copyLabels(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// saveKeepingHeader renders spec and puts back the comment lines that sat
// at the very top of the file before (the plain-English header Sharko
// writes when it creates the file, or the owner's own notes). Rendering
// alone dropped them, so the first adopt or take over removed the header
// for good (episode 3 dry run, finding 12).
//
// Only the top comment block is kept: comments further down are attached
// to entries yaml re-renders, and are out of reach here. Comment lines the
// rendered file already starts with (the schema line) are not doubled, and
// no blank line is added.
func saveKeepingHeader(data []byte, spec models.ManagedClustersSpec) ([]byte, error) {
	out, err := models.SaveManagedClusters(spec)
	if err != nil {
		return nil, err
	}
	return keepLeadingComments(data, out), nil
}

// keepLeadingComments returns updated with the leading "#" lines of before
// that updated does not already open with put back in front, in order. An
// older schema line from before is dropped when updated opens with its own,
// so the file never carries two schema lines that disagree (EP3 dry run
// round R, R13).
func keepLeadingComments(before, updated []byte) []byte {
	oldLead := leadingCommentLines(before)
	if len(oldLead) == 0 {
		return updated
	}
	have := map[string]struct{}{}
	newHasSchema := false
	for _, l := range leadingCommentLines(updated) {
		have[l] = struct{}{}
		if isSchemaLine(l) {
			newHasSchema = true
		}
	}
	var head strings.Builder
	for _, l := range oldLead {
		if _, dup := have[l]; dup {
			continue
		}
		if newHasSchema && isSchemaLine(l) {
			continue
		}
		head.WriteString(l)
		head.WriteByte('\n')
	}
	if head.Len() == 0 {
		return updated
	}
	return append([]byte(head.String()), updated...)
}

// isSchemaLine reports whether a comment line is a yaml-language-server
// schema line.
func isSchemaLine(line string) bool {
	return strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "#")), "yaml-language-server:")
}

// leadingCommentLines returns the lines at the top of data that start with
// "#", stopping at the first line that does not.
func leadingCommentLines(data []byte) []string {
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimRight(line, "\r")
		if !strings.HasPrefix(strings.TrimSpace(trimmed), "#") {
			break
		}
		out = append(out, trimmed)
	}
	return out
}
