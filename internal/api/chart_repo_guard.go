// chart_repo_guard.go — the address check on a chart repository address an
// operator types into add-to-catalog, a catalog edit or the v3 add
// (leftover LO-20, 2026-11-29).
//
// Before this, a viewer's two check routes (GET /catalog/validate and
// GET /catalog/repo-charts) checked the typed address, and the routes that
// actually write it did not: an operator's add fetched index.yaml, Chart.yaml
// and the chart file from whatever address was typed, inside the cluster
// included. Now those routes run the same check first, and fetch through the
// guarded client, which checks every redirect and the real address at connect
// time.
//
// One Helm value (chartRepos.allowPrivateNetworks, the environment variable
// below) lets chart repositories inside a private network through, for
// operators and admins only. This machine, link-local (where the cloud
// machine serves its own settings and keys), the fixed cloud machine
// addresses, multicast and the "no address" address are never let through.
//
// Addresses that come from the catalog in Git (an upgrade, the changelog, the
// values editor, the version list) are not typed by the caller, and they get
// the same check (must-fix round AUTH-6): every fetch goes through
// catalogChartFetcher, which is helm.NewFetcher with the guarded client.
// Private networks are let through there only when the install allows them.
package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/helm"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/security"
)

// chartReposAllowPrivateEnv is set by the Helm value
// chartRepos.allowPrivateNetworks. "true" lets operators and admins type chart
// repository addresses inside a private network, and lets Sharko fetch from
// the ones in the catalog. internal/helm reads it.
const chartReposAllowPrivateEnv = helm.ChartReposAllowPrivateEnv

// CodeChartRepoAddressBlocked is the code of a 422 for a typed chart
// repository address Sharko does not fetch from.
const CodeChartRepoAddressBlocked = "chart_repo_address_blocked"

// Sentences for a refused chart repository address. %s is the address, shown
// only as far as credsafe can vouch for it.
const (
	ChartRepoPrivateNetworkSentence = "Sharko does not use the chart repository address %s, because it is inside a private network. Nothing was changed. If the repository really lives inside your network, whoever installed Sharko can allow that with the Helm value chartRepos.allowPrivateNetworks: true."
	ChartRepoNeverUsedSentence      = "Sharko never uses the chart repository address %s: it points at Sharko's own machine or at the machine's own network setup, and no chart repository lives there. Nothing was changed."
	ChartRepoNotOnHostListSentence  = "Sharko does not use the chart repository address %s, because its host is not on the list of hosts Sharko may fetch from. Nothing was changed. Whoever installed Sharko keeps that list."
)

// chartReposAllowPrivateNetworks reports whether the install lets chart
// repositories inside a private network through.
func chartReposAllowPrivateNetworks() bool {
	return helm.ChartReposAllowPrivateNetworks()
}

// chartRepoPrivateAllowedFor reports whether this caller may use a chart
// repository inside a private network: the install allows it AND the caller is
// an operator or an admin. A viewer never may.
func chartRepoPrivateAllowedFor(r *http.Request) bool {
	return chartReposAllowPrivateNetworks() && callerRole(r).AtLeast(authz.RoleOperator)
}

// thisMachineChartReposForTest lets a test serve a chart repository from this
// machine (an httptest server) through the add routes. Only tests set it, with
// allowThisMachineChartReposForTest, which turns it off again at the end of
// the test. Production code never sets it.
var thisMachineChartReposForTest atomic.Bool

// checkTypedChartRepoAddress runs the address check on a chart repository
// address the caller typed. It returns the sentence to answer with, or "" when
// the address may be used.
//
// Not refused here, on purpose:
//   - an oci:// address or anything else that is not http(s): it never goes
//     through these fetches, and the doors that check the address shape say
//     their own rule;
//   - an address the shape rule refuses: that door says the rule;
//   - a host name that does not resolve: the add goes on with its "could not
//     check the version" warning, as before. The fetch itself still runs
//     through the guarded client, so nothing inside is reached later.
func checkTypedChartRepoAddress(raw string, allowPrivate bool) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(raw)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return ""
	}
	if credsafe.ValidateSupportedRepoURL(raw) != nil {
		return ""
	}
	if thisMachineChartReposForTest.Load() {
		return ""
	}
	validate := security.ValidateExternalURL
	if allowPrivate {
		validate = security.ValidateExternalURLAllowingPrivateNetworks
	}
	err := validate(raw)
	if err == nil {
		return ""
	}
	return chartRepoRefusalSentence(raw, err)
}

// chartRepoRefusalSentence turns a refusal from the address check into the
// sentence for it, or "" for a refusal this check leaves to later steps.
func chartRepoRefusalSentence(raw string, err error) string {
	var s *security.SSRFError
	if !errors.As(err, &s) {
		return ""
	}
	shown := credsafe.SafeRepoURLPhrase(raw)
	switch {
	case s.Reason == "private_net":
		return fmt.Sprintf(ChartRepoPrivateNetworkSentence, shown)
	case s.Reason == "not_in_allowlist":
		return fmt.Sprintf(ChartRepoNotOnHostListSentence, shown)
	case s.Reason == "loopback", s.Reason == "link_local", s.Reason == "cloud_machine",
		s.Reason == "unspecified", s.Reason == "multicast", s.Reason == "invalid_ip":
		return fmt.Sprintf(ChartRepoNeverUsedSentence, shown)
	default:
		// malformed, host, scheme and "dns: ..." are not this check's to say.
		return ""
	}
}

