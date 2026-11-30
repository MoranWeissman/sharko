package api

// MF-LAST 3. Two answers in this package carried a Go error's own text: the
// take over's 207 when the swap on the cluster's ArgoCD connection failed
// ("...could not take ownership of its ArgoCD connection: <error>"), and the
// un-adopt's 502 when it stopped before changing anything (the whole of
// err.Error()). That text quotes the Secret, the namespace and whatever
// Kubernetes or the Git host said. Now each answer is Sharko's own sentence,
// picked from the error's type; the error itself goes to the server log on a
// line that carries the request id.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stesting "k8s.io/client-go/testing"

	"github.com/MoranWeissman/sharko/internal/appsets"
	"github.com/MoranWeissman/sharko/internal/argosecrets"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/takeover"
)

// mfLastWords is in every made-up error below. An answer that carries it
// carried the error's own text.
const mfLastWords = "zz9-raw-words"

var mfLastSecrets = schema.GroupResource{Resource: "secrets"}

// The old take over answer, with the error after a colon. It must never come
// back, whatever the error is.
const oldTakeoverSwapPrefix = "The Git side of taking over prod-eu is done, but Sharko could not take ownership of its ArgoCD connection: "

func TestTakeoverSwapFailedMessage_ExactSentences(t *testing.T) {
	inner := errors.New(mfLastWords)
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"not allowed", apierrors.NewForbidden(mfLastSecrets, "prod-eu", inner),
			"The Git side of taking over prod-eu is done, but Sharko could not take ownership of its ArgoCD connection. Kubernetes did not let Sharko change the cluster's ArgoCD connection. Check that Sharko is allowed to update Secrets in the ArgoCD namespace. Nothing was deleted. Fix the problem and run the takeover again — it is safe to repeat."},
		{"conflict", apierrors.NewConflict(mfLastSecrets, "prod-eu", inner),
			"The Git side of taking over prod-eu is done, but Sharko could not take ownership of its ArgoCD connection. Something else changed the cluster's ArgoCD connection while Sharko was writing to it. Nothing was deleted. Fix the problem and run the takeover again — it is safe to repeat."},
		{"gone", apierrors.NewNotFound(mfLastSecrets, "prod-eu"),
			"The Git side of taking over prod-eu is done, but Sharko could not take ownership of its ArgoCD connection. The cluster's ArgoCD connection was not there when Sharko tried to change it. Nothing was deleted. Fix the problem and run the takeover again — it is safe to repeat."},
		{"timeout", apierrors.NewTimeoutError(mfLastWords, 5),
			"The Git side of taking over prod-eu is done, but Sharko could not take ownership of its ArgoCD connection. Kubernetes did not answer in time when Sharko tried to change the cluster's ArgoCD connection. Nothing was deleted. Fix the problem and run the takeover again — it is safe to repeat."},
		{"anything else", fmt.Errorf("taking over secret %q in namespace %q: %w", "prod-eu", "argocd", inner),
			"The Git side of taking over prod-eu is done, but Sharko could not take ownership of its ArgoCD connection. Sharko could not change the cluster's ArgoCD connection. The server log has the error Kubernetes gave. Nothing was deleted. Fix the problem and run the takeover again — it is safe to repeat."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := TakeoverSwapFailedMessage("prod-eu", tc.err)
			if got != tc.want {
				t.Errorf("message:\n got %q\nwant %q", got, tc.want)
			}
			if strings.Contains(got, mfLastWords) || strings.HasPrefix(got, oldTakeoverSwapPrefix) {
				t.Errorf("the answer carries the error's own text: %q", got)
			}
		})
	}
}

