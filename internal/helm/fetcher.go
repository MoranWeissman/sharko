package helm

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/MoranWeissman/sharko/internal/credsafe"
)

// maxIndexBytes is the most of a chart repository's index.yaml Sharko reads.
// The orchestrator tells people this number (ChartIndexMaxSizeText); keep the
// two the same.
const maxIndexBytes = 10 * 1024 * 1024

// ErrIndexTooLarge is returned when a chart repository's index.yaml is bigger
// than maxIndexBytes. Trying again does not help, so callers say so instead
// of "try again in a moment".
var ErrIndexTooLarge = errors.New("the chart index is bigger than 10 MB, the most Sharko reads")

// ErrIndexNeedsLogin matches (errors.Is) an IndexStatusError for a 401 or a
// 403: the chart repository wants a sign-in, or does not let Sharko in.
// Sharko cannot sign in to a chart repository, so trying again does not help.
var ErrIndexNeedsLogin = errors.New("the chart repository asks for a sign-in")

// IndexStatusError is a chart repository answering its index.yaml with a
// status other than 200. Its text is the same one this error always had, so
// code that matched the text keeps working.
type IndexStatusError struct {
	StatusCode int
}

func (e *IndexStatusError) Error() string {
	return fmt.Sprintf("fetching index returned status %d", e.StatusCode)
}

// Is makes errors.Is(err, ErrIndexNeedsLogin) true for a 401 or a 403.
func (e *IndexStatusError) Is(target error) bool {
	return target == ErrIndexNeedsLogin &&
		(e.StatusCode == http.StatusUnauthorized || e.StatusCode == http.StatusForbidden)
}

// IndexParseError is a chart repository's index.yaml that is not valid YAML.
// Its text is the one this error always had ("parsing index: " and the YAML
// error), which quotes the index itself, so an answer names the kind of
// failure by this TYPE and never repeats the text.
type IndexParseError struct {
	Err error
}

func (e *IndexParseError) Error() string { return "parsing index: " + e.Err.Error() }
func (e *IndexParseError) Unwrap() error { return e.Err }

// IndexRequestError is a request for a chart repository's index.yaml that
// could not be built or did not complete. Its text is Sharko's own words with
// credsafe.PlainFailureReason's plain reason, never the address, so an answer
// may repeat it.
type IndexRequestError struct {
	msg string
}

func (e *IndexRequestError) Error() string { return e.msg }

// ErrVersionNotFound matches (errors.Is) the error FetchValues and
// FetchChart return when the chart repository was read and does not list the
// version asked for. It is the caller's mistake, not a repository failure.
var ErrVersionNotFound = errors.New("the chart repository does not list this version")

// versionNotFoundError keeps the text this error always had, so code and
// tests that read the text keep working, and adds ErrVersionNotFound.
type versionNotFoundError struct{ version, chart string }

func (e *versionNotFoundError) Error() string {
	return fmt.Sprintf("version %s not found for chart %s", e.version, e.chart)
}

func (e *versionNotFoundError) Is(target error) bool { return target == ErrVersionNotFound }

// ErrChartNotInIndex matches (errors.Is) the error ListVersions, and
// everything built on it, returns when the chart repository was read and its
// index.yaml has no entry for the chart. Callers pick their answer with
// errors.Is, never by the error's words.
var ErrChartNotInIndex = errors.New("the chart repository does not list this chart")

// chartNotInIndexError keeps the text this error always had, so logs read the
// same, and adds ErrChartNotInIndex.
type chartNotInIndexError struct{ chart string }

func (e *chartNotInIndexError) Error() string {
	return fmt.Sprintf("chart %q not found in repo", e.chart)
}

func (e *chartNotInIndexError) Is(target error) bool { return target == ErrChartNotInIndex }

// ErrOCIVersionCheckUnsupported is returned by ListVersions (and anything
// built on it) for an oci:// repo URL. Classic Helm repos publish a plain
// HTTP index.yaml; OCI registries don't — listing tags there needs the
// registry's own API plus, for a private registry, real credentials. v4
// wave 1 Story 3.3 ("internal addons") requires this to degrade gracefully
// — an internal addon is commonly a private OCI chart, and version
// checking must show "unknown", never error. Full registry-aware version
// checking (with credentials) is Story 3.4's job; this sentinel is the line
// that story's work slots in behind. Callers that want the graceful
// "unknown" UX check errors.Is(err, ErrOCIVersionCheckUnsupported) rather
// than treating this as a real failure.
var ErrOCIVersionCheckUnsupported = errors.New("version listing is not supported for oci:// registries without registry credentials")

// ChartVersion represents a version entry from a Helm repo index.
type ChartVersion struct {
	Version     string   `yaml:"version"`
	URLs        []string `yaml:"urls"`
	AppVersion  string   `yaml:"appVersion,omitempty"`
	Created     string   `yaml:"created,omitempty"`
	Description string   `yaml:"description,omitempty"`
	Icon        string   `yaml:"icon,omitempty"`
	// Deprecated mirrors the per-version `deprecated` field from index.yaml.
	// Charts mark a version as deprecated when it should not be used (e.g. a
	// CVE landed). Surfaced in the v1.21 Paste-URL validate response.
	Deprecated bool `yaml:"deprecated,omitempty"`
}

// repoIndex represents a Helm repository index.yaml.
type repoIndex struct {
	Entries map[string][]ChartVersion `yaml:"entries"`
}

// chartMetadata holds the fields we extract from Chart.yaml.
type chartMetadata struct {
	Sources []string `yaml:"sources"`
	Home    string   `yaml:"home"`
}

