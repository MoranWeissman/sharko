package helm

// Story A of epic NO-LEFTOVERS-2026-11-29, item LO-07: for a jump over many
// versions, Analyze showed the release notes of the newest release only, and
// nothing said the others were left out.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

const notesChart = "podinfo"

// notesRepo is a chart repository whose Chart.yaml points at the GitHub
// repository example/podinfo, plus a stand-in for the GitHub API. The
// Fetcher's client sends api.github.com requests to the stand-in, so nothing
// leaves the machine.
type notesRepo struct {
	chartURL string
	mu       sync.Mutex
	ghPaths  []string
	// releases is what the list call answers, newest first, like GitHub.
	releases []githubRelease
	// listStatus, when not 0, is the status of the list call.
	listStatus int
}

func (r *notesRepo) githubCalls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.ghPaths...)
}

func notesChartArchive(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range map[string]string{
		notesChart + "/Chart.yaml":  "name: podinfo\nversion: 0.0.0\nsources:\n- https://github.com/example/podinfo\n",
		notesChart + "/values.yaml": "replicaCount: 1\n",
	} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// release is a published release of version v with a body naming it.
func release(v string) githubRelease {
	return githubRelease{TagName: v, Name: v, Body: "What changed in " + v + "."}
}

// startNotesRepo serves an index with the given chart versions (each with the
// same archive) and a GitHub stand-in answering with releases. It returns a
// Fetcher wired to both.
func startNotesRepo(t *testing.T, versions []string, releases []githubRelease) (*Fetcher, *notesRepo) {
	t.Helper()
	repo := &notesRepo{releases: releases}
	archive := notesChartArchive(t)
	var idx strings.Builder
	idx.WriteString("apiVersion: v1\nentries:\n  " + notesChart + ":\n")
	for _, v := range versions {
		fmt.Fprintf(&idx, "  - version: %q\n    urls:\n    - podinfo.tgz\n", v)
	}
	charts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.yaml":
			_, _ = w.Write([]byte(idx.String()))
		case "/podinfo.tgz":
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(charts.Close)
	repo.chartURL = charts.URL

	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		repo.mu.Lock()
		repo.ghPaths = append(repo.ghPaths, r.URL.RequestURI())
		status := repo.listStatus
		repo.mu.Unlock()
		if r.URL.Path == "/repos/example/podinfo/releases" {
			if status != 0 {
				w.WriteHeader(status)
				return
			}
			_ = json.NewEncoder(w).Encode(repo.releases)
			return
		}
		if tag, ok := strings.CutPrefix(r.URL.Path, "/repos/example/podinfo/releases/tags/"); ok {
			for _, rel := range repo.releases {
				if rel.TagName == tag {
					_ = json.NewEncoder(w).Encode(rel)
					return
				}
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(gh.Close)
	ghURL, _ := url.Parse(gh.URL)

	base := http.DefaultTransport
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "api.github.com" {
			req = req.Clone(req.Context())
			req.URL.Scheme = ghURL.Scheme
			req.URL.Host = ghURL.Host
			req.Host = ghURL.Host
		}
		return base.RoundTrip(req)
	})}
	return NewFetcherWithClient(client), repo
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFetchReleaseNotesBetween_AJumpOverFourVersions_ShowsAllFourNewestFirst(t *testing.T) {
	f, repo := startNotesRepo(t,
		[]string{"1.0.0", "1.1.0", "1.2.0", "1.3.0", "1.4.0", "1.5.0-rc.1", "1.5.0"},
		[]githubRelease{release("1.5.0"), release("1.5.0-rc.1"), release("1.4.0"), release("1.3.0"), release("1.2.0"), release("1.1.0"), release("1.0.0")})

	notes, err := f.FetchReleaseNotesBetween(context.Background(), repo.chartURL, notesChart, "1.0.0", "1.4.0")
	if err != nil {
		t.Fatal(err)
	}
	want := "Release notes for all 4 versions after 1.0.0, up to 1.4.0, newest first.\n\n" +
		"## Release: 1.4.0 (1.4.0)\n\nWhat changed in 1.4.0.\n\n" +
		"## Release: 1.3.0 (1.3.0)\n\nWhat changed in 1.3.0.\n\n" +
		"## Release: 1.2.0 (1.2.0)\n\nWhat changed in 1.2.0.\n\n" +
		"## Release: 1.1.0 (1.1.0)\n\nWhat changed in 1.1.0."
	if notes != want {
		t.Errorf("notes =\n%s\nwant\n%s", notes, want)
	}
	// The old answer: the newest release alone.
	if strings.HasPrefix(notes, "Release: 1.4.0") {
		t.Error("the notes of the versions in between are missing again")
	}
	// One call to GitHub for the whole jump.
	if calls := repo.githubCalls(); len(calls) != 1 || calls[0] != "/repos/example/podinfo/releases?per_page=100" {
		t.Errorf("GitHub calls = %v, want the one list call", calls)
	}
}

func TestFetchReleaseNotesBetween_SomeVersionsHaveNoRelease_SaysHowManyAreShown(t *testing.T) {
	f, repo := startNotesRepo(t,
		[]string{"1.0.0", "1.1.0", "1.2.0", "1.3.0", "1.4.0"},
		[]githubRelease{release("v1.4.0"), {TagName: "1.3.0", Name: "1.3.0", Body: ""}, {TagName: "1.2.0", Name: "1.2.0", Body: "draft", Draft: true}, release("podinfo-1.1.0")})

	notes, err := f.FetchReleaseNotesBetween(context.Background(), repo.chartURL, notesChart, "1.0.0", "1.4.0")
	if err != nil {
		t.Fatal(err)
	}
	wantHeader := "Release notes for 2 of the 4 versions after 1.0.0, up to 1.4.0, newest first. " +
		"For the others, see the [releases on GitHub](https://github.com/example/podinfo/releases)."
	if !strings.HasPrefix(notes, wantHeader+"\n\n") {
		t.Errorf("notes must open with\n%q\ngot\n%q", wantHeader, notes)
	}
	for _, want := range []string{"## Release: v1.4.0 (v1.4.0)", "## Release: podinfo-1.1.0 (podinfo-1.1.0)"} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes are missing %q:\n%s", want, notes)
		}
	}
	if strings.Contains(notes, "draft") {
		t.Errorf("a draft release is not published and must not be shown:\n%s", notes)
	}
}

