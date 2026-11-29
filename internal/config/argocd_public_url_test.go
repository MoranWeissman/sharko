package config

import "testing"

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
