package helm

import (
	"net/http"
	"os"
	"strings"

	"github.com/MoranWeissman/sharko/internal/security"
)

// ChartReposAllowPrivateEnv is set by the Helm value
// chartRepos.allowPrivateNetworks. "true" lets Sharko fetch from chart
// repositories inside a private network.
const ChartReposAllowPrivateEnv = "SHARKO_CHART_REPOS_ALLOW_PRIVATE"

// ChartReposAllowPrivateNetworks reports whether the install lets chart
// repositories inside a private network through.
func ChartReposAllowPrivateNetworks() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv(ChartReposAllowPrivateEnv)), "true")
}

// ChartRepoHTTPClient is the HTTP client for every fetch from a chart
// repository whose address is not typed by the caller: an address from the
// catalog in Git (an upgrade, the changelog, the values editor, the version
// list, the freshness check, the advisories). It is the same check a typed
// address gets (AUTH-6): every redirect and the real address at connect time
// are checked, and private networks are let through only when the install
// allows them. This machine, link-local and the cloud machine addresses are
// never let through.
//
// The address in the catalog is not proof it is safe. Anyone who can change
// the catalog in Git can write any address there, and the host name in it
// can start answering with an inside address at any time.
//
// SHARKO_URL_ALLOWLIST is the list of hosts a caller may type, so it does not
// apply here (security.UntypedAddressClient).
func ChartRepoHTTPClient() *http.Client {
	return security.UntypedAddressClient(ChartReposAllowPrivateNetworks())
}
