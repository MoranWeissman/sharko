package main

import "testing"

// LO-128: the --git-provider help names all three providers Sharko works
// with. It used to say "github or azuredevops", so a Gitea user read that
// their Git host was not supported.
func TestConnectHelp_GitProviderNamesTheThreeProviders_LO128(t *testing.T) {
	f := connectCmd.Flags().Lookup("git-provider")
	if f == nil {
		t.Fatal("connect has no --git-provider flag")
	}
	const want = "Git provider: github, azuredevops or gitea (required)"
	if f.Usage != want {
		t.Errorf("--git-provider help:\n got: %q\nwant: %q", f.Usage, want)
	}
	if f.Usage == "Git provider: github or azuredevops (required)" {
		t.Errorf("the old help that leaves out gitea came back")
	}
}
