package serverrender

// UPGRADES-4 / DOCS-11: connection.argocd.publicURL is the address a browser
// opens for the View in ArgoCD links. Sharko does not use a value with no
// https:// or http:// in front, so the chart used to install with one and the
// links were simply missing, with no word why. The chart now refuses it.

import (
	"strings"
	"testing"
)

func TestThePublicArgoCDAddressNeedsAWebScheme(t *testing.T) {
	f, ok := bf11AddressRenderRecipes["connection.argocd.publicURL"]
	if !ok {
		t.Fatal("connection.argocd.publicURL has no render recipe")
	}
	f.valuesPath = "connection.argocd.publicURL"
	if !f.needsWebScheme {
		t.Fatal("connection.argocd.publicURL must be marked as an address a browser opens")
	}

	for _, address := range []string{"argo.example.org", "argo.example.org/", "argo.example.org:8443", "ftp://argo.example.org", "HTTPS://argo.example.org",
		// No scheme and a ? part: the scheme sentence comes first, because the
		// credential one would suggest writing it with no scheme.
		"argo.example.org/x?ref=main"} {
		t.Run("refuses "+address, func(t *testing.T) {
			for _, render := range []func(*testing.T, addressField, string) (string, string, error){renderWithAddress, renderWithAddressFile} {
				_, stderr, err := render(t, f, address)
				if err == nil {
					t.Fatalf("the chart rendered with %q in connection.argocd.publicURL", address)
				}
				want := "connection.argocd.publicURL must start with https:// or http://, for example https://argocd.example.com. It is the address a browser opens for the View in ArgoCD links."
				if !strings.Contains(stderr, want) {
					t.Errorf("the refusal is not the plain sentence. It said:\n%s", stderr)
				}
				if strings.Contains(stderr, address) {
					t.Errorf("the refusal quotes the address:\n%s", stderr)
				}
			}
		})
	}

	for _, address := range []string{"https://argocd.example.com", "http://argocd.example.com", "https://argocd.example.com:8443/argo"} {
		t.Run("keeps "+address, func(t *testing.T) {
			stdout, stderr, err := renderWithAddress(t, f, address)
			if err != nil {
				t.Fatalf("the chart refused %q:\n%s", address, stderr)
			}
			if got := envValueIn(t, stdout, f.envName); got != address {
				t.Errorf("%s reached the Pod as %q, want %q", f.envName, got, address)
			}
		})
	}

	// Left empty, there are no links and nothing to refuse.
	t.Run("empty", func(t *testing.T) {
		stdout, stderr, err := runHelmTemplate(t)
		if err != nil {
			t.Fatalf("the chart refused to render with publicURL empty:\n%s", stderr)
		}
		if strings.Contains(stdout, f.envName) {
			t.Errorf("%s is set in the Pod with publicURL empty", f.envName)
		}
	})

	// A credential in it is still the credential rule's refusal.
	t.Run("a password in it is still refused", func(t *testing.T) {
		_, stderr, err := renderWithAddress(t, f, "https://admin:"+bf11AddressSentinel+"@argocd.example.com")
		if err == nil {
			t.Fatal("the chart rendered with a password in connection.argocd.publicURL")
		}
		if strings.Contains(stderr, bf11AddressSentinel) || strings.Contains(stderr, webSchemeRefusal) {
			t.Errorf("want the credential refusal, with no value in it. It said:\n%s", stderr)
		}
	})
}
