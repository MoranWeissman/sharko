package install

import (
	"reflect"
	"testing"
)

func TestClustersToDelete(t *testing.T) {
	owned := map[string]string{ClusterLabel: ClusterLabelValue}
	all := []Cluster{
		{Name: "sharko-inst-123-hub", Labels: owned},                                    // ours: deleted
		{Name: "sharko-inst-123-spoke1", Labels: owned},                                 // ours: deleted
		{Name: "sharko-inst-nolabel", Labels: nil},                                      // right name, no label: kept
		{Name: "sharko-inst-wronglabel", Labels: map[string]string{ClusterLabel: "no"}}, // label not true: kept
		{Name: "my-cluster", Labels: owned},                                             // label but another name: kept
		{Name: "sharko-play-x", Labels: nil},                                            // the playground: kept
		{Name: "sharko-play-hub", Labels: owned},                                        // playground name, even with the label: kept
		{Name: "sharko-e2e-mgmt-1", Labels: map[string]string{"e2e.sharko.dev/test": "true"}},
		{Name: "ep3-hub", Labels: nil},
		{Name: "appset-test", Labels: nil},
	}
	got := ClustersToDelete(all)
	want := []string{"sharko-inst-123-hub", "sharko-inst-123-spoke1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ClustersToDelete = %v, want %v", got, want)
	}
	if got := ClustersToDelete(nil); len(got) != 0 {
		t.Fatalf("ClustersToDelete(nil) = %v, want nothing", got)
	}
}
