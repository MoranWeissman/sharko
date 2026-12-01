package security

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// lo20_private_networks_test.go — leftover LO-20 (2026-11-29).
//
// An install can say its chart repositories may live inside the network. That
// lets private networks through and nothing else. These tests pin both halves:
// what opens, and what never opens.

// TestLO20_StrictCheckRefusesTheCloudMachineAddresses: the fixed cloud machine
// addresses are refused by the normal check too, under their own reason.
func TestLO20_StrictCheckRefusesTheCloudMachineAddresses(t *testing.T) {
	resetAllowlistForTest()
	t.Cleanup(resetAllowlistForTest)
	for _, raw := range []string{
		"http://168.63.129.16/charts",
		"http://100.100.100.200/latest/meta-data/",
		"http://[fd00:ec2::254]/latest/meta-data/",
		"http://[fd00:ec2::23]/",
		"http://[::ffff:168.63.129.16]/",
	} {
		err := ValidateExternalURL(raw)
		s, ok := err.(*SSRFError)
		if !ok {
			t.Errorf("%s: got %v, want an SSRFError", raw, err)
			continue
		}
		if s.Reason != "cloud_machine" {
			t.Errorf("%s: reason = %q, want cloud_machine", raw, s.Reason)
		}
	}
}

// TestLO20_AllowingPrivateNetworksOpensOnlyPrivateNetworks is the check of a
// typed address with the setting on.
func TestLO20_AllowingPrivateNetworksOpensOnlyPrivateNetworks(t *testing.T) {
	resetAllowlistForTest()
	t.Cleanup(resetAllowlistForTest)

	opens := []string{
		"http://10.0.0.5/charts",
		"http://172.16.4.2:8080/charts",
		"http://192.168.1.20/charts",
		"http://[fd12:3456::1]/charts",
	}
	for _, raw := range opens {
		if err := ValidateExternalURLAllowingPrivateNetworks(raw); err != nil {
			t.Errorf("%s: refused with the setting on: %v", raw, err)
		}
		if err := ValidateExternalURL(raw); err == nil {
			t.Errorf("%s: the normal check let a private address through", raw)
		}
	}

	stays := map[string]string{
		"http://127.0.0.1:8080/charts":             "loopback",
		"http://[::1]/charts":                      "loopback",
		"http://169.254.169.254/latest/meta-data/": "link_local",
		"http://[fe80::1]/":                        "link_local",
		"http://[fd00:ec2::254]/latest/meta-data/": "cloud_machine",
		"http://100.100.100.200/":                  "cloud_machine",
		"http://0.0.0.0/":                          "unspecified",
		"http://239.1.2.3/":                        "multicast",
	}
	for raw, want := range stays {
		err := ValidateExternalURLAllowingPrivateNetworks(raw)
		s, ok := err.(*SSRFError)
		if !ok {
			t.Errorf("%s: got %v with the setting on, want it still refused (%s)", raw, err, want)
			continue
		}
		if s.Reason != want {
			t.Errorf("%s: reason = %q, want %q", raw, s.Reason, want)
		}
	}
}

// TestLO20_AllowingPrivateNetworksKeepsTheAllowlist: the setting does not
// widen a host list the install set.
func TestLO20_AllowingPrivateNetworksKeepsTheAllowlist(t *testing.T) {
	t.Setenv("SHARKO_URL_ALLOWLIST", "charts.example.com")
	resetAllowlistForTest()
	t.Cleanup(resetAllowlistForTest)
	err := ValidateExternalURLAllowingPrivateNetworks("http://10.0.0.5/charts")
	s, ok := err.(*SSRFError)
	if !ok || s.Reason != "not_in_allowlist" {
		t.Fatalf("got %v, want not_in_allowlist", err)
	}
}

// TestLO20_DialCheckAllowingPrivateNetworks is the connect-time half.
func TestLO20_DialCheckAllowingPrivateNetworks(t *testing.T) {
	for _, a := range []string{"10.0.0.5:80", "192.168.1.20:443", "[fd12:3456::1]:80"} {
		if err := blockedDialAddressAllowingPrivateNetworks(a); err != nil {
			t.Errorf("%s: refused at connect with the setting on: %v", a, err)
		}
		if blockedDialAddress(a) == nil {
			t.Errorf("%s: the normal connect check let a private address through", a)
		}
	}
	for _, a := range []string{"127.0.0.1:80", "169.254.169.254:80", "[fd00:ec2::254]:80", "168.63.129.16:80", "0.0.0.0:80", "not-an-address"} {
		if blockedDialAddressAllowingPrivateNetworks(a) == nil {
			t.Errorf("%s: let through at connect with the setting on", a)
		}
		if blockedDialAddress(a) == nil {
			t.Errorf("%s: let through at connect by the normal check", a)
		}
	}
}

// TestLO20_ClientAllowingPrivateNetworksStillRefusesThisMachine drives the
// real client at a server on this machine: the setting never opens loopback.
func TestLO20_ClientAllowingPrivateNetworksStillRefusesThisMachine(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("inside"))
	}))
	t.Cleanup(srv.Close)
	resp, err := GuardedClientAllowingPrivateNetworks().Get(srv.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatal("the client with private networks allowed reached a server on this machine")
	}
}

// TestLO20_RedirectCheckAllowingPrivateNetworks: a redirect to a private
// address is followed with the setting on; one to this machine or the cloud
// machine settings is not.
func TestLO20_RedirectCheckAllowingPrivateNetworks(t *testing.T) {
	resetAllowlistForTest()
	t.Cleanup(resetAllowlistForTest)
	mk := func(raw string) *http.Request {
		r, _ := http.NewRequest(http.MethodGet, raw, nil)
		return r
	}
	if err := checkGuardedRedirectAllowingPrivateNetworks(mk("http://10.0.0.5/index.yaml"), nil); err != nil {
		t.Errorf("a redirect to a private address was refused with the setting on: %v", err)
	}
	if err := checkGuardedRedirect(mk("http://10.0.0.5/index.yaml"), nil); err == nil {
		t.Error("the normal redirect check followed a redirect to a private address")
	}
	for _, raw := range []string{"http://127.0.0.1/", "http://169.254.169.254/", "http://[fd00:ec2::254]/"} {
		if err := checkGuardedRedirectAllowingPrivateNetworks(mk(raw), nil); err == nil {
			t.Errorf("%s: redirect followed with the setting on", raw)
		}
	}
}