// Fetcher downloads Helm chart values.yaml for comparison.
// Includes in-memory caching to avoid redundant downloads.
//
// A Fetcher is safe to share between goroutines. Long-lived shared ones exist
// on live paths — internal/api/catalog_versions.go keeps a package-level one
// behind the chart-versions endpoint, internal/service/upgrade.go holds one for
// the life of the service, and cmd/sharko/serve.go hands one to the catalog
// freshness scheduler — so two HTTP requests routinely land in the same Fetcher
// at the same time. Before the lock below, that produced
// "fatal error: concurrent map writes", which is an unrecoverable runtime abort:
// it kills the process, not the request. Sharko runs as a single instance with
// sessions in an in-memory map, so one such crash signs every user out.
type Fetcher struct {
	client *http.Client

	// mu guards the three cache maps below, and nothing else. It is held
	// ONLY across a map read or a map write — never across an HTTP request,
	// YAML parsing or archive extraction, all of which happen unlocked
	// between a released read lock and the write lock that stores the
	// result. Two callers asking for the same cold entry at the same moment
	// will therefore both fetch it, and the second store simply wins. That
	// is the intended trade: a duplicate download costs one request, while
	// holding a lock across a network round trip would serialise every
	// caller behind the slowest repository.
	mu          sync.RWMutex
	indexCache  map[string]*repoIndex // key: repoURL
	valuesCache map[string]string     // key: repoURL/chart/resolved-version
	// The two archive caches are keyed on the version the repo index
	// PUBLISHES, not on the spelling the caller pinned — see
	// resolveChartVersion. "1.16.3" and "v1.16.3" against a v-prefixed
	// index therefore share one entry and one download.
	chartCache map[string]*chartMetadata // key: repoURL/chart/resolved-version
	// schemaCache holds each chart version's values.schema.json; a chart
	// that has none is stored with found=false, so it is not downloaded
	// again to learn that.
	schemaCache map[string]cachedSchema // key: repoURL/chart/resolved-version
}

type cachedSchema struct {
	data  []byte
	found bool
}

// NewFetcher creates a new Helm chart fetcher with caching. Every fetch it
// makes goes through ChartRepoHTTPClient: the same address check a typed
// address gets, with private networks let through only when the install
// allows them (chartRepos.allowPrivateNetworks).
func NewFetcher() *Fetcher {
	return NewFetcherWithClient(ChartRepoHTTPClient())
}

// NewFetcherWithClient is NewFetcher with the HTTP client given by the caller.
// Shipping code passes one of the guarded clients from internal/security: a
// typed address from a viewer gets security.GuardedClient() even when the
// install allows private networks. Tests pass a plain client to reach a
// server on this machine; TestFetcherClients_ShippingCodeUsesGuardedClients
// holds shipping code to the guarded ones. A nil client means the one
// NewFetcher uses.
func NewFetcherWithClient(client *http.Client) *Fetcher {
	if client == nil {
		client = ChartRepoHTTPClient()
	}
	return &Fetcher{
		client:      client,
		indexCache:  make(map[string]*repoIndex),
		valuesCache: make(map[string]string),
		chartCache:  make(map[string]*chartMetadata),
		schemaCache: make(map[string]cachedSchema),
	}
}

// getIndex fetches and caches the repo index.
func (f *Fetcher) getIndex(ctx context.Context, repoURL string) (*repoIndex, error) {
	// Sharko never dials an address it would not save. Every other method on
	// this type reaches the network through here — ListVersions and
	// ListCharts call it directly, FindNearestVersion, FetchValues and
	// fetchChartYAML go through ListVersions — so this one check is what
	// makes "never connect using that address" true for all of them, rather
	// than a check each caller has to remember.
	//
	// It runs before the cache lookup as well as before the request: a
	// refused address must never come back from a cache slot either.
	if err := credsafe.ValidateSupportedRepoURL(repoURL); err != nil {
		return nil, err
	}

	f.mu.RLock()
	idx, ok := f.indexCache[repoURL]
	f.mu.RUnlock()
	if ok {
		return idx, nil
	}

	// OCI registries (helm 3.8+ oci:// charts, e.g. Karpenter or a private
	// in-house registry) don't publish an index.yaml over HTTP — there is
	// nothing at "<oci-url>/index.yaml" to fetch, so don't try. Return the
	// distinguishable sentinel instead of a confusing network/parse error;
	// callers that want "unknown" rather than a hard failure check
	// errors.Is(err, ErrOCIVersionCheckUnsupported).
	if strings.HasPrefix(repoURL, "oci://") {
		return nil, ErrOCIVersionCheckUnsupported
	}

	indexURL := strings.TrimRight(repoURL, "/") + "/index.yaml"
	req, err := http.NewRequestWithContext(ctx, "GET", indexURL, nil)
	if err != nil {
		// Never "%w" on either of these (BF12). net/http hands back a
		// *url.Error, which prints the address it was given: on the build
		// with nothing masked at all, on the send with only the password
		// half of any user information hidden. The address here is a chart
		// repository, which is credential material — it is routinely
		// written https://<token>@host/org/repo — and these errors do not
		// stay inside the process: several handlers put them straight into
		// an API reply with writeError(err.Error()).
		return nil, &IndexRequestError{msg: fmt.Sprintf("the chart index request could not be built (%s)",
			credsafe.PlainFailureReason(err))}
	}

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, &IndexRequestError{msg: fmt.Sprintf("the chart index request did not complete (%s)",
			credsafe.PlainFailureReason(err))}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, &IndexStatusError{StatusCode: resp.StatusCode}
	}

	// One byte more than the limit is read, so an index that is too big is
	// told apart from one that is exactly the limit. A cut-off index used
	// to go on to the parse below: it either failed with a confusing parse
	// error, or — cut at the end of a line — parsed fine with the newest
	// versions missing, so a version that IS published was called "not
	// found".
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxIndexBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading index: %w", err)
	}
	if len(body) > maxIndexBytes {
		return nil, fmt.Errorf("reading index: %w", ErrIndexTooLarge)
	}

	var parsed repoIndex
	if err := yaml.Unmarshal(body, &parsed); err != nil {
		return nil, &IndexParseError{Err: err}
	}

	// The parsed index is filled in completely BEFORE it is published here,
	// and nothing ever writes to it again. That is what makes it safe for
	// ListVersions to hand the same Entries slice to every caller without
	// copying it: the slice, its backing array and the map holding it are
	// all write-once, and the Unlock/RLock pair below and above is the
	// happens-before edge that guarantees a reader sees a finished object.
	// Every consumer was checked for mutation — nine call sites plus the
	// FreshnessSnapshot the slice escapes into — and none sorts it, assigns
	// through an index, or writes a field; the two that sort build a fresh
	// slice first. Cloning would be churn with nothing behind it.
	f.mu.Lock()
	f.indexCache[repoURL] = &parsed
	f.mu.Unlock()
	return &parsed, nil
}

