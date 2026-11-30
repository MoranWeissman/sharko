package providers

import (
	"strings"
	"testing"
)

// LO-105: the error's own words (kept only behind credsafe's mark, for
// Unwrap) no longer tell a person to set secret_path to the exact name when
// Sharko is not allowed to read the plain name.
func TestSecretNotFoundError_Words_LO105(t *testing.T) {
	notAllowed := &SecretNotFoundError{Cluster: "prod-eu", Prefix: "sharko/", Tried: []string{"sharko/prod-eu"}, NotAllowed: []string{"prod-eu"}}
	const wantNotAllowed = `secret for cluster "prod-eu" not found in AWS Secrets Manager. Tried: sharko/prod-eu. Not allowed to read: prod-eu. Keep the secret under "sharko/"`
	if got := notAllowed.Error(); got != wantNotAllowed {
		t.Errorf("Error() =\n  %q\nwant\n  %q", got, wantNotAllowed)
	}
	if strings.Contains(notAllowed.Error(), "exact name") {
		t.Errorf("the not-allowed case still gives the exact-name advice: %q", notAllowed.Error())
	}

	missing := &SecretNotFoundError{Cluster: "prod-eu", Prefix: "sharko/", Tried: []string{"sharko/prod-eu", "prod-eu"}}
	const wantMissing = `secret for cluster "prod-eu" not found in AWS Secrets Manager. Tried: sharko/prod-eu, prod-eu. Set secret_path on the cluster to specify the exact name`
	if got := missing.Error(); got != wantMissing {
		t.Errorf("Error() =\n  %q\nwant\n  %q", got, wantMissing)
	}
}

func TestSecretNotFoundPrefix_LO105(t *testing.T) {
	p := NewAWSSecretsManagerProviderWithPerNameReadsForTest("sharko/", nil)
	_, err := p.StoredConnectionFacts("prod-eu")
	if got := SecretNotFoundPrefix(err); got != "sharko/" {
		t.Errorf("SecretNotFoundPrefix = %q, want %q", got, "sharko/")
	}
	if got := SecretNotFoundPrefix(nil); got != "" {
		t.Errorf("SecretNotFoundPrefix(nil) = %q, want empty", got)
	}
}
