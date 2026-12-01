package ai

import (
	"errors"
	"testing"
)

// mf_last_address_forms_test.go — MF-LAST 2 (NO-LEFTOVERS-2026-11-29).
//
// The AI address check did not read an IPv4 address written inside an IPv6
// address, so http://[64:ff9b::a9fe:a9fe]/ (169.254.169.254 through NAT64)
// was called. The inside address now gets the answer it gets on its own.
//
// This check has its own rule, kept exactly as it was (rule 2 in
// address.go): a self-hosted provider lives on the local machine or in a
// private network, so those are allowed. 64:ff9b::7f00:1, 2002:7f00:1:: and
// ::127.0.0.1 are 127.0.0.1, so they are allowed the same as 127.0.0.1 is
// (localhost:11434 is the laptop setup). What the rule refuses — link-local,
// the cloud machine addresses, unspecified, multicast — is refused in every
// form.

func TestMFLastAI_InsideFormsOfRefusedAddressesAreRefused(t *testing.T) {
	for _, host := range []string{
		"64:ff9b::a9fe:a9fe", // 169.254.169.254, NAT64
		"2002:a9fe:a9fe::",   // 169.254.169.254, 6to4
		"::169.254.169.254",  // IPv4-compatible
		"64:ff9b::a83f:8110", // 168.63.129.16 (Azure), NAT64
		"2002:a83f:8110::",   // 168.63.129.16, 6to4
		"64:ff9b::6464:64c8", // 100.100.100.200 (Alibaba Cloud), NAT64
		"64:ff9b::e000:1",    // 224.0.0.1, multicast
		// Local-use NAT64 (64:ff9b:1::/48, MF review 2 finding 8): where
		// the IPv4 address sits depends on the network, so Sharko cannot
		// tell which one it leads to. These two are 169.254.169.254 in two
		// layouts a network may use.
		"64:ff9b:1::a9fe:a9fe",
		"64:ff9b:1:a9fe:a9:fe00::",
	} {
		raw := "http://[" + host + "]:11434"
		if err := ValidateProviderAddress(raw); err == nil || err.Error() != AddressNotAllowedSentence {
			t.Errorf("%s: got %v, want the refused-address sentence", raw, err)
		}
		if err := checkDialAddress("[" + host + "]:11434"); !errors.Is(err, errBlockedAddress) {
			t.Errorf("%s must be refused at connect time, got %v", host, err)
		}
	}
}

func TestMFLastAI_InsideFormsOfAllowedAddressesStayAllowed(t *testing.T) {
	for _, host := range []string{
		"64:ff9b::7f00:1",  // 127.0.0.1: the local machine is allowed (rule 2)
		"2002:7f00:1::",    // 127.0.0.1, 6to4
		"::127.0.0.1",      // 127.0.0.1, IPv4-compatible
		"64:ff9b::a00:5",   // 10.0.0.5: a private network is allowed (rule 2)
		"64:ff9b::6440:1",  // 100.64.0.1: shared address space, private
		"64:ff9b::808:808", // 8.8.8.8: public, the same answer as 8.8.8.8
		"2002:808:808::",   // 8.8.8.8, 6to4
	} {
		raw := "http://[" + host + "]:11434"
		if err := ValidateProviderAddress(raw); err != nil {
			t.Errorf("%s: got %v, want it allowed like the IPv4 address it carries", raw, err)
		}
		if err := checkDialAddress("[" + host + "]:11434"); err != nil {
			t.Errorf("%s must be allowed at connect time, got %v", host, err)
		}
	}
	// The plain forms keep the answer they had.
	for _, a := range []string{"127.0.0.1:11434", "10.0.0.5:11434", "8.8.8.8:443", "[::1]:11434"} {
		if err := checkDialAddress(a); err != nil {
			t.Errorf("%s must stay allowed, got %v", a, err)
		}
	}
}