// ListVersions returns available versions for a chart from the repo index.
func (f *Fetcher) ListVersions(ctx context.Context, repoURL, chartName string) ([]ChartVersion, error) {
	idx, err := f.getIndex(ctx, repoURL)
	if err != nil {
		return nil, err
	}

	versions, ok := idx.Entries[chartName]
	if !ok {
		return nil, &chartNotInIndexError{chart: chartName}
	}

	return versions, nil
}

// ListCharts returns the chart names listed under entries: in a Helm repo's
// index.yaml. v1.21 QA Bundle 1: lets the manual "Add Addon" flow show a
// chart-name dropdown after the operator validates the repo URL.
func (f *Fetcher) ListCharts(ctx context.Context, repoURL string) ([]string, error) {
	idx, err := f.getIndex(ctx, repoURL)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(idx.Entries))
	for name := range idx.Entries {
		if name == "" {
			continue
		}
		out = append(out, name)
	}
	// Stable order so cache hits and replays are deterministic.
	sort.Strings(out)
	return out, nil
}

// FindNearestVersion finds the closest available version to the target version.
// It searches for versions with the same major.minor and a lower patch, then
// falls back to the closest minor version within the same major.
// Returns empty string if no suitable fallback is found.
func (f *Fetcher) FindNearestVersion(ctx context.Context, repoURL, chartName, targetVersion string) (string, error) {
	versions, err := f.ListVersions(ctx, repoURL, chartName)
	if err != nil {
		return "", err
	}

	targetParts := parseVersion(targetVersion)
	if targetParts == nil {
		return "", nil
	}

	// Pass 1: Find highest patch within same major.minor that is <= target patch.
	var bestSameMajorMinor string
	var bestPatch int = -1
	for _, v := range versions {
		parts := parseVersion(v.Version)
		if parts == nil {
			continue
		}
		if parts[0] == targetParts[0] && parts[1] == targetParts[1] && parts[2] < targetParts[2] {
			if parts[2] > bestPatch {
				bestPatch = parts[2]
				bestSameMajorMinor = v.Version
			}
		}
	}
	if bestSameMajorMinor != "" {
		return bestSameMajorMinor, nil
	}

	// Pass 2: Find highest version within same major that is < target minor.
	var bestSameMajor string
	var bestMinor int = -1
	var bestMinorPatch int = -1
	for _, v := range versions {
		parts := parseVersion(v.Version)
		if parts == nil {
			continue
		}
		if parts[0] == targetParts[0] && parts[1] < targetParts[1] {
			if parts[1] > bestMinor || (parts[1] == bestMinor && parts[2] > bestMinorPatch) {
				bestMinor = parts[1]
				bestMinorPatch = parts[2]
				bestSameMajor = v.Version
			}
		}
	}
	return bestSameMajor, nil
}

// parseVersion extracts [major, minor, patch] from a version string like "1.16.3" or "v1.16.3".
// Returns nil if parsing fails.
func parseVersion(version string) []int {
	v := strings.TrimPrefix(version, "v")
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 3 {
		return nil
	}
	result := make([]int, 3)
	for i, p := range parts {
		// Strip pre-release suffix (e.g., "3-beta.1" -> "3")
		numStr := p
		for j, ch := range p {
			if ch < '0' || ch > '9' {
				numStr = p[:j]
				break
			}
		}
		n := 0
		for _, ch := range numStr {
			n = n*10 + int(ch-'0')
		}
		result[i] = n
	}
	return result
}