// refuseBlockedChartRepos answers 422 chart_repo_address_blocked for the first
// typed address that may not be used, and reports whether it did.
func refuseBlockedChartRepos(w http.ResponseWriter, r *http.Request, addresses ...string) bool {
	allowPrivate := chartRepoPrivateAllowedFor(r)
	for _, a := range addresses {
		if sentence := checkTypedChartRepoAddress(a, allowPrivate); sentence != "" {
			writeCodedError(w, http.StatusUnprocessableEntity, CodeChartRepoAddressBlocked, sentence, nil)
			return true
		}
	}
	return false
}

// typedChartRepoFetcher is a fresh guarded fetcher for one request. Fresh on
// purpose: the helm fetcher keeps what it read for the life of the process,
// and a request-sized fetcher keeps nothing a later caller could be served.
func typedChartRepoFetcher(allowPrivate bool) *helm.Fetcher {
	if thisMachineChartReposForTest.Load() {
		return thisMachineChartFetcherForTest()
	}
	if allowPrivate {
		return helm.NewFetcherWithClient(security.GuardedClientAllowingPrivateNetworks())
	}
	return helm.NewFetcherWithClient(security.GuardedClient())
}

// catalogChartFetcher is a fresh fetcher for a chart repository address that
// comes from the catalog in Git, not from the caller: helm.NewFetcher, whose
// client checks the address, every redirect and the real address at connect
// time. Private networks are let through only when the install allows them,
// for every caller, because nobody typed the address in this request.
func catalogChartFetcher() *helm.Fetcher {
	if thisMachineChartReposForTest.Load() {
		return thisMachineChartFetcherForTest()
	}
	return helm.NewFetcher()
}

// thisMachineChartFetcherForTest is a fetcher with a plain client, for a test
// that serves a chart repository from this machine. It is only reached when a
// test set thisMachineChartReposForTest; internal/helm's
// TestFetcherClients_ShippingCodeUsesGuardedClients allows it here and
// nowhere else.
func thisMachineChartFetcherForTest() *helm.Fetcher {
	return helm.NewFetcherWithClient(&http.Client{})
}

// wireTypedChartChecks is wireChartChecks for a request whose chart
// repository address the caller may have typed: the same two lookups, made
// through the guarded client. The test seams win, as in wireChartChecks.
func (s *Server) wireTypedChartChecks(orch *orchestrator.Orchestrator, allowPrivate bool) {
	check := s.chartVersionCheckFn
	if check == nil {
		check = func(ctx context.Context, repoURL, chart, version string) (string, bool, bool, error) {
			return chartVersionExistsWith(ctx, typedChartRepoFetcher(allowPrivate), repoURL, chart, version)
		}
	}
	defaults := s.chartDefaultsFn
	if defaults == nil {
		defaults = func(ctx context.Context, repoURL, chart, version string) ([]byte, error) {
			return chartDefaultsWith(ctx, typedChartRepoFetcher(allowPrivate), repoURL, chart, version)
		}
	}
	// The values.schema.json check of a version move (catalog edit,
	// add-to-catalog of an addon already there) goes through the same
	// guarded client. It used to be left out, so those doors never ran
	// the check.
	schema := s.chartSchemaFn
	if schema == nil {
		schema = func(ctx context.Context, repoURL, chart, version string) ([]byte, bool, error) {
			fetchCtx, cancel := context.WithTimeout(ctx, chartValuesFetchTimeout)
			defer cancel()
			return typedChartRepoFetcher(allowPrivate).FetchValuesSchema(fetchCtx, repoURL, chart, version)
		}
		if s.chartDefaultsFn != nil {
			// A test stubbed the chart and said nothing about a schema.
			schema = noChartSchema
		}
	}
	orch.SetChartVersionCheck(check)
	orch.SetChartDefaultsFetcher(defaults)
	orch.SetChartSchemaFetcher(schema)
}

// typedRepoCheckFor picks the address check and the fetcher for the two check
// routes (GET /catalog/validate and GET /catalog/repo-charts), which any
// logged-in caller can use.
func typedRepoCheckFor(r *http.Request) (func(string) error, *helm.Fetcher) {
	if chartRepoPrivateAllowedFor(r) {
		return security.ValidateExternalURLAllowingPrivateNetworks, typedRepoFetcherPrivateOK
	}
	return security.ValidateExternalURL, typedRepoFetcher
}

// typedRepoRefusalMessage is the message of a refused address on the two
// check routes. An operator or an admin, who can go on to add the repository,
// gets the plain sentence, which names the Helm value when a private network
// is the reason. A viewer gets the short form as before: the setting would
// not change anything for them.
func typedRepoRefusalMessage(r *http.Request, repo string, err error) string {
	if callerRole(r).AtLeast(authz.RoleOperator) {
		if sentence := chartRepoRefusalSentence(repo, err); sentence != "" {
			return sentence
		}
	}
	return "this URL is not allowed: " + err.Error()
}
