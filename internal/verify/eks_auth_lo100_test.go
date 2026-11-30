package verify

import (
	"strings"
	"testing"
)

// LO-100: the EKS 401 sentence, pinned word for word, and the old advice
// banned from it.
func TestEKSAuthSentence_ExactWords_LO100(t *testing.T) {
	want := "This EKS cluster rejected Sharko's credentials (HTTP 401). Most often the cluster has no access entry for the AWS role Sharko uses — add an EKS access entry (or an aws-auth mapping) for that role on this cluster, then try again."
	if got := FriendlyMessageFor(ERR_AUTH, true).String(); got != want {
		t.Errorf("EKS ERR_AUTH =\n  %q\nwant\n  %q", got, want)
	}
	if strings.Contains(eksAuthSentence, "regenerate the kubeconfig or token") {
		t.Errorf("the EKS sentence still gives the old advice: %q", eksAuthSentence)
	}
	for _, phrase := range []string{"dial tcp", "x509:", "err:", "error:", "%!"} {
		if strings.Contains(strings.ToLower(eksAuthSentence), phrase) {
			t.Errorf("the EKS sentence carries machine words %q", phrase)
		}
	}
}

func TestFriendlyMessageFor_OnlyChangesEKSAuth_LO100(t *testing.T) {
	if got := FriendlyMessageFor(ERR_AUTH, false).String(); got != safeSentences[ERR_AUTH] {
		t.Errorf("not EKS: got %q, want the generic ERR_AUTH sentence", got)
	}
	for code := range safeSentences {
		if code == ERR_AUTH {
			continue
		}
		if got := FriendlyMessageFor(code, true).String(); got != safeSentences[code] {
			t.Errorf("%s on EKS = %q, want the catalog sentence unchanged", code, got)
		}
	}
}

func TestResultForEKS_SwapsOnlyTheAuthSentence_LO100(t *testing.T) {
	generic := safeSentences[ERR_AUTH]
	r := Result{
		ErrorCode:    ERR_AUTH,
		ErrorMessage: generic,
		Steps: []Step{
			{Name: "Fetch server version", Status: "pass", Detail: "v1.31"},
			{Name: "Create test secret", Status: "fail", Detail: generic},
		},
	}
	got := r.ForEKS()
	if got.ErrorMessage != eksAuthSentence {
		t.Errorf("ErrorMessage = %q, want the EKS sentence", got.ErrorMessage)
	}
	if got.Steps[0].Detail != "v1.31" {
		t.Errorf("a passing step changed: %q", got.Steps[0].Detail)
	}
	if got.Steps[1].Detail != eksAuthSentence {
		t.Errorf("failed step = %q, want the EKS sentence", got.Steps[1].Detail)
	}
	if r.Steps[1].Detail != generic || r.ErrorMessage != generic {
		t.Error("ForEKS changed the result it was called on; it must work on a copy")
	}

	rbac := Result{ErrorCode: ERR_RBAC, ErrorMessage: safeSentences[ERR_RBAC]}
	if rbac.ForEKS().ErrorMessage != safeSentences[ERR_RBAC] {
		t.Error("ForEKS changed a result that is not a 401")
	}
}

func TestIsEKSServer_LO100(t *testing.T) {
	cases := map[string]bool{
		"https://ABCDEF.gr7.us-east-1.eks.amazonaws.com":     true,
		"https://abcdef.yl4.eu-west-1.EKS.amazonaws.com:443": true,
		"https://kind-control-plane:6443":                    false,
		"https://example.com/.eks.amazonaws.com":             false,
		"https://example.com/?h=x.eks.amazonaws.com":         false,
		"": false,
	}
	for in, want := range cases {
		if got := IsEKSServer(in); got != want {
			t.Errorf("IsEKSServer(%q) = %v, want %v", in, got, want)
		}
	}
}