// altVersionSpelling returns the one other spelling of a chart version that
// Sharko will accept: the same string with a single leading lowercase "v"
// added if it has none, or removed if it has exactly one.
//
// The remove direction is guarded: it returns false rather than dropping a
// leading "v" when what follows is another "v" or nothing at all. "vv1.2.3" is
// the case that matters — dropping one "v" would turn it into "v1.2.3", a
// DIFFERENT version string, and Sharko must not quietly fetch a version nobody
// pinned.
//
// The add direction validates nothing, because it does not need to: prefixing
// anything that does not already start with a lowercase "v" produces a string
// that either names a real index entry or misses. "V1.2.3" becomes "vV1.2.3",
// which no sane index publishes, so the request is refused — a capital "V"
// never reaches "v1.2.3", and no case folding happens anywhere on this path.
func altVersionSpelling(requested string) (string, bool) {
	if requested == "" {
		return "", false
	}
	if rest, hadV := strings.CutPrefix(requested, "v"); hadV {
		// One leading "v", with something after it that is not another
		// "v". Anything else is not a plain spelling of a version.
		if rest == "" || strings.HasPrefix(rest, "v") {
			return "", false
		}
		return rest, true
	}
	return "v" + requested, true
}

// pickChartVersion returns the index entry whose version string is exactly
// want and that actually has somewhere to download from. Entries Sharko cannot
// download are skipped and the scan continues, because there is nothing to
// fetch for them.
//
// "Cannot download" means two things, and it has to mean both. An entry with no
// urls: list is the obvious one. An entry whose urls: list holds an empty
// string is the other, and it is the one that is easy to lose: the code this
// replaced used the URL string itself as its not-found sentinel, so
// `chartURL == ""` caught both states at once for free. Checking only the
// length brings back a hit with an empty download address, which the
// relative-URL join in the callers turns into the repository ROOT — Sharko
// issues an HTTP GET it should never make and reports
// "decompressing: gzip: invalid header" instead of refusing cleanly.
//
// Only URLs[0] is checked because only URLs[0] is ever used.
func pickChartVersion(versions []ChartVersion, want string) *ChartVersion {
	for i := range versions {
		if versions[i].Version != want {
			continue
		}
		if len(versions[i].URLs) == 0 || versions[i].URLs[0] == "" {
			continue
		}
		return &versions[i]
	}
	return nil
}

// resolveChartVersion picks the download URL for a requested chart version
// out of a repo index's entry list, and reports which spelling of the
// version the index actually publishes.
//
// The matching rule, in full:
//
//  1. The requested string, exactly.
//  2. Only if that finds nothing: the same string with one leading
//     lowercase "v" added or removed (see altVersionSpelling).
//
// That is all of it. Chart repositories disagree about the leading "v" —
// the jetstack index publishes cert-manager as "v1.16.3" and carries no
// bare "1.16.x" entry at all — so an addon pinned to "1.16.3" used to miss
// the lookup and fail the request outright. Nothing else is attempted: no
// nearest-version selection (FindNearestVersion is a separate call the
// upgrade checker makes deliberately, and it must stay unreachable from
// here), no case folding, and prerelease and build suffixes ride along
// untouched, so "1.2.3-rc.1" never resolves to "1.2.3".
//
// FetchValues and fetchChartYAML both go through this one function. They
// used to carry a byte-identical copy of the strict-equality loop each,
// which is how the bare-version miss came to exist in two places at once.
//
// The returned resolved version is what both caches are keyed on, so the
// two spellings of a version share a single cache entry and a single
// download rather than fetching the same archive twice.
func resolveChartVersion(versions []ChartVersion, requested string) (resolved, chartURL string, ok bool) {
	// An empty pin resolves to nothing, ever. Without this, a malformed index
	// entry whose own version: field is empty would match it, and Sharko would
	// download an arbitrary archive for a version nobody wrote down. Most API
	// handlers reject an empty version with a 400 first, but two paths hand
	// one straight through: internal/orchestrator/catalog_ops.go passes
	// entry.Version from the catalog file, and internal/ai/tools.go passes
	// whatever the model put in a tool argument.
	if requested == "" {
		return "", "", false
	}
	if hit := pickChartVersion(versions, requested); hit != nil {
		return hit.Version, hit.URLs[0], true
	}
	if alt, hasAlt := altVersionSpelling(requested); hasAlt {
		if hit := pickChartVersion(versions, alt); hit != nil {
			return hit.Version, hit.URLs[0], true
		}
	}
	return "", "", false
}

// FetchValues downloads a chart archive and extracts values.yaml.
func (f *Fetcher) FetchValues(ctx context.Context, repoURL, chartName, version string) (string, error) {
	// The index is read BEFORE the values cache is consulted, because the
	// cache key holds the version the index publishes rather than the
	// spelling this caller happened to use. That costs no extra network
	// traffic on a repeat call — indexCache holds the parsed index for the
	// life of the process — and it means getIndex's address check now runs
	// on every FetchValues, including ones a cache hit used to skip.
	versions, err := f.ListVersions(ctx, repoURL, chartName)
	if err != nil {
		return "", err
	}

	resolvedVersion, chartURL, ok := resolveChartVersion(versions, version)
	if !ok {
		return "", &versionNotFoundError{version: version, chart: chartName}
	}

	cacheKey := repoURL + "/" + chartName + "/" + resolvedVersion
	f.mu.RLock()
	cached, hit := f.valuesCache[cacheKey]
	f.mu.RUnlock()
	if hit {
		return cached, nil
	}

	// Handle relative URLs
	if !strings.HasPrefix(chartURL, "http") {
		chartURL = strings.TrimRight(repoURL, "/") + "/" + chartURL
	}

	// Download the .tgz
	req, err := http.NewRequestWithContext(ctx, "GET", chartURL, nil)
	if err != nil {
		// Address-free, same reason as getIndex above (BF12).
		return "", fmt.Errorf("the chart download request could not be built (%s)",
			credsafe.PlainFailureReason(err))
	}

	resp, err := f.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("the chart download did not complete (%s)",
			credsafe.PlainFailureReason(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("chart download returned %d", resp.StatusCode)
	}

	// Extract values.yaml from tar.gz
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return "", fmt.Errorf("decompressing: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("reading tar: %w", err)
		}

		// values.yaml is typically at {chartName}/values.yaml
		if strings.HasSuffix(header.Name, "/values.yaml") || header.Name == "values.yaml" {
			data, err := io.ReadAll(io.LimitReader(tr, 5*1024*1024))
			if err != nil {
				return "", fmt.Errorf("reading values.yaml: %w", err)
			}
			result := string(data)
			// Write lock taken here and nowhere earlier: the download and
			// the tar walk above ran unlocked.
			f.mu.Lock()
			f.valuesCache[cacheKey] = result
			f.mu.Unlock()
			return result, nil
		}
	}

	return "", fmt.Errorf("values.yaml not found in chart archive")
}

