package config

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

// "View in ArgoCD" links come from this one value. Anything that is not a plain
// browser address gives no link, never a guess.
func TestArgocdPublicURL(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"not set", "", ""},
		{"plain https address, trailing slash taken off", "https://argocd.example.com/", "https://argocd.example.com"},
		{"http is allowed", "http://argocd.example.com", "http://argocd.example.com"},
		{"no scheme gives no link", "argocd.example.com", ""},
		{"sign-in details written into it give no link", "https://admin:hunter2@argocd.example.com", ""},
		{"not a web address gives no link", "ftp://argocd.example.com", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envConnArgocdPublicURL, tc.in)
			if got := ArgocdPublicURL(); got != tc.want {
				t.Errorf("ArgocdPublicURL() = %q, want %q", got, tc.want)
			}
		})
	}
}

// UPGRADES-4 / DOCS-11: a value that is not used says why, so the operator
// can tell why the links are missing.
func TestParseArgocdPublicURL_SaysWhy(t *testing.T) {
	const (
		wantScheme = "connection.argocd.publicURL was not used for View in ArgoCD links: it must start with https:// or http://"
		wantPlain  = "connection.argocd.publicURL was not used for View in ArgoCD links: it must be a plain web address, with no sign-in details and no ? or # part in it"
	)
	cases := []struct{ name, in, wantAddress, wantRefused string }{
		{"not set", "", "", ""},
		{"only spaces", "   ", "", ""},
		{"plain https", " https://argocd.example.com/ ", "https://argocd.example.com", ""},
		{"no scheme", "argocd.example.com", "", wantScheme},
		{"not a web scheme", "ftp://argocd.example.com", "", wantScheme},
		{"sign-in details", "https://admin:not-a-real-password@argocd.example.com", "", wantPlain},
		{"a ? part", "https://argocd.example.com/?token=not-a-real-token", "", wantPlain},
		{"a # part", "https://argocd.example.com/#x", "", wantPlain},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			address, refused := parseArgocdPublicURL(tc.in)
			if address != tc.wantAddress || refused != tc.wantRefused {
				t.Errorf("parseArgocdPublicURL(%q) = (%q, %q), want (%q, %q)", tc.in, address, refused, tc.wantAddress, tc.wantRefused)
			}
		})
	}
}

// The warning is logged once for a value, even though the connections list
// asks for the address on every call. It names the setting and the reason,
// and never the value.
//
// NOT parallel: it uses slog.SetDefault and the package's warned-value memory.
func TestArgocdPublicURL_WarnsOncePerValue_WithoutTheValue(t *testing.T) {
	var buf bytes.Buffer
	original := slog.Default()
	defer slog.SetDefault(original)
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	argocdPublicURLWarned.Lock()
	argocdPublicURLWarned.raw = ""
	argocdPublicURLWarned.Unlock()

	lines := func() []map[string]any {
		var out []map[string]any
		for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
			if l == "" {
				continue
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(l), &m); err != nil {
				t.Fatalf("log line is not JSON: %q", l)
			}
			out = append(out, m)
		}
		return out
	}

	t.Setenv(envConnArgocdPublicURL, "argocd.example.com")
	for range 3 {
		if got := ArgocdPublicURL(); got != "" {
			t.Fatalf("ArgocdPublicURL() = %q, want empty", got)
		}
	}
	got := lines()
	if len(got) != 1 {
		t.Fatalf("want one warning for three reads of the same value, got %d:\n%s", len(got), buf.String())
	}
	if got[0]["msg"] != "connection.argocd.publicURL was not used for View in ArgoCD links: it must start with https:// or http://" {
		t.Errorf("msg = %q", got[0]["msg"])
	}
	if got[0]["level"] != "WARN" || got[0]["env"] != "SHARKO_CONN_ARGOCD_PUBLIC_URL" {
		t.Errorf("want a WARN that names SHARKO_CONN_ARGOCD_PUBLIC_URL, got %v", got[0])
	}

	// A different value that is not used is told about too.
	t.Setenv(envConnArgocdPublicURL, "https://admin:not-a-real-password@argocd.example.com")
	_ = ArgocdPublicURL()
	_ = ArgocdPublicURL()
	got = lines()
	if len(got) != 2 {
		t.Fatalf("want a second warning for a new value, got %d:\n%s", len(got), buf.String())
	}
	if got[1]["msg"] != "connection.argocd.publicURL was not used for View in ArgoCD links: it must be a plain web address, with no sign-in details and no ? or # part in it" {
		t.Errorf("msg = %q", got[1]["msg"])
	}
	if strings.Contains(buf.String(), "the declared public ArgoCD address was not used for links") {
		t.Errorf("the old log line, which did not say why, is still written:\n%s", buf.String())
	}
	for _, leak := range []string{"argocd.example.com", "not-a-real-password", "admin:"} {
		if strings.Contains(buf.String(), leak) {
			t.Errorf("the log carries the value (%q):\n%s", leak, buf.String())
		}
	}

	// A good value logs nothing.
	t.Setenv(envConnArgocdPublicURL, "https://argocd.example.com")
	if got := ArgocdPublicURL(); got != "https://argocd.example.com" {
		t.Errorf("ArgocdPublicURL() = %q", got)
	}
	if n := len(lines()); n != 2 {
		t.Errorf("a good value must log nothing, got %d lines", n)
	}
}
