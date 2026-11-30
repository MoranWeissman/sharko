package ekslivescript

// lo123_test.go — LO-123: three weak spots in scripts/eks-live-test.sh.
//
//	1. register-help described a dialog that no longer exists ("Registration
//	   mode: Direct", "Secret Path", an old option name) and carried a note
//	   about a docs bug that was fixed long ago.
//	2. role-setup failed the whole step when EKS did not yet see a role that
//	   was created seconds before; it now retries.
//	3. teardown ran a bare `aws iam delete-role` that cannot work while the
//	   role still has policies, and then only warned; it now strips the
//	   policies, retries, and counts a role that stays as a leftover.
//
// Nothing here reaches AWS. `aws` and `eksctl` are small shell stubs on a
// temporary PATH; every value is synthetic.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const awsStub = `#!/bin/sh
echo "aws $*" >> "$SHIM_LOG"
case "$1 $2" in
  "sts get-caller-identity") echo 000000000000 ;;
  "iam get-role")
    [ -f "$STATE/role_gone" ] && exit 255
    echo arn:aws:iam::000000000000:role/sharko-eks-live-test-role ;;
  "iam update-assume-role-policy") ;;
  "iam list-role-policies") echo inline-one ;;
  "iam list-attached-role-policies") echo arn:aws:iam::000000000000:policy/synthetic ;;
  "iam list-instance-profiles-for-role") ;;
  "iam delete-role-policy") touch "$STATE/inline_gone" ;;
  "iam detach-role-policy") touch "$STATE/attached_gone" ;;
  "iam delete-role")
    [ "$ROLE_STUCK" = "1" ] && { echo "DeleteConflict" >&2; exit 255; }
    # IAM refuses while a policy is still on the role.
    [ -f "$STATE/inline_gone" ] && [ -f "$STATE/attached_gone" ] || { echo "DeleteConflict: policies" >&2; exit 255; }
    touch "$STATE/role_gone" ;;
  "eks create-access-entry")
    n=$(cat "$STATE/entry_tries" 2>/dev/null || echo 0); n=$((n+1)); echo "$n" > "$STATE/entry_tries"
    if [ "$n" -le "$ENTRY_FAILS" ]; then
      echo "An error occurred (InvalidParameterException) when calling the CreateAccessEntry operation: The specified principalArn is invalid" >&2
      exit 254
    fi ;;
  "eks associate-access-policy") ;;
  "secretsmanager describe-secret") exit 255 ;;
  *) ;;
esac
exit 0
`

const eksctlStub = `#!/bin/sh
echo "eksctl $*" >> "$SHIM_LOG"
[ "$EKSCTL_CLUSTER" = "absent" ] && [ "$1 $2" = "get cluster" ] && exit 255
exit 0
`

type stubRun struct {
	exitCode int
	out      string
	log      string
	tries    string
}

// runWithAWS runs one subcommand with the scripted aws and eksctl stubs.
func runWithAWS(t *testing.T, extraEnv []string, args ...string) stubRun {
	t.Helper()
	work := t.TempDir()
	bin := filepath.Join(work, "bin")
	state := filepath.Join(work, "state")
	for _, d := range []string{bin, state} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{"aws": awsStub, "eksctl": eksctlStub} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Other tools the script may mention are no-ops.
	for _, name := range []string{"kubectl", "helm", "argocd", "curl", "gh", "docker", "git", "kind", "pkill"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	logPath := filepath.Join(work, "shim.log")
	env := []string{
		"PATH=" + bin + string(os.PathListSeparator) + "/usr/bin:/bin:/usr/sbin:/sbin",
		"SHIM_LOG=" + logPath,
		"STATE=" + state,
		"HOME=" + work,
		"TMPDIR=" + work,
		"SHARKO_EKS_TEST_ACCOUNT_ID=000000000000",
		"EKS_TEST_KUBECONFIG=" + filepath.Join(work, "spoke.kubeconfig"),
		"EKS_TEST_ROLE_RETRY_SECONDS=0",
	}
	env = append(env, extraEnv...)
	cmd := exec.Command("/bin/bash", append([]string{scriptPath(t)}, args...)...)
	cmd.Env = env
	cmd.Dir = repoRoot(t)
	cmd.Stdin = strings.NewReader("")
	combined, err := cmd.CombinedOutput()
	res := stubRun{out: string(combined)}
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("running script: %v", err)
		}
		res.exitCode = ee.ExitCode()
	}
	if b, err := os.ReadFile(logPath); err == nil {
		res.log = string(b)
	}
	if b, err := os.ReadFile(filepath.Join(state, "entry_tries")); err == nil {
		res.tries = strings.TrimSpace(string(b))
	}
	return res
}

func TestRegisterHelpDescribesTheDialogThatExists(t *testing.T) {
	res := runScript(t, nil, "register-help")
	if res.exitCode != 0 {
		t.Fatalf("register-help exit %d:\n%s", res.exitCode, res.output())
	}
	out := res.output()
	for _, want := range []string{
		`"Register New Cluster" dialog (baseline, no assumed role)`,
		`Connection managed by:     Sharko (default)`,
		`Credential source:         "Amazon EKS — Use a short-lived token from AWS"`,
		`Secret name (optional):    leave blank`,
		`"Register New Cluster" dialog's "Role ARN" field`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("register-help does not say %q", want)
		}
	}
	for _, banned := range []string{
		"Registration mode",
		"Secret Path",
		"generate a token from cloud identity",
		"pre-existing bug",
		`click "Test cluster"`,
		"Register Cluster dialog",
	} {
		if strings.Contains(out, banned) {
			t.Errorf("register-help still says %q", banned)
		}
	}
}