// FetchValuesSchema downloads a chart archive and returns the chart's own
// values.schema.json (the one next to its Chart.yaml, not a subchart's).
// found is false, with no error, when the chart has none. An upgrade uses it
// to check a values file before it opens a pull request.
func (f *Fetcher) FetchValuesSchema(ctx context.Context, repoURL, chartName, version string) (schema []byte, found bool, err error) {
	versions, err := f.ListVersions(ctx, repoURL, chartName)
	if err != nil {
		return nil, false, err
	}
	resolvedVersion, chartURL, ok := resolveChartVersion(versions, version)
	if !ok {
		return nil, false, &versionNotFoundError{version: version, chart: chartName}
	}

	cacheKey := repoURL + "/" + chartName + "/" + resolvedVersion
	f.mu.RLock()
	cached, hit := f.schemaCache[cacheKey]
	f.mu.RUnlock()
	if hit {
		return cached.data, cached.found, nil
	}

	if !strings.HasPrefix(chartURL, "http") {
		chartURL = strings.TrimRight(repoURL, "/") + "/" + chartURL
	}
	req, err := http.NewRequestWithContext(ctx, "GET", chartURL, nil)
	if err != nil {
		return nil, false, fmt.Errorf("the chart download request could not be built (%s)",
			credsafe.PlainFailureReason(err))
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("the chart download did not complete (%s)",
			credsafe.PlainFailureReason(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("chart download returned %d", resp.StatusCode)
	}

	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return nil, false, fmt.Errorf("decompressing: %w", err)
	}
	defer gz.Close()

	result := cachedSchema{}
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false, fmt.Errorf("reading tar: %w", err)
		}
		if isTopLevelChartFile(header.Name, "values.schema.json") {
			data, err := io.ReadAll(io.LimitReader(tr, 5*1024*1024))
			if err != nil {
				return nil, false, fmt.Errorf("reading values.schema.json: %w", err)
			}
			result = cachedSchema{data: data, found: true}
			break
		}
	}
	f.mu.Lock()
	f.schemaCache[cacheKey] = result
	f.mu.Unlock()
	return result.data, result.found, nil
}

// isTopLevelChartFile reports whether an archive entry is the chart's own
// file of that name: "name" or "<chart>/name", never "<chart>/charts/sub/name".
func isTopLevelChartFile(entry, name string) bool {
	entry = strings.TrimPrefix(entry, "./")
	if entry == name {
		return true
	}
	parts := strings.Split(entry, "/")
	return len(parts) == 2 && parts[1] == name
}

// fetchChartYAML downloads the chart archive and extracts Chart.yaml metadata.
// Results are cached per repoURL/chartName/resolved-version (15-minute
// effective TTL via process lifetime).
func (f *Fetcher) fetchChartYAML(ctx context.Context, repoURL, chartName, version string) (*chartMetadata, error) {
	// Index first, then the cache — same reason as FetchValues above: the
	// cache key carries the version the index publishes, not the spelling
	// the caller used.
	versions, err := f.ListVersions(ctx, repoURL, chartName)
	if err != nil {
		return nil, err
	}

	resolvedVersion, chartURL, ok := resolveChartVersion(versions, version)
	if !ok {
		return nil, &versionNotFoundError{version: version, chart: chartName}
	}

	cacheKey := repoURL + "/" + chartName + "/" + resolvedVersion
	f.mu.RLock()
	cached, hit := f.chartCache[cacheKey]
	f.mu.RUnlock()
	if hit {
		return cached, nil
	}

	if !strings.HasPrefix(chartURL, "http") {
		chartURL = strings.TrimRight(repoURL, "/") + "/" + chartURL
	}

	req, err := http.NewRequestWithContext(ctx, "GET", chartURL, nil)
	if err != nil {
		// Address-free, same reason as getIndex above (BF12).
		return nil, fmt.Errorf("the chart download request could not be built (%s)",
			credsafe.PlainFailureReason(err))
	}

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the chart download did not complete (%s)",
			credsafe.PlainFailureReason(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("chart download returned %d", resp.StatusCode)
	}

	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("decompressing: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading tar: %w", err)
		}

		// Chart.yaml is at <chart-name>/Chart.yaml
		if strings.HasSuffix(header.Name, "/Chart.yaml") || header.Name == "Chart.yaml" {
			data, err := io.ReadAll(io.LimitReader(tr, 1*1024*1024))
			if err != nil {
				return nil, fmt.Errorf("reading Chart.yaml: %w", err)
			}
			var meta chartMetadata
			if err := yaml.Unmarshal(data, &meta); err != nil {
				return nil, fmt.Errorf("parsing Chart.yaml: %w", err)
			}
			// Same as FetchValues: the write lock covers the store only.
			// meta is finished before it is published and never written
			// again, so the pointer handed to every later caller is safe
			// to read without a lock.
			f.mu.Lock()
			f.chartCache[cacheKey] = &meta
			f.mu.Unlock()
			return &meta, nil
		}
	}

	return nil, fmt.Errorf("Chart.yaml not found in chart archive")
}

