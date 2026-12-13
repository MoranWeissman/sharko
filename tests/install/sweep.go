package install

import "strings"

const (
	// ClusterPrefix starts the name of every kind cluster the suite makes.
	// The e2e suite uses "sharko-e2e", so neither suite sees the other's
	// clusters.
	ClusterPrefix = "sharko-inst-"
	// ClusterLabel is the node label that proves a cluster belongs to this
	// suite. A name alone is never enough to delete a cluster.
	ClusterLabel = "install.sharko.dev/test"
	// ClusterLabelValue is the value of ClusterLabel on the suite's nodes.
	ClusterLabelValue = "true"
)

// Cluster is what the sweep needs to know about one kind cluster: its name
// and the labels found on its nodes (merged, any node).
type Cluster struct {
	Name   string
	Labels map[string]string
}

// ClustersToDelete returns the names of the clusters the suite owns: the name
// starts with ClusterPrefix AND the label ClusterLabel is "true". Everything
// else is kept, whatever its name looks like. This is the only place that
// decides what the install suite may delete.
func ClustersToDelete(all []Cluster) []string {
	var out []string
	for _, c := range all {
		if strings.HasPrefix(c.Name, ClusterPrefix) && c.Labels[ClusterLabel] == ClusterLabelValue {
			out = append(out, c.Name)
		}
	}
	return out
}
