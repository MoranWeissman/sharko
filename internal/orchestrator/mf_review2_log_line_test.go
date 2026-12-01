package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/MoranWeissman/sharko/internal/logging"
)

// mf_review2_log_line_test.go — MF review 2, findings 2 and 20.
//
// The answers used to say "the server log has the error Kubernetes gave",
// and the release notes said the raw error is in the server log. It is not:
// the handler `sharko serve` installs swaps every error value for its type
// chain (credsafe.LogClass) before the line is written. This test writes the
// line the answers point at, through that same handler, and checks what is
// really in it: the step and the type chain, never Kubernetes' words.
func TestLogAnswerFailure_LineNamesStepAndType_NotTheText(t *testing.T) {
	const marker = "kube-words-marker"
	for name, err := range map[string]error{
		"forbidden": apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "cluster-prod", fmt.Errorf("%s user cannot get", marker)),
		"internal":  apierrors.NewInternalError(fmt.Errorf("%s etcd said no", marker)),
		"wrapped":   fmt.Errorf("reading connection: %w", apierrors.NewInternalError(fmt.Errorf("%s", marker))),
	} {
		t.Run(name, func(t *testing.T) {
			buf := captureServeChainLogs(t)
			ctx := logging.WithRequestID(context.Background(), upgradeLogRequestID)
			LogAnswerFailure(ctx, "unadopt_read_connection", "prod-eu", err)
			line := buf.String()
			if !strings.Contains(line, `"msg":"a step failed; the answer names the kind of failure"`) {
				t.Fatalf("no answer-failure line was written; log:\n%s", line)
			}
			if strings.Contains(line, marker) {
				t.Errorf("the log line carries Kubernetes' own words %q; log:\n%s", marker, line)
			}
			for _, want := range []string{`"step":"unadopt_read_connection"`, `chain=`, `*errors.StatusError`, `"request_id":"` + upgradeLogRequestID + `"`} {
				if !strings.Contains(line, want) {
					t.Errorf("the log line lacks %s; log:\n%s", want, line)
				}
			}
		})
	}
}