// extractGitHubRepoFromURL extracts "owner/repo" from a GitHub URL.
// Accepts https://github.com/owner/repo, https://github.com/owner/repo.git,
// and URLs with additional path segments. Returns "" if not a GitHub URL.
func extractGitHubRepoFromURL(rawURL string) string {
	if !strings.Contains(rawURL, "github.com/") {
		return ""
	}
	// Strip scheme + host
	idx := strings.Index(rawURL, "github.com/")
	if idx < 0 {
		return ""
	}
	path := rawURL[idx+len("github.com/"):]
	parts := strings.SplitN(path, "/", 3)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	repo := strings.TrimSuffix(parts[1], ".git")
	// Strip any trailing query/fragment
	if i := strings.IndexAny(repo, "?#"); i >= 0 {
		repo = repo[:i]
	}
	return parts[0] + "/" + repo
}

// releaseNotesNoRepo is what FetchReleaseNotes says when it finds no GitHub
// repository for the chart.
const releaseNotesNoRepo = "Release notes not available (no GitHub repository found for this chart)."

// githubAPIBase is where the GitHub releases are read from.
const githubAPIBase = "https://api.github.com"

// Release notes across a jump over many versions (LO-07). One GitHub call
// lists the releases. At most maxReleaseNotesShown of them are shown, newest
// first, each cut at maxReleaseNoteBody, and no more than
// maxReleaseNotesTotal in all, so the page and the AI prompt stay readable.
const (
	maxReleaseNotesShown = 10
	maxReleaseNoteBody   = 3000
	maxReleaseNotesTotal = 15000
	// maxReleaseListBytes caps the one list answer. A list cut off at the
	// cap does not parse, and Sharko asks for the newest release alone.
	maxReleaseListBytes = 5 << 20
	// releaseListPerPage is the most releases GitHub gives in one answer.
	releaseListPerPage = 100
)

// githubRelease is one release as the GitHub API returns it.
type githubRelease struct {
	TagName string `json:"tag_name"`
	Name    string `json:"name"`
	Body    string `json:"body"`
	Draft   bool   `json:"draft"`
}

// githubRepoFor finds the GitHub repository whose releases describe this
// chart: Chart.yaml sources[], then Chart.yaml home, then guessGitHubRepo.
// "" means none was found.
func (f *Fetcher) githubRepoFor(ctx context.Context, repoURL, chartName, version string) string {
	var githubRepo string
	if meta, err := f.fetchChartYAML(ctx, repoURL, chartName, version); err == nil {
		// sources[] first
		for _, src := range meta.Sources {
			if r := extractGitHubRepoFromURL(src); r != "" {
				githubRepo = r
				break
			}
		}
		// home fallback
		if githubRepo == "" {
			if r := extractGitHubRepoFromURL(meta.Home); r != "" {
				githubRepo = r
			}
		}
	}
	if githubRepo == "" {
		githubRepo = guessGitHubRepo(repoURL, chartName)
	}
	return githubRepo
}

// releaseTagsFor is the tags a release of this chart version may carry:
// {chartName}-{version}, v{version}, {version}.
func releaseTagsFor(chartName, version string) []string {
	return []string{
		chartName + "-" + version,
		"v" + version,
		version,
	}
}

// FetchReleaseNotes tries to get release notes for a chart version.
// Precedence: Chart.yaml sources[] → Chart.yaml home → guessGitHubRepo heuristic.
func (f *Fetcher) FetchReleaseNotes(ctx context.Context, repoURL, chartName, version string) (string, error) {
	// This method carries on after fetchChartYAML fails — it falls back to
	// guessing a GitHub repository from the address — so it cannot rely on
	// getIndex's refusal having stopped it. Same rule, asked again here, not
	// a second rule.
	if err := credsafe.ValidateSupportedRepoURL(repoURL); err != nil {
		return "", err
	}

	githubRepo := f.githubRepoFor(ctx, repoURL, chartName, version)
	if githubRepo == "" {
		return releaseNotesNoRepo, nil
	}
	if notes, ok := f.fetchOneRelease(ctx, githubRepo, chartName, version); ok {
		return notes, nil
	}
	return releaseNotesNotFound(version, githubRepo), nil
}

func releaseNotesNotFound(version, githubRepo string) string {
	return "Release notes not found for version " + version + " (tried GitHub releases for " + githubRepo + ")."
}

// fetchOneRelease asks GitHub for the release of one version, trying each
// tag spelling in turn. It returns the notes in the one-release shape
// ("Release: name (tag)", a blank line, the body).
func (f *Fetcher) fetchOneRelease(ctx context.Context, githubRepo, chartName, version string) (string, bool) {
	for _, tag := range releaseTagsFor(chartName, version) {
		notes, err := f.fetchGitHubRelease(ctx, githubRepo, tag)
		if err == nil && notes != "" {
			// Cut long notes to keep the page and the AI prompt readable.
			return cutReleaseNoteBody(notes), true
		}
	}
	return "", false
}

