package install

import (
	"archive/tar"
	"encoding/json"
	"io"
	"path"
	"strings"
)

// sameImage says whether the id the kind node reports for an image is the id
// of the image that was built. It never guesses: the node id has to equal one
// of the ids the build side knows for the image.
//
// Docker's own "Id" is not one fixed thing. With the classic image store it is
// the digest of the image config, which is what the kind node reports. With
// the containerd image store (GitHub's runners) it is the digest of the
// manifest or index, which the node never reports. So the build side gives
// every id it knows: the Docker Id and the config digest read out of the
// image archive. A stale image with the same tag has a different config, so
// it matches none of them.
func sameImage(nodeID string, builtIDs ...string) bool {
	n := strings.TrimPrefix(strings.TrimSpace(nodeID), "sha256:")
	if n == "" {
		return false
	}
	for _, b := range builtIDs {
		if b = strings.TrimPrefix(strings.TrimSpace(b), "sha256:"); b != "" && b == n {
			return true
		}
	}
	return false
}

// configDigestFromArchive reads the config digest of the image from the
// manifest.json of a `docker save` archive. Both archive shapes name the
// config blob by its digest: "<hex>.json" (classic) and
// "blobs/sha256/<hex>" (OCI layout, containerd store).
func configDigestFromArchive(r io.Reader) string {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err != nil {
			return ""
		}
		if h.Name != "manifest.json" {
			continue
		}
		var m []struct {
			Config string `json:"Config"`
		}
		if json.NewDecoder(io.LimitReader(tr, 1<<20)).Decode(&m) != nil || len(m) == 0 {
			return ""
		}
		return strings.TrimSuffix(path.Base(m[0].Config), ".json")
	}
}
