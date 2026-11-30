package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/providers"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

// LO-100: an EKS cluster that answers 401 almost always has no access entry
// (or aws-auth mapping) for the AWS role Sharko signs in with. The old words
// told the person to "regenerate the kubeconfig or token", which sends them
// the wrong way. On an EKS cluster the words now name the access entry. A
// cluster that is not EKS keeps the old sentence.

const lo100EKSAuthSentence = "This EKS cluster rejected Sharko's credentials (HTTP 401). Most often the cluster has no access entry for the AWS role Sharko uses — add an EKS access entry (or an aws-auth mapping) for that role on this cluster, then try again."

const lo100GenericAuthSentence = "This cluster rejected Sharko's credentials (HTTP 401). The token may be expired or invalid — regenerate the kubeconfig or token for this cluster and try again."

const lo100OldAdvice = "regenerate the kubeconfig or token"

// lo100UnauthorizedClient is a fake cluster whose every write answers 401.
func lo100UnauthorizedClient() *fake.Clientset {
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "sharko-test"}})
	client.PrependReactor("create", "secrets", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("Unauthorized")
	})
	return client
}

func TestDoctorClusterAccess_EKS401_NamesTheAccessEntry_LO100(t *testing.T) {
	srv := newDoctorTestServer(t)
	client := lo100UnauthorizedClient()
	srv.doctorK8sClientFn = func([]byte) (kubernetes.Interface, error) { return client, nil }

	creds := &providers.Kubeconfig{
		Raw:    []byte("unused-fake-seam-bypasses-parsing"),
		Server: "https://ABCDEF0123.gr7.eu-west-1.eks.amazonaws.com",
	}
	check := srv.doctorCheckClusterAccess(context.Background(), "prod-eu", creds, false)
	if check.Status != doctorStatusFail {
		t.Fatalf("Status = %q, want fail", check.Status)
	}
	wantDetail := `Sharko's connection test on cluster "prod-eu" failed: ` + lo100EKSAuthSentence
	if check.Detail != wantDetail {
		t.Errorf("Detail =\n  %q\nwant\n  %q", check.Detail, wantDetail)
	}
	if strings.Contains(check.Detail, lo100OldAdvice) {
		t.Errorf("an EKS 401 must not tell the person to %q: %q", lo100OldAdvice, check.Detail)
	}
	wantFix := "Add an EKS access entry (or an aws-auth mapping) on this cluster for the AWS role Sharko uses, then run the check again."
	if check.Fix != wantFix {
		t.Errorf("Fix = %q, want %q", check.Fix, wantFix)
	}
	if strings.Contains(check.Fix, "RBAC") {
		t.Errorf("a 401 is not an RBAC problem; Fix = %q", check.Fix)
	}
}

// When the role check passed, the doctor keeps its own sharper line about the
// role working in AWS.
func TestDoctorClusterAccess_EKS401_RoleAssumed_KeepsTheRoleWorksLine_LO100(t *testing.T) {
	srv := newDoctorTestServer(t)
	client := lo100UnauthorizedClient()
	srv.doctorK8sClientFn = func([]byte) (kubernetes.Interface, error) { return client, nil }

	creds := &providers.Kubeconfig{
		Raw:    []byte("unused-fake-seam-bypasses-parsing"),
		Server: "https://ABCDEF0123.gr7.eu-west-1.eks.amazonaws.com",
	}
	check := srv.doctorCheckClusterAccess(context.Background(), "prod-eu", creds, true)
	want := "The role works in AWS, but the cluster doesn't trust it yet — add an EKS access entry (or aws-auth mapping) for this role."
	if check.Fix != want {
		t.Errorf("Fix = %q, want %q", check.Fix, want)
	}
}

func TestDoctorClusterAccess_NotEKS401_KeepsTheTokenSentence_LO100(t *testing.T) {
	srv := newDoctorTestServer(t)
	client := lo100UnauthorizedClient()
	srv.doctorK8sClientFn = func([]byte) (kubernetes.Interface, error) { return client, nil }

	creds := &providers.Kubeconfig{
		Raw:    []byte("unused-fake-seam-bypasses-parsing"),
		Server: "https://kind-control-plane:6443",
	}
	check := srv.doctorCheckClusterAccess(context.Background(), "kind-1", creds, false)
	wantDetail := `Sharko's connection test on cluster "kind-1" failed: ` + lo100GenericAuthSentence
	if check.Detail != wantDetail {
		t.Errorf("Detail =\n  %q\nwant\n  %q", check.Detail, wantDetail)
	}
	if strings.Contains(check.Detail, "access entry") {
		t.Errorf("a cluster that is not EKS has no access entries: %q", check.Detail)
	}
}

