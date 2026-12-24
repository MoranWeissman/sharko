package docsteps

// Use says what the suite does with a marked block.
type Use int

const (
	// Run: the suite runs the command (or writes the file) as the docs show it.
	Run Use = iota
	// Read: the suite takes a value from the block, or checks a fact about it.
	Read
	// Later: parsed now, run by a later story (S4).
	Later
	// Same: never run; it must equal another block after binding, so two pages
	// cannot drift apart.
	Same
)

func (u Use) String() string {
	return [...]string{"run", "read", "parsed now, run in S4", "same as another block"}[u]
}

// Ref names another block's command. The bound words of a Pick that has a
// SameAs must equal the Ref's bound words plus Plus.
type Ref struct {
	ID, Pick string
	Plus     []string
}

// Pick is one command of a block that the suite uses, and how its example
// values are bound. Match words must all be in the command text, and exactly
// one command of the block must match. A word that starts with ^ means the
// whole command must equal the rest.
type Pick struct {
	Name        string
	Match       []string
	Subs        []Sub
	Flags       []FlagSub
	Adds        []Add
	PortForward bool
	SameAs      *Ref
}

// Entry is one marked block the suite expects, and what it is for. A marker in
// the docs that is not here fails, and an entry with no marker fails.
type Entry struct {
	ID    string
	Page  string // under docs/site
	Use   Use
	Why   string
	Text  bool // not shell: the suite reads the text (a yaml file, for example)
	Picks []Pick
}

// The binding of the two Sharko install blocks. Installation and quickstart
// must end up with the same command, so they share this.
var sharkoInstall = Pick{
	Subs: []Sub{{From: "oci://ghcr.io/moranweissman/sharko/sharko", Key: "chart"}},
	Adds: []Add{
		{Args: []string{"--set", "image.repository={image-repo}"}},
		{Args: []string{"--set", "image.tag={image-tag}"}},
		{Args: []string{"--set", "image.pullPolicy=Never"}},
	},
}

// sharkoInstallNS is the same install for a Sharko whose ArgoCD is in another
// namespace: the docs name one setting for it (configuration.md, "Which
// namespace ArgoCD is in"), and nothing else is added.
var sharkoInstallNS = func() Pick {
	p := sharkoInstall
	p.Name = "argocd-ns"
	p.Adds = append(append([]Add{}, p.Adds...), Add{Args: []string{"--set", "argocdNamespace={argocd-ns}"}})
	return p
}()

// argoNS binds the namespace of an ArgoCD command to the run's ArgoCD
// namespace. configuration.md and the first-run page tell the user to use
// their own namespace here.
func argoNS(flag string) []FlagSub { return []FlagSub{{Flag: flag, Key: "argocd-ns"}} }

func withServer(p Pick) Pick {
	p.Adds = append(append([]Add{}, p.Adds...), Add{Args: []string{"--server", "{server}"}})
	return p
}

func cli(id, why string, p Pick) Entry {
	return Entry{ID: id, Page: "cli/commands.md", Use: Run, Why: why, Picks: []Pick{withServer(p)}}
}

// cliPicks is cli for a block with more than one command the suite uses.
func cliPicks(id, why string, picks ...Pick) Entry {
	out := make([]Pick, 0, len(picks))
	for _, p := range picks {
		out = append(out, withServer(p))
	}
	return Entry{ID: id, Page: "cli/commands.md", Use: Run, Why: why, Picks: out}
}

