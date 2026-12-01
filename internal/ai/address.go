package ai

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/MoranWeissman/sharko/internal/security"
)

// address.go: which addresses Sharko will call for an AI provider.
//
// THE RULE (2026-11-26, pre-release fix round, story C):
//
//  1. Only an admin can make Sharko call an AI address at all. Saving the AI
//     settings and both test calls (POST /ai/test-config, POST /ai/test) are
//     admin only.
//  2. An address in a private network or on the local machine IS allowed.
//     That is where a self-hosted provider lives: the Ollama the chart can
//     deploy sits on a cluster-internal address, and a laptop setup uses
//     localhost:11434. Blocking those would break the feature.
//  3. Link-local addresses (169.254.0.0/16 and fe80::/10) are never called,
//     for anybody. That range is where cloud machines serve their own
//     settings and short-lived cloud keys, and no AI provider lives there.
//     A few clouds serve the same thing on one fixed address outside that
//     range: 168.63.129.16 (Azure), 100.100.100.200 (Alibaba Cloud), and
//     fd00:ec2::254 and fd00:ec2::23 (AWS over IPv6). Those exact addresses
//     are never called either (leftover LO-18, 2026-11-29).
//     An IPv6 address that carries an IPv4 address inside it (NAT64, 6to4,
//     ::a.b.c.d) is judged by that IPv4 address (MF-LAST 2, 2026-11-30).
//     The local-use NAT64 range 64:ff9b:1::/48 is never called, because
//     Sharko cannot tell which IPv4 address it leads to.
//     The same goes for the "no address" address and multicast. This is
//     checked on the typed address AND again at the moment of connecting, so
//     a name that resolves there, or a redirect that points there, is
//     stopped too.
//  4. An address may not carry a user name or password. The key goes in the
//     key field. (The Helm chart already refused this; now the API agrees.)
//  5. Whatever an address answers is never passed on word for word. See
//     provider_errors.go.
//  6. A typed address (the Ollama URL or the custom base URL) never goes
//     through a proxy set in the environment (HTTPS_PROXY and the like). The
//     check in rule 3 runs on the address Sharko connects to; through a proxy
//     that is the proxy, and the proxy would then call the refused address
//     for us (leftover LO-18). Only the fixed addresses of the hosted
//     providers (Claude, OpenAI, Gemini) may use that proxy, because a
//     network that only lets traffic out through a proxy needs it for them,
//     and nobody can type those addresses.

// Sentences for a refused address. They are shown to the admin as they are.
const (
	AddressNeedsHTTPSentence      = "The address must start with http:// or https://."
	AddressHasLoginSentence       = "Take the user name and password out of the address. If the provider needs a key, put it in the API key field."
	AddressNotAllowedSentence     = "Sharko does not call this address. Addresses that start with 169.254 or fe80:, and the cloud machine addresses 168.63.129.16, 100.100.100.200, fd00:ec2::254 and fd00:ec2::23, belong to the machine's own network setup, and no AI provider lives there."
	AddressCouldNotBeReadSentence = "Sharko could not read this address. Write it like http://ollama.example.com:11434."
)

// errBlockedAddress is what the connection attempt fails with when the
// address it is about to connect to is one Sharko never calls.
var errBlockedAddress = errors.New("address not allowed")

// cloudMachineAddresses are the fixed addresses where some clouds serve a
// machine's own settings and short-lived keys, outside the link-local range.
var cloudMachineAddresses = []net.IP{
	net.ParseIP("168.63.129.16"),   // Azure
	net.ParseIP("100.100.100.200"), // Alibaba Cloud
	net.ParseIP("fd00:ec2::254"),   // AWS, IPv6
	net.ParseIP("fd00:ec2::23"),    // AWS, IPv6
}

// neverCalled reports whether ip is in a range Sharko never calls for AI.
func neverCalled(ip net.IP) bool {
	if ip == nil {
		return true
	}
	for _, c := range cloudMachineAddresses {
		// Equal also matches the IPv4 address written as IPv6
		// (::ffff:168.63.129.16).
		if ip.Equal(c) {
			return true
		}
	}
	// An IPv4 address written inside an IPv6 address (NAT64 64:ff9b::/96,
	// 6to4 2002::/16, or ::a.b.c.d) gets the answer that IPv4 address gets,
	// the same reading the other address checks use (MF-LAST 2). On a
	// network with NAT64, 64:ff9b::a9fe:a9fe reaches 169.254.169.254. The
	// local machine and private networks stay allowed in any form (rule 2),
	// so 64:ff9b::7f00:1 is allowed like 127.0.0.1.
	if v4 := security.EmbeddedIPv4(ip); v4 != nil && neverCalled(v4) {
		return true
	}
	// The local-use NAT64 range (64:ff9b:1::/48) carries an IPv4 address
	// too, but where it sits depends on the network, so Sharko cannot tell
	// which IPv4 address it leads to. It could be 169.254.169.254, so it is
	// never called (MF review 2, finding 8).
	if security.InLocalUseNAT64(ip) {
		return true
	}
	return ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

// ValidateProviderAddress checks an address a person typed for a self-hosted
// provider (the Ollama URL or the custom base URL). The error text is one of
// the sentences above and is safe to show.
func ValidateProviderAddress(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New(AddressCouldNotBeReadSentence)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New(AddressNeedsHTTPSentence)
	}
	if u.User != nil {
		return errors.New(AddressHasLoginSentence)
	}
	host := u.Hostname()
	if host == "" {
		return errors.New(AddressCouldNotBeReadSentence)
	}
	if ip := net.ParseIP(host); ip != nil && neverCalled(ip) {
		return errors.New(AddressNotAllowedSentence)
	}
	return nil
}

// guardedTransport is the transport every AI call goes through. It is the
// default transport with one addition: just before a connection is opened, the
// real IP address is checked, and a never-called address is refused. Checking
// here, and not only on the typed text, covers a host name that resolves to
// such an address and a redirect that points at one.
func guardedTransport() http.RoundTripper {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return http.DefaultTransport
	}
	t := base.Clone()
	// Through a proxy, the address checked below would be the proxy's, not
	// the AI provider's. So only the hosted providers' fixed addresses may
	// use the proxy from the environment (rule 6).
	t.Proxy = func(req *http.Request) (*url.URL, error) {
		if !hostedProviderHosts[strings.ToLower(req.URL.Hostname())] {
			return nil, nil
		}
		return environmentProxy(req)
	}
	dialer := &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			return checkDialAddress(address)
		},
	}
	t.DialContext = dialer.DialContext
	return t
}

// hostedProviderHosts are the fixed addresses of the hosted providers. They
// are written in the code, never typed by anybody.
var hostedProviderHosts = map[string]bool{
	"api.anthropic.com":                 true,
	"api.openai.com":                    true,
	"generativelanguage.googleapis.com": true,
}

// environmentProxy is the proxy lookup from the environment. A test swaps it
// to name a proxy without changing the environment (the standard lookup
// reads the environment only once).
var environmentProxy = http.ProxyFromEnvironment

// checkDialAddress is the check run just before a connection is opened.
// address is the real "ip:port" about to be connected to, after any name was
// resolved. An address that cannot be read is refused.
func checkDialAddress(address string) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return errBlockedAddress
	}
	if neverCalled(net.ParseIP(host)) {
		return errBlockedAddress
	}
	return nil
}
