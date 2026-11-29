package orchestrator

import (
	"context"
	"errors"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"

	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/providers"
)

// LO-100: register and adopt run the same connection check as the Test
// button. On an EKS cluster a 401 is told as a missing access entry.

const lo100EKSAuth = "This EKS cluster rejected Sharko's credentials (HTTP 401). Most often the cluster has no access entry for the AWS role Sharko uses — add an EKS access entry (or an aws-auth mapping) for that role on this cluster, then try again."

const lo100GenericAuth = "This cluster rejected Sharko's credentials (HTTP 401). The token may be expired or invalid — regenerate the kubeconfig or token for this cluster and try again."

func lo100UnauthorizedClientFn(_ []byte) (kubernetes.Interface, error) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("*", "*", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("Unauthorized")
	})
	return client, nil
}

func lo100Creds(server string) *mockCredProvider {
	return &mockCredProvider{creds: map[string]*providers.Kubeconfig{
		"c1": {Server: server, Token: "t", Raw: []byte("kc")},
	}}
}

func TestRegisterCluster_EKS401_NamesTheAccessEntry_LO100(t *testing.T) {
	orch := New(nil, lo100Creds("https://ABCDEF.gr7.eu-west-1.eks.amazonaws.com"), newMockArgocd(), newMockGitProvider(), defaultGitOps(), defaultPaths(), nil)
	orch.SetSecretManagement(nil, nil, lo100UnauthorizedClientFn)

	_, err := orch.RegisterCluster(context.Background(), RegisterClusterRequest{Name: "c1", Region: "eu-west-1"})
	if err == nil {
		t.Fatal("expected the register to fail its connection check")
	}
	want := `cluster "c1" connectivity verification failed: ` + lo100EKSAuth
	if err.Error() != want {
		t.Errorf("error =\n  %q\nwant\n  %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), "regenerate the kubeconfig or token") {
		t.Errorf("an EKS 401 must not send the person to make a new token: %q", err.Error())
	}
}

func TestRegisterCluster_NotEKS401_KeepsTheTokenSentence_LO100(t *testing.T) {
	orch := New(nil, lo100Creds("https://10.0.0.5:6443"), newMockArgocd(), newMockGitProvider(), defaultGitOps(), defaultPaths(), nil)
	orch.SetSecretManagement(nil, nil, lo100UnauthorizedClientFn)

	_, err := orch.RegisterCluster(context.Background(), RegisterClusterRequest{Name: "c1", Region: "eu-west-1"})
	if err == nil {
		t.Fatal("expected the register to fail its connection check")
	}
	want := `cluster "c1" connectivity verification failed: ` + lo100GenericAuth
	if err.Error() != want {
		t.Errorf("error =\n  %q\nwant\n  %q", err.Error(), want)
	}
}

func TestAdoptClusters_EKS401_NamesTheAccessEntry_LO100(t *testing.T) {
	argocd := newMockArgocd()
	argocd.existingClusters = []models.ArgocdCluster{{Name: "c1", Server: "https://ABCDEF.gr7.eu-west-1.eks.amazonaws.com"}}
	git := newMockGitProvider()
	git.files["configuration/managed-clusters.yaml"] = []byte("clusters:\n")

	orch := New(nil, lo100Creds("https://ABCDEF.gr7.eu-west-1.eks.amazonaws.com"), argocd, git, autoMergeGitOps(), defaultPaths(), nil)
	orch.SetSecretManagement(nil, nil, lo100UnauthorizedClientFn)

	result, err := orch.AdoptClusters(context.Background(), AdoptClustersRequest{Clusters: []string{"c1"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	cr := result.Results[0]
	want := "connectivity verification failed: " + lo100EKSAuth
	if cr.Error != want {
		t.Errorf("error =\n  %q\nwant\n  %q", cr.Error, want)
	}
	if cr.Verification == nil || cr.Verification.ErrorMessage != lo100EKSAuth {
		t.Errorf("verification = %+v, want the EKS sentence", cr.Verification)
	}
	for _, s := range cr.Verification.Steps {
		if strings.Contains(s.Detail, "regenerate the kubeconfig or token") {
			t.Errorf("step %q still sends the person to make a new token: %q", s.Name, s.Detail)
		}
	}
}
