package security

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"strings"
	"testing"
)

// mf_login_address_forms_test.go — must-fix round (NO-LEFTOVERS-2026-11-29).
//
// PRE-AUTH-2: an inside address written in an IPv6 form that carries an IPv4
// address (NAT64, 6to4, the old IPv4-compatible form) gets the same answer as
// the IPv4 address itself, and the shared address space 100.64.0.0/10 is a
// private network.
//
// PRE-BL-3: the list of reasons on SSRFError.Reason is the list the guard
// really gives back.

// addressFormCase is one address, the reason the normal check gives, and
// whether the setting that lets private networks through opens it.
type addressFormCase struct {
	host        string // as written in a URL
	dial        string // as "ip:port" for the connect-time check
	reason      string // "" means allowed
	opensWithPN bool   // let through by the private-networks setting
}

var addressFormCases = []addressFormCase{
	// NAT64, well-known prefix: the last 4 bytes are the IPv4 address.
	{"[64:ff9b::7f00:1]", "[64:ff9b::7f00:1]:80", "loopback", false},
	{"[64:ff9b::127.0.0.1]", "[64:ff9b::127.0.0.1]:80", "loopback", false},
	{"[64:ff9b::a9fe:a9fe]", "[64:ff9b::a9fe:a9fe]:80", "link_local", false},
	{"[64:ff9b::a83f:8110]", "[64:ff9b::a83f:8110]:80", "cloud_machine", false}, // 168.63.129.16
	{"[64:ff9b::6464:64c8]", "[64:ff9b::6464:64c8]:80", "cloud_machine", false}, // 100.100.100.200
	{"[64:ff9b::a00:5]", "[64:ff9b::a00:5]:80", "private_net", true},            // 10.0.0.5
	{"[64:ff9b::c0a8:114]", "[64:ff9b::c0a8:114]:80", "private_net", true},      // 192.168.1.20
	{"[64:ff9b::6440:1]", "[64:ff9b::6440:1]:80", "private_net", true},          // 100.64.0.1
	{"[64:ff9b::0:0]", "[64:ff9b::0:0]:80", "unspecified", false},               // 0.0.0.0
	{"[64:ff9b::e001:203]", "[64:ff9b::e001:203]:80", "multicast", false},       // 224.1.2.3
	// NAT64, local-use prefix: only ever inside the network.
	{"[64:ff9b:1::a00:5]", "[64:ff9b:1::a00:5]:80", "private_net", true},
	{"[64:ff9b:1:ffff::1]", "[64:ff9b:1:ffff::1]:80", "private_net", true},
	// 6to4: bytes 2 to 5 are the IPv4 address.
	{"[2002:7f00:1::]", "[2002:7f00:1::]:80", "loopback", false},
	{"[2002:a9fe:a9fe::1]", "[2002:a9fe:a9fe::1]:80", "link_local", false},
	{"[2002:a83f:8110::]", "[2002:a83f:8110::]:80", "cloud_machine", false},
	{"[2002:a00:5::1]", "[2002:a00:5::1]:80", "private_net", true},
	{"[2002:ac10:402::]", "[2002:ac10:402::]:80", "private_net", true}, // 172.16.4.2
	// The old IPv4-compatible form ::a.b.c.d.
	{"[::7f00:1]", "[::7f00:1]:80", "loopback", false},
	{"[::a9fe:a9fe]", "[::a9fe:a9fe]:80", "link_local", false},
	{"[::a00:5]", "[::a00:5]:80", "private_net", true},
	// Shared address space 100.64.0.0/10, and its edges.
	{"100.64.0.1", "100.64.0.1:80", "private_net", true},
	{"100.127.255.254", "100.127.255.254:80", "private_net", true},
	{"[::ffff:100.64.0.1]", "[::ffff:100.64.0.1]:80", "private_net", true},
	// IPv6 unique local addresses are a private network (PRE-BL-3).
	{"[fc00::1]", "[fc00::1]:80", "private_net", true},
	{"[fd12:3456::1]", "[fd12:3456::1]:80", "private_net", true},
	// Public addresses, also in these forms, stay allowed.
	{"8.8.8.8", "8.8.8.8:443", "", true},
	{"100.63.255.255", "100.63.255.255:443", "", true}, // just below 100.64.0.0/10
	{"100.128.0.1", "100.128.0.1:443", "", true},       // just above it
	{"[64:ff9b::808:808]", "[64:ff9b::808:808]:443", "", true},
	{"[2002:808:808::]", "[2002:808:808::]:443", "", true},
	{"[2001:4860:4860::8888]", "[2001:4860:4860::8888]:443", "", true},
}

// TestAddressForms_TypedAddressCheck: the check of a typed address, with and
// without the setting that lets private networks through.
func TestAddressForms_TypedAddressCheck(t *testing.T) {
	resetAllowlistForTest()
	t.Cleanup(resetAllowlistForTest)
	for _, c := range addressFormCases {
		raw := "http://" + c.host + "/charts"

		err := ValidateExternalURL(raw)
		switch {
		case c.reason == "" && err != nil:
			t.Errorf("%s: refused a public address: %v", raw, err)
		case c.reason != "":
			s, ok := err.(*SSRFError)
			if !ok {
				t.Errorf("%s: got %v, want refused as %s", raw, err, c.reason)
			} else if s.Reason != c.reason {
				t.Errorf("%s: reason = %q, want %q", raw, s.Reason, c.reason)
			}
		}

		err = ValidateExternalURLAllowingPrivateNetworks(raw)
		if c.opensWithPN && err != nil {
			t.Errorf("%s: refused with private networks allowed: %v", raw, err)
		}
		if !c.opensWithPN && err == nil {
			t.Errorf("%s: let through with private networks allowed; want it refused as %s", raw, c.reason)
		}
	}
}

