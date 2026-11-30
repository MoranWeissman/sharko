package main

// add_cluster_creds_flags_test.go — ep3 fix 2, 16 and 20. `sharko add-cluster`
// can say how Sharko gets the cluster's credentials, `add-clusters
// --from-provider` needs no dummy name, and `unadopt-cluster` names the real
// annotation.

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// runAddClusterCapturingBody runs add-cluster with the given flags against a
// test server and returns the JSON body the command sent.
func runAddClusterCapturingBody(t *testing.T, flags map[string]string) (map[string]any, error) {
	t.Helper()
	var got map[string]any
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "cluster": map[string]any{"name": "prod-eu"}})
	})
	resetFlags(addClusterCmd)
	setFlags(t, addClusterCmd, flags)
	_, err := captureStdoutT(t, func() error {
		return addClusterCmd.RunE(addClusterCmd, []string{"prod-eu"})
	})
	return got, err
}

func TestAddCluster_EKSTokenFlagsReachTheRequestBody(t *testing.T) {
	got, err := runAddClusterCapturingBody(t, map[string]string{
		"creds-source": "eks-token",
		"region":       "eu-west-1",
		"role-arn":     "arn:aws:iam::123456789012:role/sharko-access",
		"secret-path":  "clusters/prod-eu",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"name": "prod-eu", "addons": map[string]any{}, "region": "eu-west-1",
		"creds_source": "eks-token", "provider": "eks",
		"role_arn": "arn:aws:iam::123456789012:role/sharko-access", "secret_path": "clusters/prod-eu",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %v\nwant %v", got, want)
	}
}

func TestAddCluster_SecretKubeconfigFlagsReachTheRequestBody(t *testing.T) {
	got, err := runAddClusterCapturingBody(t, map[string]string{
		"creds-source": "secret-kubeconfig",
		"secret-path":  "clusters/prod-eu",
		"region":       "eu-west-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"name": "prod-eu", "addons": map[string]any{}, "region": "eu-west-1",
		"creds_source": "secret-kubeconfig", "provider": "eks", "secret_path": "clusters/prod-eu",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %v\nwant %v", got, want)
	}
}

// twoContextKubeconfig is a whole kubeconfig with two clusters and two
// logins; current-context picks prod-eu.
const twoContextKubeconfig = `apiVersion: v1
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

func TestAddCluster_InlineKubeconfigFileIsSentAsKubeconfig(t *testing.T) {
	f := filepath.Join(t.TempDir(), "kc.yaml")
	if err := os.WriteFile(f, []byte(twoContextKubeconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := runAddClusterCapturingBody(t, map[string]string{
		"creds-source": "inline-kubeconfig", "kubeconfig-file": f,
	})
	if err != nil {
		t.Fatal(err)
	}
	sent, _ := got["kubeconfig"].(string)
	delete(got, "kubeconfig")
	want := map[string]any{
		"name": "prod-eu", "addons": map[string]any{}, "region": "",
		"creds_source": "inline-kubeconfig", "provider": "kubeconfig",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %v\nwant %v", got, want)
	}
	// LO-90: only the current context, its cluster and its login are sent.
	for _, kept := range []string{"https://prod-eu.example.invalid", "fake-token-prod-eu", "current-context: prod-eu"} {
		if !strings.Contains(sent, kept) {
			t.Errorf("the chosen cluster lost %q:\n%s", kept, sent)
		}
	}
	for _, dropped := range []string{"other-team", "fake-token-other-team"} {
		if strings.Contains(sent, dropped) {
			t.Errorf("a cluster the person did not choose was sent (%q):\n%s", dropped, sent)
		}
	}
}

// LO-90: a file that does not say which context to use is refused before
// anything is sent, with a sentence that names the fix and no file content.
func TestAddCluster_KubeconfigFileWithoutCurrentContext_IsRefused(t *testing.T) {
	dir := t.TempDir()
	noCurrent := filepath.Join(dir, "none.yaml")
	if err := os.WriteFile(noCurrent, []byte(strings.Replace(twoContextKubeconfig, "current-context: prod-eu\n", "", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	wrongCurrent := filepath.Join(dir, "wrong.yaml")
	if err := os.WriteFile(wrongCurrent, []byte(strings.Replace(twoContextKubeconfig, "current-context: prod-eu", "current-context: gone", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	notKC := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(notKC, []byte("token: fake-token-leak\n: : :\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ file, want string }{
		{noCurrent, "the kubeconfig file " + noCurrent + " cannot be used: it has no current-context, so Sharko cannot tell which cluster you mean. Pick the cluster with: kubectl config use-context <context> --kubeconfig " + noCurrent},
		{wrongCurrent, "the kubeconfig file " + wrongCurrent + ` cannot be used: its current-context is "gone", but it has no context with that name. Pick the cluster with: kubectl config use-context <context> --kubeconfig ` + wrongCurrent},
		{notKC, "the kubeconfig file " + notKC + " cannot be used: it is not a kubeconfig Sharko can read."},
	}
	for _, tc := range cases {
		got, err := runAddClusterCapturingBody(t, map[string]string{"creds-source": "inline-kubeconfig", "kubeconfig-file": tc.file})
		if err == nil || err.Error() != tc.want {
			t.Errorf("err = %v\nwant %s", err, tc.want)
		}
		if got != nil {
			t.Errorf("something was sent for %s: %v", tc.file, got)
		}
		if err != nil && strings.Contains(err.Error(), "fake-token") {
			t.Errorf("the file content shows in the error: %v", err)
		}
	}
}

func TestAddCluster_ConnectionManagedByUserIsSent_SharkoIsNot(t *testing.T) {
	got, err := runAddClusterCapturingBody(t, map[string]string{"creds-source": "eks-token", "connection-managed-by": "user"})
	if err != nil {
		t.Fatal(err)
	}
	if got["connection_managed_by"] != "user" {
		t.Errorf("connection_managed_by = %v, want user", got["connection_managed_by"])
	}
	got, err = runAddClusterCapturingBody(t, map[string]string{"creds-source": "eks-token", "connection-managed-by": "sharko"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["connection_managed_by"]; ok {
		t.Errorf("the default owner must not be sent, got %v", got["connection_managed_by"])
	}
}

func TestAddCluster_NoNewFlagsKeepsTheOldBody(t *testing.T) {
	got, err := runAddClusterCapturingBody(t, map[string]string{"region": "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"name": "prod-eu", "addons": map[string]any{}, "region": "us-east-1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %v\nwant %v", got, want)
	}
}

func TestAddCluster_WrongFlagMixIsRefusedBeforeAnythingIsSent(t *testing.T) {
	f := filepath.Join(t.TempDir(), "kc.yaml")
	_ = os.WriteFile(f, []byte("x: y\n"), 0o600)
	cases := []struct {
		name  string
		flags map[string]string
		want  string
	}{
		{"unknown source", map[string]string{"creds-source": "magic"}, `unknown --creds-source "magic" (use eks-token, secret-kubeconfig or inline-kubeconfig)`},
		{"unknown owner", map[string]string{"connection-managed-by": "bob"}, `unknown --connection-managed-by "bob" (use "sharko" or "user")`},
		{"inline with secret path", map[string]string{"creds-source": "inline-kubeconfig", "secret-path": "a"}, "--secret-path cannot be used with --creds-source inline-kubeconfig"},
		{"inline with region", map[string]string{"creds-source": "inline-kubeconfig", "region": "r"}, "--region cannot be used with --creds-source inline-kubeconfig"},
		{"inline with role", map[string]string{"creds-source": "inline-kubeconfig", "role-arn": "r"}, "--role-arn cannot be used with --creds-source inline-kubeconfig"},
		{"file with eks", map[string]string{"creds-source": "eks-token", "kubeconfig-file": f}, "--kubeconfig-file can only be used with --creds-source inline-kubeconfig"},
		{"file with no source", map[string]string{"kubeconfig-file": f}, "--kubeconfig-file needs --creds-source inline-kubeconfig"},
		{"missing file", map[string]string{"creds-source": "inline-kubeconfig", "kubeconfig-file": "/nonexistent/kc"}, "could not read the kubeconfig file"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			called := false
			startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) { called = true })
			resetFlags(addClusterCmd)
			setFlags(t, addClusterCmd, c.flags)
			_, err := captureStdoutT(t, func() error {
				return addClusterCmd.RunE(addClusterCmd, []string{"prod-eu"})
			})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error = %v, want it to contain %q", err, c.want)
			}
			if called {
				t.Error("a request was sent although the flags were refused")
			}
		})
	}
}

func TestAddCluster_HelpGivesOneExamplePerSource(t *testing.T) {
	for _, want := range []string{
		"sharko add-cluster prod-eu --creds-source eks-token --region eu-west-1 --role-arn",
		"sharko add-cluster prod-eu --creds-source secret-kubeconfig --secret-path clusters/prod-eu",
		"sharko add-cluster prod-eu --creds-source inline-kubeconfig --kubeconfig-file ./prod-eu.kubeconfig",
		"sharko add-cluster prod-eu --creds-source eks-token --connection-managed-by user",
	} {
		if !strings.Contains(addClusterCmd.Long, want) {
			t.Errorf("help is missing the example %q", want)
		}
	}
}

// Fix 16: --from-provider needs no name; the old form still parses.
func TestAddClusters_FromProviderNeedsNoName(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"clusters": []map[string]any{{"name": "a", "registered": true}}})
	})
	for _, args := range [][]string{{}, {"ignored"}} {
		resetFlags(addClustersCmd)
		setFlags(t, addClustersCmd, map[string]string{"from-provider": "true"})
		if err := addClustersCmd.Args(addClustersCmd, args); err != nil {
			t.Errorf("args %v refused: %v", args, err)
		}
		out, err := captureStdoutT(t, func() error { return addClustersCmd.RunE(addClustersCmd, args) })
		if err != nil || !strings.Contains(out, "All provider clusters are already registered.") {
			t.Errorf("args %v: err=%v out=%q", args, err, out)
		}
	}
}

func TestAddClusters_WithoutFromProviderStillNeedsNames(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {})
	resetFlags(addClustersCmd)
	_, err := captureStdoutT(t, func() error { return addClustersCmd.RunE(addClustersCmd, nil) })
	want := "give the cluster names as a comma-separated list (for example: sharko add-clusters prod-eu,prod-us), or use --from-provider"
	if err == nil || err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
}

func TestAddClusters_HelpShowsTheNameIsOptional(t *testing.T) {
	if addClustersCmd.Use != "add-clusters [cluster1,cluster2,...]" {
		t.Errorf("Use = %q", addClustersCmd.Use)
	}
	if !strings.Contains(addClustersCmd.Long, "sharko add-clusters --from-provider") {
		t.Error("help has no example of --from-provider on its own")
	}
}

// Fix 20: the help names the annotation Sharko really writes, and not the old one.
func TestUnadoptHelp_NamesTheRealAnnotation(t *testing.T) {
	// The whole sentence, so the old doubled-prefix text cannot pass: it
	// contained "sharko.dev/adopted annotation" as a substring.
	want := "The cluster must carry the sharko.dev/adopted annotation, which\nSharko puts on a cluster when you adopt it."
	if !strings.Contains(unadoptClusterCmd.Long, want) {
		t.Errorf("help does not say the exact sentence %q:\n%s", want, unadoptClusterCmd.Long)
	}
	if strings.Contains(unadoptClusterCmd.Long, "sharko.sharko.dev") {
		t.Error("help still names the old doubled-prefix annotation")
	}
}

// ep3 review G8: the server accepts --role-arn with a stored kubeconfig and
// uses it to read that kubeconfig, so the CLI must send it, not refuse it.
func TestAddCluster_SecretKubeconfigAcceptsARoleArn(t *testing.T) {
	got, err := runAddClusterCapturingBody(t, map[string]string{
		"creds-source": "secret-kubeconfig",
		"secret-path":  "clusters/prod-eu",
		"role-arn":     "arn:aws:iam::123456789012:role/sharko-access",
	})
	if err != nil {
		t.Fatalf("the CLI refused --role-arn with secret-kubeconfig: %v", err)
	}
	if got["role_arn"] != "arn:aws:iam::123456789012:role/sharko-access" || got["secret_path"] != "clusters/prod-eu" {
		t.Errorf("body = %v, want role_arn and secret_path sent", got)
	}
}

// ep3 review G7 + G8: the help says the plain truth about inline credentials
// (off by default, an admin turns it on) and about --role-arn.
func TestAddClusterHelp_InlineIsOffByDefaultAndRoleArnWording(t *testing.T) {
	long := addClusterCmd.Long
	for _, want := range []string{
		"This source is off by default. An admin has to turn on\n                     \"Allow legacy inline credentials\" in Settings first.",
		"backend. Give its name with --secret-path. --role-arn is\n                     optional: it is the AWS role Sharko takes on to read it.",
	} {
		if !strings.Contains(long, want) {
			t.Errorf("help is missing %q", want)
		}
	}
	flag := addClusterCmd.Flags().Lookup("role-arn")
	if flag == nil || flag.Usage != "AWS role Sharko takes on to reach this cluster (not with inline-kubeconfig)" {
		t.Errorf("role-arn flag help = %v", flag)
	}
	if strings.Contains(flag.Usage, "eks-token source only") {
		t.Error("role-arn flag help still says eks-token only")
	}
}

// LO-90: the help says only the current context is sent, and no longer says
// the file is handed over as it is.
func TestAddCluster_KubeconfigFileHelp_SaysOnlyTheCurrentContextIsSent(t *testing.T) {
	usage := addClusterCmd.Flags().Lookup("kubeconfig-file").Usage
	if want := "Path to a kubeconfig file. Only its current context is sent (inline-kubeconfig source only)"; usage != want {
		t.Errorf("flag help:\n%s\nwant:\n%s", usage, want)
	}
	if strings.Contains(usage, "to hand to Sharko") {
		t.Error("the old flag help is back")
	}
	long := strings.Join(strings.Fields(addClusterCmd.Long), " ")
	if want := "Give the file with --kubeconfig-file. Only its current context goes to Sharko; every other cluster and login in the file stays on your machine."; !strings.Contains(long, want) {
		t.Errorf("long help does not say:\n%s", want)
	}
}
