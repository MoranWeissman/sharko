package providers

import (
	"errors"
	"strings"
	"testing"

	"k8s.io/client-go/tools/clientcmd"
)

const twoContexts = `apiVersion: v1
kind: Config
current-context: prod-eu
clusters:
- name: prod-eu
  cluster:
    server: https://prod-eu.example.invalid
- name: other-team
  cluster:
    server: https://other-team.example.invalid
contexts:
- name: prod-eu
  context:
    cluster: prod-eu
    user: prod-eu-user
- name: other-team
  context:
    cluster: other-team
    user: other-team-user
users:
- name: prod-eu-user
  user:
    token: fake-token-prod-eu
- name: other-team-user
  user:
    token: fake-token-other-team
`

// LO-90: a pasted kubeconfig with several clusters kept all of them in Raw,
// which goes on to the cluster client and the addon-secret writers. Only the
// chosen one is kept now.
func TestParseInlineKubeconfig_RawKeepsOnlyTheCurrentContext(t *testing.T) {
	kc, err := ParseInlineKubeconfig(twoContexts)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(kc.Raw)
	if strings.Contains(raw, "other-team") || strings.Contains(raw, "fake-token-other-team") {
		t.Fatalf("Raw still carries a cluster nobody chose:\n%s", raw)
	}
	cfg, err := clientcmd.Load(kc.Raw)
	if err != nil {
		t.Fatalf("Raw no longer reads as a kubeconfig: %v", err)
	}
	if cfg.CurrentContext != "prod-eu" || len(cfg.Contexts) != 1 || len(cfg.Clusters) != 1 || len(cfg.AuthInfos) != 1 {
		t.Fatalf("got current=%q contexts=%d clusters=%d users=%d", cfg.CurrentContext, len(cfg.Contexts), len(cfg.Clusters), len(cfg.AuthInfos))
	}
	if cfg.AuthInfos["prod-eu-user"].Token != "fake-token-prod-eu" || cfg.Clusters["prod-eu"].Server != "https://prod-eu.example.invalid" {
		t.Fatal("the chosen cluster's server or login was lost")
	}
}

func TestKeepOnlyCurrentContext_Errors(t *testing.T) {
	if _, err := KeepOnlyCurrentContext([]byte(strings.Replace(twoContexts, "current-context: prod-eu\n", "", 1))); !errors.Is(err, ErrNoCurrentContext) {
		t.Fatalf("no current-context: %v", err)
	}
	_, err := KeepOnlyCurrentContext([]byte(strings.Replace(twoContexts, "current-context: prod-eu", "current-context: gone", 1)))
	var missing *MissingContextError
	if !errors.As(err, &missing) || missing.Name != "gone" {
		t.Fatalf("missing context: %v", err)
	}
	if _, err := KeepOnlyCurrentContext([]byte("token: fake-token-leak\n: : :\n")); !errors.Is(err, ErrNotAKubeconfig) || strings.Contains(err.Error(), "fake-token") {
		t.Fatalf("not a kubeconfig: %v", err)
	}
	// Pinned sentences: the CLI builds its answer from them.
	if ErrNotAKubeconfig.Error() != "it is not a kubeconfig Sharko can read" ||
		ErrNoCurrentContext.Error() != "it has no current-context, so Sharko cannot tell which cluster you mean" ||
		(&MissingContextError{Name: "x"}).Error() != `its current-context is "x", but it has no context with that name` {
		t.Fatal("a sentence changed")
	}
}