// TestTakeover_SwapFails_AnswerHasNoKubernetesWords drives the real handler
// to the swap and makes Kubernetes turn the write down.
func TestTakeover_SwapFails_AnswerHasNoKubernetesWords(t *testing.T) {
	gp := newTakeoverFakeGP()
	autoMerge := true
	_, router, k8s := takeoverTestServer(t, gp,
		[]*corev1.Secret{brownfieldSecret("prod-eu", map[string]string{"env": "prod"}, nil)},
		fakeAppSetReader{list: []appsets.ApplicationSetInfo{unsafeAppSet("legacy-addons", "env")}})

	// Only the swap stamps Sharko's ownership label, so only the swap fails.
	swapRefused := false
	k8s.PrependReactor("update", "secrets", func(action k8stesting.Action) (bool, runtime.Object, error) {
		s, ok := action.(k8stesting.UpdateAction).GetObject().(*corev1.Secret)
		if !ok || s.Labels[argosecrets.LabelManagedBy] != argosecrets.ManagedByValue {
			return false, nil, nil
		}
		swapRefused = true
		return true, nil, apierrors.NewForbidden(mfLastSecrets, "prod-eu",
			errors.New(`User "system:serviceaccount:sharko:sharko" cannot update resource "secrets" `+mfLastWords))
	})

	req := roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/takeover", "admin",
		TakeoverRequest{Yes: true, AutoMerge: &autoMerge, AcknowledgedFindings: []string{takeover.FindingAppSetSafety, takeover.FindingSecretOwner}})
	req.Header.Set("X-Request-ID", "req-mf-last-takeover")
	w := httptest.NewRecorder()
	logs := captureSlog(t, func() { router.ServeHTTP(w, req) })

	if !swapRefused {
		t.Fatalf("the test never reached the swap (status %d, body %s)", w.Code, w.Body.String())
	}
	if w.Code != http.StatusMultiStatus {
		t.Fatalf("got %d, want 207 (body=%s)", w.Code, w.Body.String())
	}
	var resp TakeoverResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	const want = "The Git side of taking over prod-eu is done, but Sharko could not take ownership of its ArgoCD connection. Kubernetes did not let Sharko change the cluster's ArgoCD connection. Check that Sharko is allowed to update Secrets in the ArgoCD namespace. Nothing was deleted. Fix the problem and run the takeover again — it is safe to repeat."
	if resp.Status != "partial" || resp.Message != want {
		t.Errorf("status %q, message:\n got %q\nwant %q", resp.Status, resp.Message, want)
	}
	for _, banned := range []string{mfLastWords, "system:serviceaccount", "is forbidden", oldTakeoverSwapPrefix} {
		if strings.Contains(w.Body.String(), banned) {
			t.Errorf("the answer carries %q: %s", banned, w.Body.String())
		}
	}
	assertLogLineWithRequestID(t, logs, "take over: Git is done, but Sharko could not take ownership of the cluster's ArgoCD connection", "req-mf-last-takeover")
}

// The un-adopt 502 sentences, whole.
const (
	wantUnadoptStoppedConnection = "Sharko did not un-adopt cluster prod-eu, because it could not read the cluster's ArgoCD connection to check that Sharko adopted it. Nothing was changed. The server log for this request id has the error Kubernetes gave."
	wantUnadoptStoppedGit        = "Sharko did not un-adopt cluster prod-eu, because it could not read the cluster's files in Git or work out what to remove from them. Nothing was changed. The server log for this request id has the reason."
)

func TestUnadoptStoppedMessage_ExactSentences(t *testing.T) {
	inner := errors.New(mfLastWords)
	k8sErr := fmt.Errorf("checking adopted annotation for cluster %q: %w", "prod-eu",
		fmt.Errorf("getting secret %q in namespace %q: %w", "prod-eu", "argocd", apierrors.NewInternalError(inner)))
	if got := UnadoptStoppedMessage("prod-eu", k8sErr); got != wantUnadoptStoppedConnection {
		t.Errorf("connection read failed:\n got %q\nwant %q", got, wantUnadoptStoppedConnection)
	}
	gitErr := fmt.Errorf("Sharko stopped before un-adopting cluster %s: %w", "prod-eu", inner)
	if got := UnadoptStoppedMessage("prod-eu", gitErr); got != wantUnadoptStoppedGit {
		t.Errorf("Git read failed:\n got %q\nwant %q", got, wantUnadoptStoppedGit)
	}
}

// listFailsGP is the take over fake whose folder listing fails, so the v4
// un-adopt cannot work out which values files to remove.
type listFailsGP struct{ *takeoverFakeGP }

