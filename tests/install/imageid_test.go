package install

import (
	"archive/tar"
	"bytes"
	"testing"
)

func archive(t *testing.T, manifest string) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	_ = tw.WriteHeader(&tar.Header{Name: "other", Size: 1, Mode: 0o600})
	_, _ = tw.Write([]byte("x"))
	_ = tw.WriteHeader(&tar.Header{Name: "manifest.json", Size: int64(len(manifest)), Mode: 0o600})
	_, _ = tw.Write([]byte(manifest))
	_ = tw.Close()
	return &b
}

func TestSameImage(t *testing.T) {
	cfg, idx := "aaaa1111", "bbbb2222"
	// Classic store: Docker Id is the config digest.
	if !sameImage("sha256:"+cfg, "sha256:"+cfg, cfg) {
		t.Error("classic store: same image must match")
	}
	// Containerd store: Docker Id is the index digest, the node has the config digest.
	if !sameImage("sha256:"+cfg, "sha256:"+idx, cfg) {
		t.Error("containerd store: same image must match through the config digest")
	}
	// A stale image with the same tag.
	if sameImage("sha256:cccc3333", "sha256:"+idx, cfg) {
		t.Error("a different image must not match")
	}
	if sameImage("", "", "") || sameImage("sha256:", "sha256:") {
		t.Error("empty ids must never match")
	}
}

func TestConfigDigestFromArchive(t *testing.T) {
	for name, m := range map[string]string{
		"classic": `[{"Config":"aaaa1111.json","RepoTags":["x"]}]`,
		"oci":     `[{"Config":"blobs/sha256/aaaa1111","RepoTags":["x"]}]`,
	} {
		if got := configDigestFromArchive(archive(t, m)); got != "aaaa1111" {
			t.Errorf("%s: got %q", name, got)
		}
	}
	if got := configDigestFromArchive(archive(t, `[]`)); got != "" {
		t.Errorf("empty manifest: got %q", got)
	}
	if got := configDigestFromArchive(bytes.NewReader(nil)); got != "" {
		t.Errorf("empty archive: got %q", got)
	}
}
