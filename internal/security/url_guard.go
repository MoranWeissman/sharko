// Package security holds cross-cutting hardening primitives shared across
// the Sharko codebase.
//
// url_guard.go — SSRF guard.
//
// Several Sharko endpoints take a user-supplied URL and fetch it server-side
// (e.g. /catalog/validate fetches `<repo>/index.yaml`). Without a guard, an
// authenticated operator could coax the server into hitting cluster-internal
// addresses (the K8s API, ArgoCD, the cloud-provider metadata service, other
// pods on the same network) and exfiltrate state.
//
// ValidateExternalURL is a defense-in-depth check: the network policy that
// fronts a production Sharko pod should already block egress to RFC1918, but
// for self-hosted or dev installs that aren't behind such policy this guard
// is the only line of defense. It runs cheap (one DNS lookup) and is wired
// in front of every URL-fetching handler.
//
// Locked decisions (Moran, 2026-04-17):
//   - Blocked nets are baked in (RFC1918, loopback, link-local, IPv6 ULA/LL,
//     IPv4-mapped variants of the above). Operators don't override the deny
//     list; they widen it via the allowlist below.
//   - Optional `SHARKO_URL_ALLOWLIST` env var lets operators pin the guard
//     to specific external hosts (e.g. only api.scorecard.dev + their own
//     Helm repo). When set, hostnames not in the list are rejected. Empty
//     means "default deny private nets, allow everything else".
//   - DNS resolution failure is treated as a block — better to surface a
//     clear "ssrf_blocked" than a confusing fetch error mid-flight.
//   - All blocked categories return the same error class so the API layer
//     can return a single 422 / `ssrf_blocked` response without leaking
//     which net the user hit.
package security

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/MoranWeissman/sharko/internal/credsafe"
)

// SSRFError is the typed error returned when a URL fails the SSRF guard.
// Callers type-assert against this to surface a structured 422 response
// without ambiguity (e.g. distinguishing it from a generic 400 parse error).
type SSRFError struct {
	// URL is the original input as supplied by the user. Safe to echo back.
	URL string
	// Reason is the short machine-readable reason. It is one of:
	// `malformed`, `scheme must be http or https (got ...)`, `host`,
	// `not_in_allowlist`, `dns: ...`, and for a blocked address the reasons
	// classifyBlocked gives: `invalid_ip`, `loopback`, `link_local`,
	// `cloud_machine`, `private_net`, `unspecified`, `multicast`. IPv6
	// unique local addresses (fc00::/7) come back as `private_net`, so a
	// setting that lets private networks through lets them through too.
	// For a single user-facing message use Error().
	Reason string
}

// Error implements error. The message is short, no stack trace, safe for
// the API response body.
func (e *SSRFError) Error() string {
	// Only the part of the address credsafe can vouch for: a login written
	// into it must not travel in the error (EP3 dry run round S, S15).
	shown := credsafe.SafeRepoURL(e.URL)
	if shown == "" {
		return "the address was blocked by SSRF guard: " + e.Reason
	}
	return fmt.Sprintf("URL %q blocked by SSRF guard: %s", shown, e.Reason)
}

// IsSSRFError reports whether err (or anything it wraps) is an *SSRFError.
func IsSSRFError(err error) bool {
	var s *SSRFError
	return errors.As(err, &s)
}

// allowlist caches the parsed SHARKO_URL_ALLOWLIST env var contents. Read
// once on first use; refreshing requires a pod restart (matching Sharko's
// other env-driven knobs).
var (
	allowlistOnce sync.Once
	allowlistSet  map[string]struct{}
)

func loadAllowlist() {
	raw := strings.TrimSpace(os.Getenv("SHARKO_URL_ALLOWLIST"))
	if raw == "" {
		allowlistSet = nil
		return
	}
	allowlistSet = make(map[string]struct{})
	for _, host := range strings.Split(raw, ",") {
		host = strings.TrimSpace(strings.ToLower(host))
		if host == "" {
			continue
		}
		allowlistSet[host] = struct{}{}
	}
}

// resetAllowlistForTest is a test hook so the test suite can poke the env
// var per case. Not exported beyond the package.
func resetAllowlistForTest() {
	allowlistOnce = sync.Once{}
	allowlistSet = nil
}

// ValidateExternalURL runs the SSRF guard on a user-supplied URL. Returns
// nil on success; an *SSRFError on rejection.
//
// The check stages are:
//  1. URL parses, scheme is http/https, host is non-empty.
//  2. If SHARKO_URL_ALLOWLIST is set, the hostname must be in it.
//  3. The hostname's resolved IPs must not be loopback / private / link-local.
//
// A hostname that resolves to multiple IPs is rejected if ANY one of them is
// a private net. This blocks DNS-rebinding tricks where the attacker returns
// both a public and a private answer.
func ValidateExternalURL(rawURL string) error {
	return validateExternalURL(rawURL, false)
}