func TestFetchReleaseNotesBetween_FifteenVersions_ShowsTheTenNewest(t *testing.T) {
	var versions []string
	var releases []githubRelease
	for i := 15; i >= 0; i-- {
		v := fmt.Sprintf("2.%d.0", i)
		versions = append(versions, v)
		releases = append(releases, release(v))
	}
	f, repo := startNotesRepo(t, versions, releases)

	notes, err := f.FetchReleaseNotesBetween(context.Background(), repo.chartURL, notesChart, "2.0.0", "2.15.0")
	if err != nil {
		t.Fatal(err)
	}
	wantHeader := "Release notes for 10 of the 15 versions after 2.0.0, up to 2.15.0, newest first. " +
		"For the others, see the [releases on GitHub](https://github.com/example/podinfo/releases)."
	if !strings.HasPrefix(notes, wantHeader+"\n\n") {
		t.Errorf("notes must open with\n%q\ngot\n%q", wantHeader, firstLine(notes))
	}
	if got := strings.Count(notes, "## Release: "); got != 10 {
		t.Errorf("%d releases shown, want 10", got)
	}
	if !strings.Contains(notes, "What changed in 2.6.0.") || strings.Contains(notes, "What changed in 2.5.0.") {
		t.Errorf("the ten newest (2.6.0 to 2.15.0) must be the ones shown:\n%s", notes)
	}
}

func TestFetchReleaseNotesBetween_LongReleases_StopAtTheTotalBudget(t *testing.T) {
	var versions []string
	var releases []githubRelease
	for i := 10; i >= 0; i-- {
		v := fmt.Sprintf("3.%d.0", i)
		versions = append(versions, v)
		releases = append(releases, githubRelease{TagName: v, Name: v, Body: strings.Repeat("x", 4000)})
	}
	f, repo := startNotesRepo(t, versions, releases)

	notes, err := f.FetchReleaseNotesBetween(context.Background(), repo.chartURL, notesChart, "3.0.0", "3.10.0")
	if err != nil {
		t.Fatal(err)
	}
	shown := strings.Count(notes, "## Release: ")
	if shown == 0 || shown >= 10 {
		t.Fatalf("%d releases shown; long releases must stop at the budget, before 10", shown)
	}
	wantHeader := fmt.Sprintf("Release notes for %d of the 10 versions after 3.0.0, up to 3.10.0, newest first. ", shown)
	if !strings.HasPrefix(notes, wantHeader) {
		t.Errorf("notes must open with %q, got %q", wantHeader, firstLine(notes))
	}
	if strings.Count(notes, "... (truncated)") != shown {
		t.Errorf("each release longer than %d characters is cut", maxReleaseNoteBody)
	}
	if len(notes) > maxReleaseNotesTotal+500 {
		t.Errorf("notes are %d characters, over the budget of %d", len(notes), maxReleaseNotesTotal)
	}
}