// Manifest is every block the install suite expects, page by page.
var Manifest = []Entry{
	// ---- operator/install-argocd.md (step 3) ----
	{ID: "argocd-helm", Page: "operator/install-argocd.md", Use: Run,
		Why: "the suite runs `helm repo add` from it, and checks the test-setup install is this install plus one line",
		Picks: []Pick{
			{Name: "repo-add", Match: []string{"repo add"}},
			// The namespace is the run's (a user with ArgoCD in another namespace changes it,
			// as install-argocd.md says); the chart --version is the run's (the user picks one
			// in the tested range).
			{Name: "install", Match: []string{"helm install"},
				Flags: []FlagSub{{Flag: "--namespace", Key: "argocd-ns"}, {Flag: "--version", Key: "argocd-chart-version"}}},
		}},
	{ID: "argocd-helm-test-setup", Page: "operator/install-argocd.md", Use: Run,
		Why: "the suite installs ArgoCD with this command",
		Picks: []Pick{{Match: []string{"helm install"},
			Flags: []FlagSub{{Flag: "--namespace", Key: "argocd-ns"}, {Flag: "--version", Key: "argocd-chart-version"}},
			SameAs: &Ref{ID: "argocd-helm", Pick: "install",
				Plus: []string{"--set", `configs.params.server\.insecure=true`}}}}},
	{ID: "argocd-manifest", Page: "operator/install-argocd.md", Use: Read,
		Why: "the suite reads the ArgoCD version from the install URL and checks ArgoCD says the same"},
	{ID: "argocd-wait", Page: "operator/install-argocd.md", Use: Run,
		Why: "the suite waits for ArgoCD the way the docs say", Picks: []Pick{{Flags: argoNS("-n")}}},
	{ID: "argocd-pods", Page: "operator/install-argocd.md", Use: Run,
		Why: "the suite looks at the ArgoCD pods the way the docs say", Picks: []Pick{{Flags: argoNS("-n")}}},

	// ---- getting-started/first-run.md and operator/security.md (step 4) ----
	{ID: "argocd-account-patch", Page: "getting-started/first-run.md", Use: Run, Text: true,
		Why: "the suite writes this file to the run folder"},
	{ID: "argocd-account-apply", Page: "getting-started/first-run.md", Use: Run,
		Why:   "the suite runs this patch command on the file above",
		Picks: []Pick{{Flags: []FlagSub{{Flag: "--patch-file", Key: "patchfile"}, {Flag: "-n", Key: "argocd-ns"}}}}},
	{ID: "argocd-token-cli", Page: "getting-started/first-run.md", Use: Read, Text: true,
		Why: "the suite checks the token commands name the sharko account that the patch makes"},
	{ID: "argocd-smallest-policy", Page: "operator/security.md", Use: Run, Text: true,
		Why: "the suite writes this policy patch file to the run folder"},
	{ID: "argocd-policy-apply", Page: "operator/security.md", Use: Run,
		Why:   "the suite runs this patch command on the policy file",
		Picks: []Pick{{Flags: []FlagSub{{Flag: "--patch-file", Key: "patchfile"}, {Flag: "-n", Key: "argocd-ns"}}}}},

	// ---- getting-started/installation.md (steps 6 and 7) ----
	{ID: "install-sharko", Page: "getting-started/installation.md", Use: Run,
		Why:   "the suite installs Sharko with this command, with the chart from this commit and its image",
		Picks: []Pick{sharkoInstall, sharkoInstallNS}},
	{ID: "sharko-pods", Page: "getting-started/installation.md", Use: Run,
		Why: "the suite looks at the Sharko pod the way the docs say", Picks: []Pick{{}}},
	{ID: "admin-password", Page: "getting-started/installation.md", Use: Run,
		Why:   "the suite reads the first admin password with this command (the base64 decode is done in Go)",
		Picks: []Pick{{}}},
	{ID: "sharko-port-forward", Page: "getting-started/installation.md", Use: Run,
		Why:   "the suite forwards to the service and port this block names (with its own local port)",
		Picks: []Pick{{PortForward: true}}},

	// ---- getting-started/quickstart.md (steps 6, 7 and 10 to 12) ----
	{ID: "quickstart-install-sharko", Page: "getting-started/quickstart.md", Use: Same,
		Why: "must be the same command as the installation page",
		Picks: []Pick{func() Pick {
			p := sharkoInstall
			p.SameAs = &Ref{ID: "install-sharko"}
			return p
		}()}},
	{ID: "quickstart-admin-password", Page: "getting-started/quickstart.md", Use: Same,
		Why:   "must be the same command as the installation page",
		Picks: []Pick{{SameAs: &Ref{ID: "admin-password"}}}},
	{ID: "quickstart-first-addon", Page: "getting-started/quickstart.md", Use: Run,
		Why:   "the suite runs the first add-on of the quickstart (cert-manager) on the second spoke",
		Picks: []Pick{withServer(Pick{Subs: []Sub{{From: "my-cluster", Key: "cluster"}}})}},

	// ---- cli/commands.md (steps 8 to 12) ----
	{ID: "cli-login", Page: "cli/commands.md", Use: Run,
		Why: "the suite logs in with the non-interactive line",
		Picks: []Pick{
			{Match: []string{"--password"}, Subs: []Sub{
				{From: "https://sharko.your-domain.com", Key: "server"}, {From: "mypassword", Key: "password"}}},
			// The same line for a user other than admin (S3: the users it makes log in).
			{Name: "user", Match: []string{"--password"}, Flags: []FlagSub{{Flag: "--username", Key: "username"}},
				Subs: []Sub{{From: "https://sharko.your-domain.com", Key: "server"}, {From: "mypassword", Key: "password"}}},
		}},
	cliPicks("cli-user-passwd", "the suite changes a password with this command, and lists the users with the line next to it",
		Pick{Match: []string{"user passwd"}},
		Pick{Name: "list", Match: []string{"user list"}}),
	cliPicks("cli-connect", "the suite sets up the connection with this command; the gitops-ns run leaves the namespace out, as the docs say to, so the server's setting is used",
		Pick{Flags: []FlagSub{
			{Flag: "--name", Key: "conn-name"}, {Flag: "--git-provider", Key: "git-provider"},
			{Flag: "--git-repo", Key: "git-repo"}, {Flag: "--git-token", Key: "git-token"}},
			Adds: []Add{
				{Args: []string{"--argocd-url", "{argocd-url}"}},
				{Args: []string{"--argocd-token", "{argocd-token}"}},
				{Args: []string{"--argocd-namespace", "{argocd-ns}"}},
			}},
		Pick{Name: "no-ns", Flags: []FlagSub{
			{Flag: "--name", Key: "conn-name"}, {Flag: "--git-provider", Key: "git-provider"},
			{Flag: "--git-repo", Key: "git-repo"}, {Flag: "--git-token", Key: "git-token"}},
			Adds: []Add{
				{Args: []string{"--argocd-url", "{argocd-url}"}},
				{Args: []string{"--argocd-token", "{argocd-token}"}},
			}}),
	cli("cli-connect-test", "the suite tests the connection with this command", Pick{}),
	cli("cli-init", "the suite initializes the repository with this command",
		Pick{Adds: []Add{{Args: []string{"--auto-merge"}}}}),
	cli("cli-add-cluster", "the suite registers the first spoke with the stored-kubeconfig example",
		Pick{Match: []string{"--creds-source secret-kubeconfig"},
			Flags: []FlagSub{{Flag: "--secret-path", Key: "secret"}},
			Subs:  []Sub{{From: "prod-eu", Key: "cluster"}}}),
	cli("cli-list-clusters", "the suite reads the cluster table with this command", Pick{}),
	cli("cli-test-cluster", "the suite tests a cluster with this command",
		Pick{Subs: []Sub{{From: "prod-eu", Key: "cluster"}}}),
	cli("cli-add-to-catalog", "the suite adds an add-on to the catalog with this command",
		Pick{Subs: []Sub{{From: "cert-manager", Key: "addon"}}, Flags: []FlagSub{{Flag: "--version", Key: "version"}}}),
	cli("cli-list-addons", "the suite reads the catalog with this command",
		Pick{Match: []string{"^sharko list-addons"}}),
	cliPicks("cli-enable-addon", "the suite turns an add-on on with this command; the upgrade test also leaves the pull request open",
		Pick{Subs: []Sub{{From: "prod-eu", Key: "cluster"}, {From: "cert-manager", Key: "addon"}},
			Flags: []FlagSub{{Flag: "--version", Key: "version"}, {Flag: "--values-json", Key: "values-json"}}},
		Pick{Name: "leave-pr-open", Subs: []Sub{{From: "prod-eu", Key: "cluster"}, {From: "cert-manager", Key: "addon"}},
			Flags: []FlagSub{{Flag: "--version", Key: "version"}, {Flag: "--values-json", Key: "values-json"}},
			Adds:  []Add{{Args: []string{"--auto-merge=false"}}}}),
	cli("cli-disable-addon", "the suite turns an add-on off with this command",
		Pick{Subs: []Sub{{From: "prod-eu", Key: "cluster"}, {From: "cert-manager", Key: "addon"}}}),
	cli("cli-remove-addon", "the suite removes an add-on from the catalog with this command",
		Pick{Subs: []Sub{{From: "cert-manager", Key: "addon"}}}),

	// ---- user-guide/clusters.md (step 9) ----
	{ID: "cluster-kubeconfig-secret", Page: "user-guide/clusters.md", Use: Run,
		Why:   "the suite makes the stored kubeconfig Secret with this command",
		Picks: []Pick{{Subs: []Sub{{From: "<cluster>", Key: "cluster"}, {From: "<file>", Key: "file"}}}}},

	// ---- S3: change add-ons, users and keys, remove and adopt a cluster ----
	cli("cli-enable-addon-plain", "the suite turns an add-on on with the shortest form",
		Pick{Subs: []Sub{{From: "prod-eu", Key: "cluster"}, {From: "cert-manager", Key: "addon"}}}),
	cli("cli-user-create", "the suite makes users with this command",
		Pick{Subs: []Sub{{From: "anna", Key: "user"}}, Flags: []FlagSub{{Flag: "--role", Key: "role"}}}),
	cliPicks("cli-user-update", "the suite switches a user off and on, and changes a role, with these commands",
		Pick{Name: "role", Match: []string{"--role"}, Subs: []Sub{{From: "anna", Key: "user"}}, Flags: []FlagSub{{Flag: "--role", Key: "role"}}},
		Pick{Name: "enabled", Match: []string{"--enabled"}, Subs: []Sub{{From: "anna", Key: "user"}}, Flags: []FlagSub{{Flag: "--enabled", Key: "enabled"}}}),
	cli("cli-user-delete", "the suite deletes a user with this command",
		Pick{Subs: []Sub{{From: "anna", Key: "user"}}}),
	cli("cli-token-create", "the suite makes API keys with this command",
		Pick{Flags: []FlagSub{{Flag: "--name", Key: "name"}, {Flag: "--role", Key: "role"}, {Flag: "--expires-in-days", Key: "days"}}}),
	cli("cli-token-list", "the suite lists the API keys with this command", Pick{}),
	cli("cli-token-revoke", "the suite revokes an API key with this command",
		Pick{Subs: []Sub{{From: "<name>", Key: "name"}}}),
	{ID: "cli-key-config-file", Page: "cli/overview.md", Use: Run, Text: true,
		Why: "the suite writes the CLI config file of an API key in the shape this block shows (server and token lines)"},
	cliPicks("cli-upgrade-addon", "the suite upgrades and downgrades an add-on with these commands",
		Pick{Name: "all", Match: []string{"^sharko upgrade-addon cert-manager --version v1.21.3"},
			Subs: []Sub{{From: "cert-manager", Key: "addon"}}, Flags: []FlagSub{{Flag: "--version", Key: "version"}}},
		Pick{Name: "cluster", Match: []string{"^sharko upgrade-addon cert-manager --version v1.21.3 --cluster staging"},
			Subs: []Sub{{From: "cert-manager", Key: "addon"}}, Flags: []FlagSub{{Flag: "--version", Key: "version"}, {Flag: "--cluster", Key: "cluster"}}},
		Pick{Name: "dry-run", Match: []string{"--dry-run"},
			Subs: []Sub{{From: "cert-manager", Key: "addon"}}, Flags: []FlagSub{{Flag: "--version", Key: "version"}, {Flag: "--cluster", Key: "cluster"}}},
		Pick{Name: "down-all", Match: []string{"^sharko upgrade-addon cert-manager --version v1.20.5 --allow-downgrade"},
			Subs: []Sub{{From: "cert-manager", Key: "addon"}}, Flags: []FlagSub{{Flag: "--version", Key: "version"}}},
		Pick{Name: "down-cluster", Match: []string{"^sharko upgrade-addon cert-manager --version v1.20.5 --cluster staging --allow-downgrade"},
			Subs: []Sub{{From: "cert-manager", Key: "addon"}}, Flags: []FlagSub{{Flag: "--version", Key: "version"}, {Flag: "--cluster", Key: "cluster"}}}),
	cliPicks("cli-remove-cluster", "the suite reads the consequences, then removes a cluster, with these commands",
		Pick{Name: "consequences", Match: []string{"^sharko unregister-consequences <name>"}, Subs: []Sub{{From: "<name>", Key: "cluster"}}},
		Pick{Name: "all", Match: []string{"^sharko remove-cluster <name> -y"}, Subs: []Sub{{From: "<name>", Key: "cluster"}}},
		Pick{Name: "git", Match: []string{"--cleanup git"}, Subs: []Sub{{From: "<name>", Key: "cluster"}}}),
	cli("cli-pr-wait", "the suite waits for a pull request the way the docs say",
		Pick{Match: []string{"pr wait"}, Subs: []Sub{{From: "<id>", Key: "pr"}}}),
	{ID: "cli-adopt", Page: "user-guide/clusters.md", Use: Run,
		Why: "the suite previews, adopts and acknowledges warnings with these commands",
		Picks: []Pick{
			withServer(Pick{Name: "dry-run", Match: []string{"--dry-run"}, Subs: []Sub{{From: "my-cluster", Key: "cluster"}}}),
			withServer(Pick{Name: "yes", Match: []string{"^sharko adopt my-cluster --yes"}, Subs: []Sub{{From: "my-cluster", Key: "cluster"}}}),
			withServer(Pick{Name: "ack", Match: []string{"--acknowledge"}, Subs: []Sub{{From: "my-cluster", Key: "cluster"}},
				Flags: []FlagSub{{Flag: "--acknowledge", Key: "ack"}}}),
		}},
	{ID: "cluster-secret-by-hand", Page: "user-guide/clusters.md", Use: Run, Text: true,
		Why: "the suite gives ArgoCD a cluster with this Secret, as a user without the argocd command would"},
	cli("cli-connect-list", "the suite lists the connections with this command", Pick{}),
	{ID: "values-validate-config", Page: "user-guide/values-editing.md", Use: Run,
		Why: "the suite checks a values file in a checkout of the repo with this command", Picks: []Pick{{}}},

	// ---- operator/upgrading-and-rollback.md (TestUpgradeAndRollback) ----
	{ID: "sharko-upgrade", Page: "operator/upgrading-and-rollback.md", Use: Run,
		Why: "the upgrade test runs this `helm upgrade` with the chart from this commit and its image. The docs --version is bound to the candidate chart's own version",
		Picks: []Pick{{
			// The version word is bound first: the chart path that goes in next can hold the same digits.
			Subs: []Sub{
				{From: "4.2.2", Key: "chart-version"},
				{From: "oci://ghcr.io/moranweissman/sharko/sharko", Key: "chart"},
				{From: "sharko-values.yaml", Key: "values"},
			},
			Adds: sharkoInstall.Adds,
		}}},
	{ID: "sharko-upgrade-check", Page: "operator/upgrading-and-rollback.md", Use: Run,
		Why: "the upgrade test looks at the pods and asks the health address, the way the page says",
		Picks: []Pick{
			{Name: "pods", Match: []string{"^kubectl get pods -n sharko"}},
			{Name: "health", Match: []string{"wget -qO-", "/api/v1/health"}},
		}},
	{ID: "engine-pin-calls", Page: "operator/upgrading-and-rollback.md", Use: Read, Text: true,
		Why: "the upgrade test makes these three calls with its own HTTP client; it reads the method, path and body from the curl lines. curl itself is never run"},
	{ID: "sharko-rollback", Page: "operator/upgrading-and-rollback.md", Use: Run,
		Why: "the upgrade test runs the history and the one-step rollback; the form with a revision number is only checked to be there",
		Picks: []Pick{
			{Name: "history", Match: []string{"^helm history sharko -n sharko"}},
			{Name: "rollback", Match: []string{"^helm rollback sharko -n sharko"}},
			{Name: "rollback-to", Match: []string{"^helm rollback sharko 3 -n sharko"}},
		}},

	// ---- operator/supply-chain.md (TestUpgradeAndRollback, step P1) ----
	{ID: "verify-image", Page: "operator/supply-chain.md", Use: Read, Text: true,
		Why: "the upgrade test takes the signer identity and issuer from this block and checks the previous release's image with them"},
	{ID: "verify-chart", Page: "operator/supply-chain.md", Use: Read, Text: true,
		Why: "the upgrade test takes the signer identity and issuer from this block and checks the previous release's chart with them"},
	{ID: "verify-cli", Page: "operator/supply-chain.md", Use: Read, Text: true,
		Why: "the upgrade test takes the signer identity and issuer from this block and checks the previous release's CLI archive with them"},

	// ---- getting-started/check-your-install.md (S5a: make verify-install, tests/verifyinstall) ----
	{ID: "check-version", Page: "getting-started/check-your-install.md", Use: Run,
		Why: "the user check prints the CLI and server version with this command", Picks: []Pick{withServer(Pick{})}},
	{ID: "check-login", Page: "getting-started/check-your-install.md", Use: Run,
		Why: "the user check logs in with this command; the password goes in on stdin",
		Picks: []Pick{{Subs: []Sub{{From: "https://sharko.your-domain.com", Key: "server"}},
			Flags: []FlagSub{{Flag: "--username", Key: "username"}}}}},
	{ID: "check-list-clusters", Page: "getting-started/check-your-install.md", Use: Run,
		Why: "the user check reads the cluster table with this command", Picks: []Pick{withServer(Pick{})}},
	{ID: "check-list-addons", Page: "getting-started/check-your-install.md", Use: Run,
		Why: "the user check reads the catalog with this command", Picks: []Pick{withServer(Pick{})}},
	{ID: "check-add", Page: "getting-started/check-your-install.md", Use: Run,
		Why:   "the user check adds the test add-on (sharko-verify, from podinfo) and turns it on with this command",
		Picks: []Pick{withServer(Pick{Subs: []Sub{{From: "my-cluster", Key: "cluster"}}})}},
	{ID: "check-pods", Page: "getting-started/check-your-install.md", Use: Run,
		Why: "the user check looks at the pods of the test add-on with this read-only command, when a kube context is given", Picks: []Pick{{}}},
	{ID: "check-disable", Page: "getting-started/check-your-install.md", Use: Run,
		Why:   "the user check turns the test add-on off with this command",
		Picks: []Pick{withServer(Pick{Subs: []Sub{{From: "my-cluster", Key: "cluster"}}})}},
	{ID: "check-remove", Page: "getting-started/check-your-install.md", Use: Run,
		Why: "the user check removes the test add-on from the catalog with this command", Picks: []Pick{withServer(Pick{})}},
}