func TestRoleSetupRetriesUntilTheAccessEntryTakes(t *testing.T) {
	res := runWithAWS(t, []string{"ENTRY_FAILS=2", "ROLE_STUCK=0"}, "role-setup", "--yes")
	if res.exitCode != 0 {
		t.Fatalf("role-setup exit %d after two refusals, want 0:\n%s", res.exitCode, res.out)
	}
	if res.tries != "3" {
		t.Errorf("create-access-entry was called %s times, want 3 (two refusals, then it took)", res.tries)
	}
	if !strings.Contains(res.out, "access entry not accepted yet (try 1/6)") {
		t.Errorf("the wait is not explained to the person running it:\n%s", res.out)
	}
}

func TestRoleSetupGivesUpAfterTheRetriesAndSaysSo(t *testing.T) {
	res := runWithAWS(t, []string{"ENTRY_FAILS=99", "EKS_TEST_ROLE_RETRIES=3"}, "role-setup", "--yes")
	if res.exitCode == 0 {
		t.Fatalf("role-setup passed although every create-access-entry was refused:\n%s", res.out)
	}
	if res.tries != "3" {
		t.Errorf("create-access-entry was called %s times, want exactly the 3 allowed", res.tries)
	}
	if !strings.Contains(res.out, "aws eks create-access-entry failed after 3 tries") {
		t.Errorf("the failure does not say how many tries were made:\n%s", res.out)
	}
}

func TestTeardownStripsPoliciesBeforeDeletingTheRole(t *testing.T) {
	res := runWithAWS(t, []string{"EKSCTL_CLUSTER=absent", "ROLE_STUCK=0"}, "teardown", "--yes")
	if res.exitCode != 0 {
		t.Fatalf("teardown exit %d, want 0:\n%s", res.exitCode, res.out)
	}
	iDel := strings.Index(res.log, "aws iam delete-role --role-name")
	iInline := strings.Index(res.log, "aws iam delete-role-policy")
	iAtt := strings.Index(res.log, "aws iam detach-role-policy")
	if iInline < 0 || iAtt < 0 || iDel < 0 || iInline > iDel || iAtt > iDel {
		t.Errorf("the role's policies must be removed before the role (inline at %d, attached at %d, role at %d):\n%s", iInline, iAtt, iDel, res.log)
	}
	if !strings.Contains(res.out, "nothing left billing") {
		t.Errorf("teardown did not finish clean:\n%s", res.out)
	}
}

func TestTeardownCountsAStuckRoleAsALeftover(t *testing.T) {
	res := runWithAWS(t, []string{"EKSCTL_CLUSTER=absent", "ROLE_STUCK=1"}, "teardown", "--yes")
	if res.exitCode == 0 {
		t.Fatalf("teardown reported success with the IAM role still there:\n%s", res.out)
	}
	for _, want := range []string{
		"could not delete IAM role 'sharko-eks-live-test-role'",
		"LEFTOVER: IAM role 'sharko-eks-live-test-role' still exists",
	} {
		if !strings.Contains(res.out, want) {
			t.Errorf("teardown output does not say %q:\n%s", want, res.out)
		}
	}
}