// A jump of one version reads exactly as before.
func TestFetchReleaseNotesBetween_OneVersion_IsTheOneRelease(t *testing.T) {
	f, repo := startNotesRepo(t, []string{"1.3.0", "1.4.0"}, []githubRelease{release("v1.4.0"), release("v1.3.0")})

	notes, err := f.FetchReleaseNotesBetween(context.Background(), repo.chartURL, notesChart, "1.3.0", "1.4.0")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Release: v1.4.0 (v1.4.0)\n\nWhat changed in v1.4.0."; notes != want {
		t.Errorf("notes = %q, want %q", notes, want)
	}
	if strings.Contains(notes, "Release notes for") {
		t.Errorf("one version needs no count: %q", notes)
	}
}

// When the list call fails, the newest release is still shown, and the count
// says the others are not.
func TestFetchReleaseNotesBetween_ListFails_ShowsTheNewestAndSaysSo(t *testing.T) {
	f, repo := startNotesRepo(t,
		[]string{"1.0.0", "1.1.0", "1.2.0"},
		[]githubRelease{release("v1.2.0"), release("v1.1.0")})
	repo.listStatus = http.StatusForbidden

	notes, err := f.FetchReleaseNotesBetween(context.Background(), repo.chartURL, notesChart, "1.0.0", "1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	want := "Release notes for 1 of the 2 versions after 1.0.0, up to 1.2.0, newest first. " +
		"For the others, see the [releases on GitHub](https://github.com/example/podinfo/releases).\n\n" +
		"## Release: v1.2.0 (v1.2.0)\n\nWhat changed in v1.2.0."
	if notes != want {
		t.Errorf("notes =\n%q\nwant\n%q", notes, want)
	}
}

func TestParseChartSemver_AndCompare(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"1.2.3", "1.2.3", 0},
		{"v1.2.3", "1.2.3", 0},
		{"1.10.0", "1.9.0", 1},
		{"1.2.3", "1.2.3-rc.1", 1},
		{"1.2.3-rc.1", "1.2.3-rc.2", -1},
		{"1.2.3+build.5", "1.2.3", 0},
	} {
		a, okA := parseChartSemver(tc.a)
		b, okB := parseChartSemver(tc.b)
		if !okA || !okB {
			t.Fatalf("%q / %q must parse", tc.a, tc.b)
		}
		if got := compareChartSemver(a, b); got != tc.want {
			t.Errorf("compare(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
	for _, bad := range []string{"", "1.2", "latest", "1.x.0", "1.2.3.4"} {
		if _, ok := parseChartSemver(bad); ok {
			t.Errorf("%q must not parse as a version", bad)
		}
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func TestReleaseNotesHeader_Sentences(t *testing.T) {
	for _, tc := range []struct {
		shown, total int
		want         string
	}{
		{2, 2, "Release notes for both versions after 1.0.0, up to 1.2.0, newest first."},
		{3, 3, "Release notes for all 3 versions after 1.0.0, up to 1.2.0, newest first."},
		{1, 2, "Release notes for 1 of the 2 versions after 1.0.0, up to 1.2.0, newest first. For the others, see the [releases on GitHub](https://github.com/example/podinfo/releases)."},
	} {
		if got := releaseNotesHeader(tc.shown, tc.total, "1.0.0", "1.2.0", "example/podinfo"); got != tc.want {
			t.Errorf("releaseNotesHeader(%d, %d) =\n  %q\nwant\n  %q", tc.shown, tc.total, got, tc.want)
		}
	}
}

// A pre-release between the two versions is not a version the clusters move
// over, so it is not counted.
func TestFetchReleaseNotesBetween_PreReleasesInBetween_AreNotCounted(t *testing.T) {
	f, repo := startNotesRepo(t,
		[]string{"1.0.0", "1.1.0-rc.1", "1.1.0", "1.2.0-beta.1", "1.2.0"},
		[]githubRelease{release("1.2.0"), release("1.2.0-beta.1"), release("1.1.0"), release("1.1.0-rc.1")})

	notes, err := f.FetchReleaseNotesBetween(context.Background(), repo.chartURL, notesChart, "1.0.0", "1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(notes, "Release notes for both versions after 1.0.0, up to 1.2.0, newest first.\n\n") {
		t.Errorf("notes must count 1.1.0 and 1.2.0 only, got %q", firstLine(notes))
	}
	if strings.Contains(notes, "-rc.1") || strings.Contains(notes, "-beta.1") {
		t.Errorf("pre-releases must not be shown:\n%s", notes)
	}
}
