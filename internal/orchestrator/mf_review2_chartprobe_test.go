package orchestrator

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// mf_review2_chartprobe_test.go — MF review 2, finding 4.
//
// The init chart check fetches an anonymous token from the address the
// registry names. When that address did not parse, or the token answer was
// not JSON, the error carried the parser's own words (and the realm text the
// registry sent). That error is shown as-is on the init operation the
// wizard reads. Now it says what went wrong in Sharko's words.

const probeRefusalFmt = "could not confirm sharko-engine chart version 0.4.0 is published at ghcr.io/example-org: registry unreachable or timed out (%s) — init is refusing rather than open a pull request for a chart version nobody could verify exists; check network access to the registry and retry"

func TestProbeManifestAt_TokenAddressNotValid_SharkoWords(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="`+srv.URL+`/%zz",service="x"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	err := probeManifestAt(context.Background(), srv.URL, "org/sharko-engine", "0.4.0", "sharko-engine", "ghcr.io/example-org")
	if err == nil {
		t.Fatal("want a refusal when the token address does not parse")
	}
	want := strings.Replace(probeRefusalFmt, "%s", "the registry's token address is not a valid address", 1)
	if err.Error() != want {
		t.Errorf("got  %q\nwant %q", err.Error(), want)
	}
	for _, bad := range []string{"%zz", "parse ", "invalid URL escape", "realm", srv.URL} {
		if strings.Contains(err.Error(), bad) {
			t.Errorf("the refusal carries %q: %s", bad, err.Error())
		}
	}
}

func TestProbeManifestAt_TokenAnswerNotJSON_SharkoWords(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<html>proxy says zz-token-words</html>"))
			return
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="`+srv.URL+`/token",service="x"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	err := probeManifestAt(context.Background(), srv.URL, "org/sharko-engine", "0.4.0", "sharko-engine", "ghcr.io/example-org")
	if err == nil {
		t.Fatal("want a refusal when the token answer is not JSON")
	}
	want := strings.Replace(probeRefusalFmt, "%s", "the registry's token answer was not valid JSON", 1)
	if err.Error() != want {
		t.Errorf("got  %q\nwant %q", err.Error(), want)
	}
	for _, bad := range []string{"invalid character", "looking for beginning", "decoding token response", "zz-token-words"} {
		if strings.Contains(err.Error(), bad) {
			t.Errorf("the refusal carries %q: %s", bad, err.Error())
		}
	}
}
