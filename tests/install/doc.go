// Package install is the "install and use" suite: one test, TestInstallAndUse,
// that does what a new user does on real kind clusters. It installs ArgoCD,
// installs the Sharko Helm chart with the Sharko image built from this commit,
// sets Sharko up, registers two clusters, adds two catalog add-ons, turns them
// on, checks that they really run on the spokes, turns them off and checks
// that nothing is left.
//
// The commands of the user's path are not copied here. They are read out of
// marked blocks in docs/site by the package docsteps (no build tag, so its
// tests run in every plain `go test ./...`), and run as the docs show them.
//
// Run it with `make test-install`. The suite files carry the build tags
// `e2e` and `install` (they share the kind helpers in tests/e2e/harness), so
// a plain `go test ./...` only compiles the two files without a tag: sweep.go
// and nofakes_test.go.
//
// What the suite must never use on the user path: the in-process server, the
// fake Kubernetes client, the fake Git servers, the demo Git provider, the
// engine chart probe stub, the e2e Git-host allowlist or the test-user seeding.
// nofakes_test.go fails when this package's own source mentions any of them.
package install