// ValidateExternalURLAllowingPrivateNetworks is ValidateExternalURL with one
// range let through: private networks (10.0.0.0/8, 172.16.0.0/12,
// 192.168.0.0/16, fc00::/7). It is for a chart repository address an
// operator typed on an install whose Helm values say chart repositories may
// live inside the network (chartRepos.allowPrivateNetworks, leftover LO-20).
// Everything else stays refused: this machine (loopback), link-local (where
// the cloud machine serves its own settings and keys), the fixed cloud machine
// addresses, multicast and the "no address" address. The allowlist still
// applies.
func ValidateExternalURLAllowingPrivateNetworks(rawURL string) error {
	return validateExternalURL(rawURL, true)
}

func validateExternalURL(rawURL string, allowPrivate bool) error {
	return validateURL(rawURL, allowPrivate, true)
}

// validateURL is the check behind ValidateExternalURL. useAllowlist says
// whether SHARKO_URL_ALLOWLIST applies: it does for an address a caller
// typed, and not for one no caller typed (see UntypedAddressClient).
func validateURL(rawURL string, allowPrivate, useAllowlist bool) error {
	allowlistOnce.Do(loadAllowlist)

	u, err := url.Parse(rawURL)
	if err != nil {
		return &SSRFError{URL: rawURL, Reason: "malformed"}
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return &SSRFError{URL: rawURL, Reason: "scheme must be http or https (got " + u.Scheme + ")"}
	}
	host := u.Hostname()
	if host == "" {
		return &SSRFError{URL: rawURL, Reason: "host"}
	}

	if useAllowlist && allowlistSet != nil {
		if _, ok := allowlistSet[strings.ToLower(host)]; !ok {
			return &SSRFError{URL: rawURL, Reason: "not_in_allowlist"}
		}
	}

	// Resolve. If the host is already an IP literal, LookupIP returns it
	// directly. Otherwise we hit the resolver.
	ips, err := net.LookupIP(host)
	if err != nil {
		return &SSRFError{URL: rawURL, Reason: "dns: " + err.Error()}
	}
	if len(ips) == 0 {
		return &SSRFError{URL: rawURL, Reason: "dns: no addresses"}
	}
	for _, ip := range ips {
		if reason := classifyBlockedFor(ip, allowPrivate); reason != "" {
			return &SSRFError{URL: rawURL, Reason: reason}
		}
	}
	return nil
}

// cloudMachineAddresses are the fixed addresses where some clouds serve a
// machine's own settings and short-lived keys outside the link-local range
// (the same list the AI address check uses, leftover LO-18). fd00:ec2::254
// and fd00:ec2::23 sit inside fc00::/7, so without this list, letting private
// networks through would let AWS's IPv6 machine settings through too.
var cloudMachineAddresses = []net.IP{
	net.ParseIP("168.63.129.16"),   // Azure
	net.ParseIP("100.100.100.200"), // Alibaba Cloud
	net.ParseIP("fd00:ec2::254"),   // AWS, IPv6
	net.ParseIP("fd00:ec2::23"),    // AWS, IPv6
}

// classifyBlockedFor is classifyBlocked with private networks let through
// when allowPrivate is set. No other range is ever let through.
func classifyBlockedFor(ip net.IP, allowPrivate bool) string {
	reason := classifyBlocked(ip)
	if allowPrivate && reason == "private_net" {
		return ""
	}
	return reason
}

// IPv6 ranges that carry an IPv4 address inside them, and the one IPv4
// range Go's IsPrivate does not cover.
var (
	// NAT64, well-known prefix (RFC 6052): the last 4 bytes are the IPv4
	// address. On a network with NAT64, 64:ff9b::7f00:1 reaches 127.0.0.1.
	nat64WellKnown = mustParseCIDR("64:ff9b::/96")
	// NAT64, local-use prefix (RFC 8215). Where the IPv4 address sits
	// depends on how the network set it up, so it cannot be read back. It
	// only ever leads into the local network: a private network.
	nat64LocalUse = mustParseCIDR("64:ff9b:1::/48")
	// 6to4 (RFC 3056): bytes 2 to 5 are the IPv4 address.
	sixToFour = mustParseCIDR("2002::/16")
	// The old IPv4-compatible form (RFC 4291 section 2.5.5.1): ::a.b.c.d.
	ipv4Compatible = mustParseCIDR("::/96")
	// Shared address space (RFC 6598). Carrier NAT, and some clusters give
	// their pods and nodes addresses here. Never a public address.
	sharedAddressSpace = mustParseCIDR("100.64.0.0/10")
)

func mustParseCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	return n
}