// FetchReleaseNotesBetween gets the release notes of every chart version
// after fromVersion, up to and including toVersion, newest first (LO-07: a
// jump over many versions used to show only the newest release).
//
// A jump of one version, or an empty fromVersion, gives exactly what
// FetchReleaseNotes gives for toVersion. Otherwise the notes start with one
// sentence that says how many of the versions in the jump are shown.
func (f *Fetcher) FetchReleaseNotesBetween(ctx context.Context, repoURL, chartName, fromVersion, toVersion string) (string, error) {
	if err := credsafe.ValidateSupportedRepoURL(repoURL); err != nil {
		return "", err
	}
	between := f.versionsBetween(ctx, repoURL, chartName, fromVersion, toVersion)
	if len(between) <= 1 {
		return f.FetchReleaseNotes(ctx, repoURL, chartName, toVersion)
	}

	githubRepo := f.githubRepoFor(ctx, repoURL, chartName, toVersion)
	if githubRepo == "" {
		return releaseNotesNoRepo, nil
	}

	// One call for the whole list. A version with no release, or with an
	// empty one, is left out and counted as not shown.
	var entries []string
	if releases, err := f.listGitHubReleases(ctx, githubRepo); err == nil {
		byTag := make(map[string]githubRelease, len(releases))
		for _, r := range releases {
			if r.Draft || r.Body == "" {
				continue
			}
			byTag[r.TagName] = r
		}
		for _, v := range between {
			for _, tag := range releaseTagsFor(chartName, v) {
				if r, ok := byTag[tag]; ok {
					entries = append(entries, formatReleaseEntry(r))
					break
				}
			}
		}
	}
	if len(entries) == 0 {
		// The list could not be read, or holds none of these versions (it
		// gives the newest releases only). Ask for the newest one alone.
		one, ok := f.fetchOneRelease(ctx, githubRepo, chartName, toVersion)
		if !ok {
			return releaseNotesNotFound(toVersion, githubRepo), nil
		}
		entries = []string{"## " + one}
	}

	var shown []string
	used := 0
	for _, e := range entries {
		if len(shown) == maxReleaseNotesShown || used+len(e) > maxReleaseNotesTotal {
			break
		}
		shown = append(shown, e)
		used += len(e)
	}
	if len(shown) == 0 {
		shown = entries[:1]
	}

	return releaseNotesHeader(len(shown), len(between), fromVersion, toVersion, githubRepo) +
		"\n\n" + strings.Join(shown, "\n\n"), nil
}

// releaseNotesHeader is the sentence that opens the release notes of a jump
// over more than one version.
func releaseNotesHeader(shown, total int, fromVersion, toVersion, githubRepo string) string {
	if shown >= total && total == 2 {
		return fmt.Sprintf("Release notes for both versions after %s, up to %s, newest first.",
			fromVersion, toVersion)
	}
	if shown >= total {
		return fmt.Sprintf("Release notes for all %d versions after %s, up to %s, newest first.",
			total, fromVersion, toVersion)
	}
	return fmt.Sprintf("Release notes for %d of the %d versions after %s, up to %s, newest first. "+
		"For the others, see the [releases on GitHub](https://github.com/%s/releases).",
		shown, total, fromVersion, toVersion, githubRepo)
}

// formatReleaseEntry is one release in a list of several: a heading, then
// the body cut at maxReleaseNoteBody.
func formatReleaseEntry(r githubRelease) string {
	return fmt.Sprintf("## Release: %s (%s)\n\n%s", r.Name, r.TagName, cutReleaseNoteBody(r.Body))
}

// cutReleaseNoteBody cuts text longer than maxReleaseNoteBody bytes and says
// so. The cut never lands inside a character (PRE-UP-7): a cut at the byte
// count alone could split a character that takes more than one byte (an
// accented letter, an emoji) in half, and the page showed a broken character
// where the notes stopped.
func cutReleaseNoteBody(text string) string {
	if len(text) <= maxReleaseNoteBody {
		return text
	}
	end := maxReleaseNoteBody
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + "\n... (truncated)"
}

// versionsBetween lists the chart versions the repository index publishes
// after fromVersion, up to and including toVersion, newest first. A
// pre-release is left out unless toVersion is one. nil when the index cannot
// be read or either end is not a version Sharko can compare.
func (f *Fetcher) versionsBetween(ctx context.Context, repoURL, chartName, fromVersion, toVersion string) []string {
	from, okFrom := parseChartSemver(fromVersion)
	to, okTo := parseChartSemver(toVersion)
	if !okFrom || !okTo || compareChartSemver(from, to) >= 0 {
		return nil
	}
	versions, err := f.ListVersions(ctx, repoURL, chartName)
	if err != nil {
		return nil
	}
	type found struct {
		spelling string
		v        chartSemver
	}
	var out []found
	seen := map[chartSemver]bool{}
	for _, cv := range versions {
		v, ok := parseChartSemver(cv.Version)
		if !ok || seen[v] {
			continue
		}
		if v.pre != "" && to.pre == "" {
			continue
		}
		if compareChartSemver(v, from) <= 0 || compareChartSemver(v, to) > 0 {
			continue
		}
		seen[v] = true
		out = append(out, found{cv.Version, v})
	}
	sort.SliceStable(out, func(i, j int) bool { return compareChartSemver(out[i].v, out[j].v) > 0 })
	spellings := make([]string, len(out))
	for i, x := range out {
		spellings[i] = x.spelling
	}
	return spellings
}

// chartSemver is a chart version read as major.minor.patch with an optional
// pre-release part. Build metadata ("+...") is dropped.
type chartSemver struct {
	major, minor, patch int
	pre                 string
}