// lo100UnauthorizedAPIServer is a real HTTPS server that answers 401 to
// every request, the way an EKS API server answers a role with no access
// entry.
func lo100UnauthorizedAPIServer(t *testing.T) *httptest.Server {
	t.Helper()
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","metadata":{},"status":"Failure","message":"Unauthorized","reason":"Unauthorized","code":401}`))
	}))
	t.Cleanup(ts.Close)
	return ts
}

func lo100Kubeconfig(server string) string {
	return `apiVersion: v1
kind: Config
clusters:
- cluster:
    server: ` + server + `
    insecure-skip-tls-verify: true
  name: c
contexts:
- context:
    cluster: c
    user: u
  name: c
current-context: c
users:
- name: u
  user:
    token: test-token
`
}

type lo100TestResponse struct {
	ErrorCode    string `json:"error_code"`
	ErrorMessage string `json:"error_message"`
	Steps        []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
		Detail string `json:"detail"`
	} `json:"steps"`
	Result struct {
		ErrorMessage string `json:"error_message"`
		Steps        []struct {
			Detail string `json:"detail"`
		} `json:"steps"`
	} `json:"result"`
}

// prod-backend is recorded with credsSource eks-token (routingManagedClusters),
// so it is an EKS cluster even though the test server lives on 127.0.0.1.
func TestClusterTest_EKS401_NamesTheAccessEntry_LO100(t *testing.T) {
	srv, backend, _ := newCredsRoutingServer(t)
	ts := lo100UnauthorizedAPIServer(t)
	backend.err = nil
	backend.kc = &providers.Kubeconfig{Raw: []byte(lo100Kubeconfig(ts.URL)), Server: ts.URL, Token: "test-token"}
	router := NewRouter(srv, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/prod-backend/test", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	var resp lo100TestResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.ErrorCode != "ERR_AUTH" {
		t.Fatalf("error_code = %q, want ERR_AUTH (msg=%q)", resp.ErrorCode, resp.ErrorMessage)
	}
	if resp.ErrorMessage != lo100EKSAuthSentence {
		t.Errorf("error_message =\n  %q\nwant\n  %q", resp.ErrorMessage, lo100EKSAuthSentence)
	}
	if resp.Result.ErrorMessage != lo100EKSAuthSentence {
		t.Errorf("result.error_message = %q, want the EKS sentence", resp.Result.ErrorMessage)
	}
	for _, s := range resp.Steps {
		if strings.Contains(s.Detail, lo100OldAdvice) {
			t.Errorf("step %q still says %q: %q", s.Name, lo100OldAdvice, s.Detail)
		}
	}
	for _, s := range resp.Result.Steps {
		if strings.Contains(s.Detail, lo100OldAdvice) {
			t.Errorf("a result step still says %q: %q", lo100OldAdvice, s.Detail)
		}
	}
	if strings.Contains(w.Body.String(), lo100OldAdvice) {
		t.Errorf("the response still carries %q somewhere: %s", lo100OldAdvice, w.Body.String())
	}
}

// kind-inline is recorded as inline-kubeconfig and its server is not an EKS
// address: the old sentence stays.
func TestClusterTest_NotEKS401_KeepsTheTokenSentence_LO100(t *testing.T) {
	srv, _, reader := newCredsRoutingServer(t)
	ts := lo100UnauthorizedAPIServer(t)
	reader.kc = &providers.Kubeconfig{Raw: []byte(lo100Kubeconfig(ts.URL)), Server: ts.URL, Token: "test-token"}
	router := NewRouter(srv, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/kind-inline/test", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	var resp lo100TestResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.ErrorMessage != lo100GenericAuthSentence {
		t.Errorf("error_message =\n  %q\nwant\n  %q", resp.ErrorMessage, lo100GenericAuthSentence)
	}
}