// embeddedIPv4 returns the IPv4 address an IPv6 address carries inside it
// (NAT64 well-known prefix, 6to4, or the old IPv4-compatible form), or nil.
func embeddedIPv4(ip net.IP) net.IP {
	if ip.To4() != nil {
		return nil
	}
	ip16 := ip.To16()
	if ip16 == nil {
		return nil
	}
	switch {
	case nat64WellKnown.Contains(ip16):
		return net.IPv4(ip16[12], ip16[13], ip16[14], ip16[15])
	case sixToFour.Contains(ip16):
		return net.IPv4(ip16[2], ip16[3], ip16[4], ip16[5])
	case ipv4Compatible.Contains(ip16) && !ip16.IsUnspecified() && !ip16.IsLoopback():
		return net.IPv4(ip16[12], ip16[13], ip16[14], ip16[15])
	}
	return nil
}

// BlockedAddress reports whether Sharko refuses to read from addr when
// private networks are not let through. It is the rule ValidateExternalURL
// uses, shared so that every place that checks an address before Sharko
// reads from it gives the same answer (MF-LAST 2): the extra catalog
// sources (SHARKO_CATALOG_URLS) check their addresses at startup and again
// on every fetch with it. Refused: loopback, link-local, private networks
// (RFC 1918, 100.64.0.0/10, fc00::/7, local-use NAT64), the cloud machine
// addresses, unspecified and multicast. An IPv4 address written inside an
// IPv6 address (NAT64 64:ff9b::/96, 6to4 2002::/16, or ::a.b.c.d) gets the
// same answer as the IPv4 address itself. An address that is not valid is
// refused.
func BlockedAddress(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	return classifyBlocked(net.IP(addr.Unmap().AsSlice())) != ""
}

// EmbeddedIPv4 returns the IPv4 address an IPv6 address carries inside it
// (NAT64 well-known prefix 64:ff9b::/96, 6to4 2002::/16, or the old
// IPv4-compatible form ::a.b.c.d), or nil. A check with its own rule uses
// it to judge that IPv4 address by that rule: the AI address check lets
// private networks and the local machine through, and refuses the
// link-local range, so 64:ff9b::a9fe:a9fe must get the answer
// 169.254.169.254 gets.
func EmbeddedIPv4(ip net.IP) net.IP {
	return embeddedIPv4(ip)
}

// InLocalUseNAT64 reports whether ip is in the local-use NAT64 range
// 64:ff9b:1::/48 (RFC 8215). Where the IPv4 address sits inside such an
// address depends on how the network set it up, so it cannot be read back.
// A check that lets private networks through (the AI address check) still
// refuses this range, because it cannot tell whether it leads to
// 169.254.169.254 (MF review 2, finding 8).
func InLocalUseNAT64(ip net.IP) bool {
	ip16 := ip.To16()
	return ip16 != nil && ip.To4() == nil && nat64LocalUse.Contains(ip16)
}

// classifyBlocked returns a non-empty reason if the IP belongs to a blocked
// range, or "" if the address is acceptable for outbound fetches. Blocked:
// loopback, link-local, the cloud machine addresses, private networks
// (RFC 1918, shared address space 100.64.0.0/10, IPv6 unique local
// fc00::/7, local-use NAT64), unspecified and multicast. An IPv6 address
// that carries an IPv4 address inside it (NAT64, 6to4, IPv4-compatible) is
// judged by that IPv4 address too.
func classifyBlocked(ip net.IP) string {
	if ip == nil {
		return "invalid_ip"
	}
	if ip.IsLoopback() {
		return "loopback"
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return "link_local"
	}
	for _, c := range cloudMachineAddresses {
		// Equal also matches the IPv4 address written as IPv6
		// (::ffff:168.63.129.16).
		if ip.Equal(c) {
			return "cloud_machine"
		}
	}
	if v4 := embeddedIPv4(ip); v4 != nil {
		// 64:ff9b::a9fe:a9fe is 169.254.169.254, 2002:7f00:1:: is
		// 127.0.0.1: the same address in another form gets the same answer.
		if reason := classifyBlocked(v4); reason != "" {
			return reason
		}
	}
	if sharedAddressSpace.Contains(ip) || nat64LocalUse.Contains(ip) {
		return "private_net"
	}
	if ip.IsPrivate() {
		// IsPrivate covers RFC1918 (10/8, 172.16/12, 192.168/16) + RFC4193
		// (fc00::/7 IPv6 ULA). Cleaner than re-implementing the CIDR list.
		return "private_net"
	}
	if ip.IsUnspecified() {
		// 0.0.0.0 / ::
		return "unspecified"
	}
	if ip.IsMulticast() {
		// Outbound HTTP to multicast makes no sense for Sharko's catalog
		// fetches. Block as a defense-in-depth guard.
		return "multicast"
	}
	return ""
}
