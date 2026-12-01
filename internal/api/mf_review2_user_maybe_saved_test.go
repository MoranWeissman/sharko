package api

import (
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stesting "k8s.io/client-go/testing"
)

// mf_review2_user_maybe_saved_test.go — MF review 2, finding 7.
//
// The user list write landed, but its answer was lost (a timeout), and the
// read that should have told whether it landed failed too. The answer said
// "Sharko could not save the new user", and a second try then said the user
// already exists. Now the answer says Sharko cannot tell, and what to do.
func TestCreateUser_WriteLandedButCheckFailed_SaysCannotTell(t *testing.T) {
	st, cs := newTestAuthStoreWithClient(t)
	// The update of the user list is applied by the fake store, then the
	// answer is lost: the tracker runs first, then this reactor says
	// timeout.
	cs.PrependReactor("update", "configmaps", func(a k8stesting.Action) (bool, runtime.Object, error) {
		obj := a.(k8stesting.UpdateAction).GetObject()
		if err := cs.Tracker().Update(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}, obj, a.GetNamespace()); err != nil {
			return true, nil, err
		}
		return true, nil, apierrors.NewTimeoutError("zz-kube-words the update timed out", 1)
	})
	// Reads of the user list: the look before writing (1), the read inside
	// the write (2), then the check after the error (3), which fails.
	gets := 0
	cs.PrependReactor("get", "configmaps", func(a k8stesting.Action) (bool, runtime.Object, error) {
		gets++
		if gets == 3 {
			return true, nil, apierrors.NewServiceUnavailable("zz-kube-words etcd is away")
		}
		return false, nil, nil
	})
	srv := &Server{authStore: st, auditLog: audit.NewLog(100)}

	code, msg := doCreateUser(t, srv, "dana")
	if code != 500 {
		t.Fatalf("status = %d, want 500 (error %q)", code, msg)
	}
	want := "Sharko could not tell whether the new user \"dana\" was saved. " +
		"If they are in the user list, reset their password to get a temporary password for them. " +
		orchestrator.KubernetesTimeoutReason
	if msg != want {
		t.Errorf("error:\n got %q\nwant %q", msg, want)
	}
	if want != UserMaybeSavedSentence("dana")+orchestrator.KubernetesTimeoutReason {
		t.Fatalf("the sentence itself changed: %q", UserMaybeSavedSentence("dana"))
	}
	for _, bad := range []string{"could not save the new user", "zz-kube-words", "ConfigMap", "Secret"} {
		if strings.Contains(msg, bad) {
			t.Errorf("the answer says %q: %q", bad, msg)
		}
	}

	// The user list really has dana: a second create says so.
	code, msg = doCreateUser(t, srv, "dana")
	if code != 400 || msg != `user "dana" already exists` {
		t.Errorf("second create: %d %q, want 400 %q", code, msg, `user "dana" already exists`)
	}
	cm, err := cs.CoreV1().ConfigMaps("default").Get(t.Context(), "sharko-auth-users", metav1.GetOptions{})
	if err != nil || !strings.Contains(cm.Data["accounts"], "dana") {
		t.Errorf("the user list should hold dana: %v %v", err, cm)
	}
}
