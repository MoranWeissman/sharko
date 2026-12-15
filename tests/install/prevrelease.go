package install

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// UsersOwnedSince is the first Sharko version that keeps users and passwords
// in objects it makes itself, not in the chart (PR #41). A previous release
// below it takes the "legacy" rows of the upgrade test, and one at or above it
// takes the "owned" rows. docs/site/operator/upgrading-and-rollback.md says
// the same version in its "From 4.2.0 Sharko keeps them" sentence, and
// TestUsersOwnedSinceMatchesDocs makes sure the two cannot drift apart.
const UsersOwnedSince = "4.2.0"

var plainTagRe = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

type semver [3]int

func parsePlain(tag string) (semver, bool) {
	m := plainTagRe.FindStringSubmatch(tag)
	if m == nil {
		return semver{}, false
	}
	var v semver
	for i := 0; i < 3; i++ {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, true
}

func (a semver) less(b semver) bool {
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// PickPrevious returns the highest plain vX.Y.Z tag (no -rc, no suffix) that is
// not the candidate's own tag. candidateTag is "" on pull request and nightly
// runs: there the candidate is a dev build, so no tag is its own. On the
// release lane it is the tag being released: that tag exists in Git but is not
// published yet, so it must be skipped.
func PickPrevious(tags []string, candidateTag string) (string, error) {
	var best semver
	bestTag := ""
	for _, t := range tags {
		t = strings.TrimSpace(t)
		v, ok := parsePlain(t)
		if !ok || (candidateTag != "" && t == candidateTag) {
			continue
		}
		if bestTag == "" || best.less(v) {
			best, bestTag = v, t
		}
	}
	if bestTag == "" {
		return "", fmt.Errorf("there is no earlier release tag to upgrade from. Checked %d tag(s); only plain vX.Y.Z tags count", len(tags))
	}
	return bestTag, nil
}

// SortTags is for messages: the plain tags, highest first.
func SortTags(tags []string) []string {
	var out []string
	for _, t := range tags {
		if _, ok := parsePlain(strings.TrimSpace(t)); ok {
			out = append(out, strings.TrimSpace(t))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := parsePlain(out[i])
		b, _ := parsePlain(out[j])
		return b.less(a)
	})
	return out
}

// OwnsUsers says whether the previous release already keeps users and
// passwords in objects Sharko makes itself (the "owned" rows), or still keeps
// them in the chart (the "legacy" rows).
func OwnsUsers(prevTag string) (bool, error) {
	p, ok := parsePlain(prevTag)
	if !ok {
		return false, fmt.Errorf("%q is not a plain vX.Y.Z tag", prevTag)
	}
	b, ok := parsePlain("v" + UsersOwnedSince)
	if !ok {
		return false, fmt.Errorf("UsersOwnedSince %q is not X.Y.Z", UsersOwnedSince)
	}
	return !p.less(b), nil
}

// PrevReleaseCannotBePulled is the sentence the test fails with when the last
// release cannot be pulled.
func PrevReleaseCannotBePulled(prev string) string {
	return fmt.Sprintf("The last release %s cannot be pulled. A user upgrading from it would fail here too.", prev)
}

// BoundarySentence is the start of the docs sentence that names the first
// version where Sharko keeps users itself.
const BoundarySentence = "From 4.2.0 Sharko keeps them"

// docsBoundaryVersion reads upgrading-and-rollback.md and returns the version
// its "From X.Y.Z Sharko keeps them" sentence names.
func docsBoundaryVersion() (string, error) {
	_, file, _, _ := runtime.Caller(0)
	page := filepath.Join(filepath.Dir(file), "..", "..", "docs", "site", "operator", "upgrading-and-rollback.md")
	b, err := os.ReadFile(page) // #nosec G304 -- a fixed docs page, found from this source file's own location
	if err != nil {
		return "", err
	}
	re := regexp.MustCompile(`From (\d+\.\d+\.\d+) Sharko keeps them`)
	m := re.FindStringSubmatch(strings.Join(strings.Fields(string(b)), " "))
	if m == nil {
		return "", fmt.Errorf("docs/site/operator/upgrading-and-rollback.md no longer has the sentence \"From X.Y.Z Sharko keeps them\". The upgrade test uses it to know which release keeps users itself")
	}
	return m[1], nil
}