// TestAddressForms_ConnectCheck: the same answers at the moment Sharko
// connects, so a host name that gives one of these addresses is stopped too.
func TestAddressForms_ConnectCheck(t *testing.T) {
	for _, c := range addressFormCases {
		err := blockedDialAddress(c.dial)
		if c.reason == "" && err != nil {
			t.Errorf("%s: connect refused a public address: %v", c.dial, err)
		}
		if c.reason != "" && err == nil {
			t.Errorf("%s: connect let through an address that is %s", c.dial, c.reason)
		}
		err = blockedDialAddressAllowingPrivateNetworks(c.dial)
		if c.opensWithPN && err != nil {
			t.Errorf("%s: connect refused it with private networks allowed: %v", c.dial, err)
		}
		if !c.opensWithPN && err == nil {
			t.Errorf("%s: connect let it through with private networks allowed; want it refused as %s", c.dial, c.reason)
		}
	}
}

// TestSSRFReasonDoc_ListsOnlyRealReasons (PRE-BL-3): the comment on
// SSRFError.Reason names the reasons classifyBlocked really returns, and
// not unique_local, which it never returns.
func TestSSRFReasonDoc_ListsOnlyRealReasons(t *testing.T) {
	fset := token.NewFileSet()
	src, err := os.ReadFile("url_guard.go")
	if err != nil {
		t.Fatal(err)
	}
	f, err := parser.ParseFile(fset, "url_guard.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	var doc string
	var returned []string
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.TypeSpec:
			if x.Name.Name != "SSRFError" {
				return true
			}
			st, ok := x.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, fl := range st.Fields.List {
				if len(fl.Names) == 1 && fl.Names[0].Name == "Reason" && fl.Doc != nil {
					doc = fl.Doc.Text()
				}
			}
		case *ast.FuncDecl:
			if x.Name.Name != "classifyBlocked" {
				return true
			}
			ast.Inspect(x.Body, func(m ast.Node) bool {
				if r, ok := m.(*ast.ReturnStmt); ok && len(r.Results) == 1 {
					if lit, ok := r.Results[0].(*ast.BasicLit); ok && lit.Kind == token.STRING && lit.Value != `""` {
						returned = append(returned, strings.Trim(lit.Value, `"`))
					}
				}
				return true
			})
		}
		return true
	})
	if doc == "" {
		t.Fatal("found no comment on SSRFError.Reason")
	}
	if strings.Contains(doc, "unique_local") {
		t.Errorf("the comment on SSRFError.Reason still lists unique_local, which the guard never returns:\n%s", doc)
	}
	if len(returned) < 6 {
		t.Fatalf("found only %d reasons returned by classifyBlocked: %v", len(returned), returned)
	}
	for _, r := range append(returned, "malformed", "host", "not_in_allowlist") {
		if !strings.Contains(doc, "`"+r+"`") {
			t.Errorf("the comment on SSRFError.Reason does not list %q, which the guard returns", r)
		}
	}
}

// TestUntypedAddressClient_SameRangesNoAllowlist (AUTH-6): the client for an
// address read from the catalog in Git holds every redirect to the same
// address ranges as a typed address, and private networks follow the
// setting. SHARKO_URL_ALLOWLIST is the list of hosts a caller may type, so it
// does not apply to it; the typed-address client is the positive control
// that the list really is set.
func TestUntypedAddressClient_SameRangesNoAllowlist(t *testing.T) {
	t.Setenv("SHARKO_URL_ALLOWLIST", "charts.example.com")
	resetAllowlistForTest()
	t.Cleanup(resetAllowlistForTest)

	redirect := func(c *http.Client, raw string) error {
		req, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c.CheckRedirect(req, nil)
	}
	const public = "http://8.8.8.8/index.yaml"
	if redirect(GuardedClient(), public) == nil {
		t.Fatal("positive control: the typed-address client followed a redirect to a host not on the allowlist, so the list is not set")
	}
	for _, allowPrivate := range []bool{false, true} {
		c := UntypedAddressClient(allowPrivate)
		if err := redirect(c, public); err != nil {
			t.Errorf("allowPrivate=%v: a redirect to a public address was refused because of the allowlist: %v", allowPrivate, err)
		}
		for _, raw := range []string{
			"http://127.0.0.1/index.yaml",
			"http://[64:ff9b::7f00:1]/index.yaml",
			"http://169.254.169.254/latest/meta-data/",
			"http://168.63.129.16/",
		} {
			if redirect(c, raw) == nil {
				t.Errorf("allowPrivate=%v: a redirect to %s was followed", allowPrivate, raw)
			}
		}
		err := redirect(c, "http://10.0.0.5/index.yaml")
		if allowPrivate && err != nil {
			t.Errorf("allowPrivate=true: a redirect to a private network was refused: %v", err)
		}
		if !allowPrivate && err == nil {
			t.Error("allowPrivate=false: a redirect to a private network was followed")
		}
		if err := blockedFor(c, "127.0.0.1:80"); !errors.Is(err, ErrBlockedAtConnect) {
			t.Errorf("allowPrivate=%v: the connect check let this machine through (got %v)", allowPrivate, err)
		}
	}
}

// blockedFor runs the connect-time check of a client built here.
func blockedFor(c *http.Client, address string) error {
	tr, ok := c.Transport.(*http.Transport)
	if !ok {
		return nil
	}
	conn, err := tr.DialContext(context.Background(), "tcp", address)
	if conn != nil {
		_ = conn.Close()
	}
	return err
}
