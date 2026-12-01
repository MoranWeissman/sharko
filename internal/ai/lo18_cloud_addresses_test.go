package ai

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Leftover LO-18: a few clouds serve a machine's own settings and keys on one
// fixed address outside 169.254/fe80, and those got through the check.
func TestLO18_CloudMachineAddressesAreNeverCalled(t *testing.T) {
	for _, a := range []string{
		"http://168.63.129.16",
		"http://100.100.100.200/latest/meta-data/",
		"http://[fd00:ec2::254]/latest/meta-data/",
		"http://[fd00:ec2::23]:53",
		"http://[::ffff:168.63.129.16]",
	} {
		err := ValidateProviderAddress(a)
		if err == nil || err.Error() != AddressNotAllowedSentence {
			t.Errorf("%s: got %v, want the refused-address sentence", a, err)
		}
	}
	for _, a := range []string{"168.63.129.16:80", "100.100.100.200:80", "[fd00:ec2::254]:80", "[fd00:ec2::23]:53"} {
		if err := checkDialAddress(a); !errors.Is(err, errBlockedAddress) {
			t.Errorf("%s must be refused at connect time, got %v", a, err)
		}
	}
	// Their neighbours stay allowed: they are ordinary private addresses
	// where a self-hosted provider can live.
	for _, a := range []string{"168.63.129.17:80", "100.100.100.201:80", "[fd00:ec2::255]:80", "10.0.0.5:11434"} {
		if err := checkDialAddress(a); err != nil {
			t.Errorf("%s must be allowed, got %v", a, err)
		}
	}
}

func TestLO18_RefusedAddressSentence_ExactText(t *testing.T) {
	const want = "Sharko does not call this address. Addresses that start with 169.254 or fe80:, and the cloud machine addresses 168.63.129.16, 100.100.100.200, fd00:ec2::254 and fd00:ec2::23, belong to the machine's own network setup, and no AI provider lives there."
	if AddressNotAllowedSentence != want {
		t.Fatalf("got %q\nwant %q", AddressNotAllowedSentence, want)
	}
	const old = "Sharko does not call this address. Addresses that start with 169.254 (and fe80:) belong to the machine's own network setup, and no AI provider lives there."
	if AddressNotAllowedSentence == old {
		t.Fatal("the old sentence is back; it does not name the cloud addresses")
	}
}

// A proxy from the environment would make the last connection itself, so the
// connect-time check would only ever see the proxy. A typed address must
// never go through it; the hosted providers' fixed addresses still may.
func TestLO18_TypedAddressNeverUsesTheEnvironmentProxy(t *testing.T) {
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer proxy.Close()
	proxyURL, _ := url.Parse(proxy.URL)

	saved := environmentProxy
	environmentProxy = func(*http.Request) (*url.URL, error) { return proxyURL, nil }
	defer func() { environmentProxy = saved }()

	tr, ok := guardedTransport().(*http.Transport)
	if !ok {
		t.Fatal("guardedTransport is not an *http.Transport")
	}

	// The typed address that the proxy would have reached for us.
	for _, raw := range []string{"http://169.254.169.254/latest/meta-data/", "http://ollama.example.com:11434/api/tags"} {
		req, _ := http.NewRequest(http.MethodGet, raw, nil)
		got, err := tr.Proxy(req)
		if err != nil || got != nil {
			t.Errorf("%s would go through the proxy %v (err %v)", raw, got, err)
		}
	}
	// A hosted provider keeps the proxy, so a network that only lets
	// traffic out that way still reaches it.
	for _, raw := range []string{"https://api.openai.com/v1/chat/completions", "https://api.anthropic.com/v1/messages", "https://generativelanguage.googleapis.com/v1beta/models/m:generateContent"} {
		req, _ := http.NewRequest(http.MethodPost, raw, nil)
		got, err := tr.Proxy(req)
		if err != nil || got == nil || got.Host != proxyURL.Host {
			t.Errorf("%s must use the proxy from the environment, got %v (err %v)", raw, got, err)
		}
	}

	// And through a real call: the refused address is stopped by Sharko's
	// own check, and the proxy never hears of it.
	c := NewClient(Config{Provider: ProviderOllama, OllamaURL: "http://169.254.169.254", OllamaModel: "m"})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://169.254.169.254/latest/meta-data/", nil)
	resp, err := c.http.Do(req)
	if err == nil {
		resp.Body.Close()
		t.Fatal("the call to 169.254.169.254 went through")
	}
	if !errors.Is(err, errBlockedAddress) {
		t.Errorf("not stopped by Sharko's own check: %v", err)
	}
	if n := proxied.Load(); n != 0 {
		t.Errorf("the proxy was called %d times", n)
	}
	if strings.Contains(err.Error(), proxyURL.Host) {
		t.Errorf("the error names the proxy: %v", err)
	}
}