func parseChartSemver(version string) (chartSemver, bool) {
	var v chartSemver
	s := strings.TrimPrefix(version, "v")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	if i := strings.IndexByte(s, '-'); i >= 0 {
		v.pre = s[i+1:]
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return v, false
	}
	nums := [3]int{}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		nums[i] = n
	}
	v.major, v.minor, v.patch = nums[0], nums[1], nums[2]
	return v, true
}

// compareChartSemver is -1, 0 or 1. A release is newer than any pre-release
// of the same numbers; two pre-releases compare as text.
func compareChartSemver(a, b chartSemver) int {
	for _, d := range [3]int{a.major - b.major, a.minor - b.minor, a.patch - b.patch} {
		if d < 0 {
			return -1
		}
		if d > 0 {
			return 1
		}
	}
	switch {
	case a.pre == b.pre:
		return 0
	case a.pre == "":
		return 1
	case b.pre == "":
		return -1
	}
	return strings.Compare(a.pre, b.pre)
}

// listGitHubReleases reads the newest releases of a GitHub repository in one
// call.
func (f *Fetcher) listGitHubReleases(ctx context.Context, repo string) ([]githubRelease, error) {
	var releases []githubRelease
	path := fmt.Sprintf("/repos/%s/releases?per_page=%d", repo, releaseListPerPage)
	if err := f.githubAPIGet(ctx, path, maxReleaseListBytes, &releases); err != nil {
		return nil, err
	}
	return releases, nil
}

func (f *Fetcher) fetchGitHubRelease(ctx context.Context, repo, tag string) (string, error) {
	var release githubRelease
	if err := f.githubAPIGet(ctx, fmt.Sprintf("/repos/%s/releases/tags/%s", repo, tag), maxReleaseListBytes, &release); err != nil {
		return "", err
	}
	if release.Body == "" {
		return "", fmt.Errorf("empty release body")
	}
	return fmt.Sprintf("Release: %s (%s)\n\n%s", release.Name, release.TagName, release.Body), nil
}

// githubAPIGet reads one GitHub API answer into out, reading no more than
// limit bytes of it.
func (f *Fetcher) githubAPIGet(ctx context.Context, path string, limit int64, out interface{}) error {
	req, err := http.NewRequestWithContext(ctx, "GET", githubAPIBase+path, nil)
	if err != nil {
		// Address-free, same reason as getIndex above (BF12). The host is
		// a literal here, but the repository and tag in the path are not,
		// and the rule is about the whole address.
		return fmt.Errorf("the release-notes request could not be built (%s)",
			credsafe.PlainFailureReason(err))
	}
	req.Header.Set("Accept", "application/vnd.github.v3+json")

	resp, err := f.client.Do(req)
	if err != nil {
		return fmt.Errorf("the release-notes request did not complete (%s)",
			credsafe.PlainFailureReason(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return fmt.Errorf("GitHub returned %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, limit)).Decode(out); err != nil {
		return fmt.Errorf("parsing GitHub release: %w", err)
	}
	return nil
}

// guessGitHubRepo maps common Helm repo URLs to GitHub repos.
func guessGitHubRepo(repoURL, chartName string) string {
	// Known mappings
	mappings := map[string]string{
		"https://helm.datadoghq.com":                          "DataDog/helm-charts",
		"https://argoproj.github.io/argo-helm":                "argoproj/argo-helm",
		"https://charts.jetstack.io":                          "cert-manager/cert-manager",
		"https://kedacore.github.io/charts":                   "kedacore/charts",
		"https://charts.external-secrets.io":                  "external-secrets/external-secrets",
		"https://kyverno.github.io/kyverno":                   "kyverno/kyverno",
		"https://istio-release.storage.googleapis.com/charts": "istio/istio",
		"https://kubernetes-sigs.github.io/external-dns":      "kubernetes-sigs/external-dns",
		"https://pileus-cloud.github.io/charts":               "pileus-cloud/charts",
	}

	for prefix, repo := range mappings {
		if strings.HasPrefix(repoURL, prefix) {
			return repo
		}
	}

	// Try to extract from GitHub Pages pattern: https://org.github.io/repo
	if strings.Contains(repoURL, ".github.io/") {
		parts := strings.SplitN(strings.TrimPrefix(repoURL, "https://"), "/", 3)
		if len(parts) >= 2 {
			org := strings.TrimSuffix(parts[0], ".github.io")
			repo := strings.TrimRight(parts[1], "/")
			return org + "/" + repo
		}
	}

	return ""
}

// HasVersion answers one question: does this chart repository publish this
// exact chart version?
//
// It uses the same matching rule every download in this file uses
// (resolveChartVersion: the string as written, then the same string with one
// leading "v" added or removed), so "the check said yes" and "the download
// works" can never disagree. resolved is the spelling the repository
// publishes.
//
// The three outcomes are kept apart on purpose, because a person has to be
// told three different things:
//
//   - found == true: the version is there.
//   - found == false, err == nil: Sharko read the repository and the version
//     is not in it. That is the caller's mistake (a typo, "abc", a version
//     that was never released).
//   - err != nil: Sharko could not read the repository at all. Nothing is
//     known about the version, so nobody should be told the version is
//     wrong. An oci:// address answers ErrOCIVersionCheckUnsupported here.
func (f *Fetcher) HasVersion(ctx context.Context, repoURL, chartName, version string) (resolved string, found bool, err error) {
	versions, err := f.ListVersions(ctx, repoURL, chartName)
	if err != nil {
		return "", false, err
	}
	resolved, _, ok := resolveChartVersion(versions, version)
	return resolved, ok, nil
}
