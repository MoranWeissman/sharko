package orchestrator

import (
	"context"
	"testing"
)

func TestHasV3Markers(t *testing.T) {
	tests := []struct {
		name  string
		files map[string][]byte
		want  bool
	}{
		{"bootstrap chart", map[string][]byte{V3BootstrapMarkerPath: []byte("name: x\n")}, true},
		{"cluster registry", map[string][]byte{V3SecondaryMarkerPath: []byte("clusters: []\n")}, true},
		{"empty repo", map[string][]byte{}, false},
		{"v4 repo only", map[string][]byte{EnginePinPath: []byte("kind: Application\n")}, false},
		{"marker present but empty", map[string][]byte{V3BootstrapMarkerPath: {}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			git := newMockGitProvider()
			git.files = tt.files
			if got := HasV3Markers(context.Background(), git, "main"); got != tt.want {
				t.Errorf("HasV3Markers = %v, want %v", got, tt.want)
			}
		})
	}
}
