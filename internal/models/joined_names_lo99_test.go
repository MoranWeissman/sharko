package models

import (
	"reflect"
	"testing"
)

// LO-99: "written by an adopt or a take over" used to be guessed from an
// entry with no credsSource and no secretPath. An old entry Sharko
// registered before credsSource existed looks the same, and then a
// different connection with that name was taken over with no pull
// request. Now adopt and take over write their own mark on the entry
// (addedBy), and only that mark counts.
func TestJoinedNames_ReadsOnlyTheAddedByMark_LO99(t *testing.T) {
	spec := ManagedClustersSpec{Clusters: []ManagedClusterEntry{
		{Name: "adopted", AddedBy: EntryAddedByAdopt},
		{Name: "taken-over", AddedBy: EntryAddedByTakeover},
		{Name: "old-registered"}, // no credsSource, no secretPath, no mark
		{Name: "registered", SecretPath: "registered", CredsSource: "secret-kubeconfig"},
	}}
	got := spec.JoinedNames()
	want := []string{"adopted", "taken-over"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("JoinedNames() = %v, want %v", got, want)
	}
}

// The mark survives a save and a load of managed-clusters.yaml.
func TestAddedBy_RoundTrips_LO99(t *testing.T) {
	data, err := SaveManagedClusters(ManagedClustersSpec{Clusters: []ManagedClusterEntry{
		{Name: "legacy-1", AddedBy: EntryAddedByAdopt},
	}})
	if err != nil {
		t.Fatal(err)
	}
	spec, err := LoadManagedClusters(data)
	if err != nil {
		t.Fatalf("a file with addedBy does not load (schema?): %v\n%s", err, data)
	}
	if len(spec.Clusters) != 1 || spec.Clusters[0].AddedBy != EntryAddedByAdopt {
		t.Fatalf("addedBy lost on the way: %+v", spec.Clusters)
	}
}