func (f listFailsGP) ListDirectory(context.Context, string, string) ([]string, error) {
	return nil, errors.New("the Git host said: " + mfLastWords + " https://git.example.invalid/o/r")
}

func TestUnadopt_StopsBeforeChanging_AnswerHasNoRawWords(t *testing.T) {
	t.Run("the Git read fails", func(t *testing.T) {
		gp := newTakeoverFakeGP()
		gp.files[orchestrator.V4ManagedClustersPath] = []byte("clusters:\n  - name: prod-eu\n")
		_, router, _ := takeoverTestServer(t, listFailsGP{gp}, []*corev1.Secret{adoptedSecretForUnadopt("prod-eu")}, fakeAppSetReader{})

		body, logs := runUnadoptStopped(t, router, "req-mf-last-unadopt-git")
		if body["error"] != wantUnadoptStoppedGit {
			t.Errorf("error:\n got %q\nwant %q", body["error"], wantUnadoptStoppedGit)
		}
		if body["cause"] != "" {
			t.Errorf("a plain Git error got a cause: %q", body["cause"])
		}
		assertLogLineWithRequestID(t, logs, "un-adopt: Sharko stopped before changing anything", "req-mf-last-unadopt-git")
	})

	t.Run("the read of the connection fails", func(t *testing.T) {
		gp := newTakeoverFakeGP()
		gp.files[orchestrator.V4ManagedClustersPath] = []byte("clusters:\n  - name: prod-eu\n")
		_, router, k8s := takeoverTestServer(t, gp, []*corev1.Secret{adoptedSecretForUnadopt("prod-eu")}, fakeAppSetReader{})
		k8s.PrependReactor("get", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewInternalError(errors.New(mfLastWords))
		})

		body, logs := runUnadoptStopped(t, router, "req-mf-last-unadopt-k8s")
		if body["error"] != wantUnadoptStoppedConnection {
			t.Errorf("error:\n got %q\nwant %q", body["error"], wantUnadoptStoppedConnection)
		}
		// shapeError names only the kind of a Kubernetes error that is not
		// on its safe list.
		if want := "kubernetes rejected the request (reason: InternalError)"; body["cause"] != want {
			t.Errorf("cause = %q, want %q", body["cause"], want)
		}
		assertLogLineWithRequestID(t, logs, "un-adopt: Sharko stopped before changing anything", "req-mf-last-unadopt-k8s")
	})
}

func runUnadoptStopped(t *testing.T, router http.Handler, requestID string) (map[string]string, string) {
	t.Helper()
	req := roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/unadopt", "admin", map[string]interface{}{"yes": true})
	req.Header.Set("X-Request-ID", requestID)
	w := httptest.NewRecorder()
	logs := captureSlog(t, func() { router.ServeHTTP(w, req) })
	if w.Code != http.StatusBadGateway {
		t.Fatalf("got %d, want 502 (body=%s)", w.Code, w.Body.String())
	}
	for _, banned := range []string{mfLastWords, "git.example.invalid", "getting secret", "checking adopted annotation", "Sharko stopped before un-adopting"} {
		if strings.Contains(w.Body.String(), banned) {
			t.Errorf("the answer carries %q: %s", banned, w.Body.String())
		}
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["request_id"] != requestID {
		t.Errorf("request_id = %q, want %q", body["request_id"], requestID)
	}
	return body, logs
}

// assertLogLineWithRequestID finds the one log line with msg and checks it
// carries the request id the answer carries, and an error.
func assertLogLineWithRequestID(t *testing.T, logs, msg, requestID string) {
	t.Helper()
	for _, line := range strings.Split(logs, "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil || rec["msg"] != msg {
			continue
		}
		if rec["request_id"] != requestID {
			t.Errorf("the log line has request_id %v, want %q: %s", rec["request_id"], requestID, line)
		}
		if _, ok := rec["error"]; !ok {
			t.Errorf("the log line has no error: %s", line)
		}
		return
	}
	t.Errorf("no log line %q in:\n%s", msg, logs)
}
