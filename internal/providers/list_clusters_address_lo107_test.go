package providers

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// LO-107: the cluster list for `add-clusters --from-provider` now also finds
// a cluster Sharko has under another name. For that each backend says the
// cluster's address, and AWS Secrets Manager says the secret's full name
// (the list drops the name prefix, and a secret path may be either one).

// lo107SMClient serves a fixed secret list and fixed values.
type lo107SMClient struct {
	values map[string]string
}

func (f *lo107SMClient) GetSecretValue(_ context.Context, in *secretsmanager.GetSecretValueInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error) {
	v := f.values[aws.ToString(in.SecretId)]
	return &secretsmanager.GetSecretValueOutput{SecretString: aws.String(v)}, nil
}

func (f *lo107SMClient) ListSecrets(_ context.Context, _ *secretsmanager.ListSecretsInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.ListSecretsOutput, error) {
	out := &secretsmanager.ListSecretsOutput{}
	for _, name := range []string{"clusters/eks-json", "clusters/kubeconfig", "clusters/neither"} {
		out.SecretList = append(out.SecretList, smtypes.SecretListEntry{Name: aws.String(name)})
	}
	return out, nil
}

func TestAWSListClusters_SaysTheAddressAndTheFullName_LO107(t *testing.T) {
	p := &AWSSecretsManagerProvider{prefix: "clusters/", client: &lo107SMClient{values: map[string]string{
		"clusters/eks-json":   `{"clusterName":"eks-json","host":"https://ABCDEF.gr7.eu-west-1.eks.amazonaws.com","caData":"","region":"eu-west-1"}`,
		"clusters/kubeconfig": string(testKubeconfig("https://10.0.0.5:6443")),
		"clusters/neither":    "not a login",
	}}}
	got, err := p.ListClusters()
	if err != nil {
		t.Fatal(err)
	}
	want := []ClusterInfo{
		{Name: "eks-json", SecretName: "clusters/eks-json", Server: "https://ABCDEF.gr7.eu-west-1.eks.amazonaws.com", Region: "eu-west-1"},
		{Name: "kubeconfig", SecretName: "clusters/kubeconfig", Server: "https://10.0.0.5:6443"},
		{Name: "neither", SecretName: "clusters/neither"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d clusters, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		g := got[i]
		if g.Name != want[i].Name || g.SecretName != want[i].SecretName || g.Server != want[i].Server || g.Region != want[i].Region {
			t.Errorf("cluster %d: got %+v, want %+v", i, g, want[i])
		}
	}
}

// With no name prefix the full name is the name, so it is not said twice.
func TestAWSListClusters_NoPrefix_NoSecondName_LO107(t *testing.T) {
	p := &AWSSecretsManagerProvider{prefix: "", client: &lo107SMClient{values: map[string]string{}}}
	got, err := p.ListClusters()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range got {
		if c.SecretName != "" {
			t.Errorf("%s: SecretName = %q, want empty when there is no prefix", c.Name, c.SecretName)
		}
	}
}

func TestK8sSecretsListClusters_SaysTheAddress_LO107(t *testing.T) {
	client := fake.NewSimpleClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "cluster-a", Namespace: "sharko", Labels: map[string]string{"app.kubernetes.io/managed-by": "sharko"}},
		Data:       map[string][]byte{"kubeconfig": testKubeconfig("https://api.cluster-a.example.com:6443")},
	})
	got, err := newKubernetesSecretProviderWithClient(client, "sharko").ListClusters()
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, err %v", got, err)
	}
	if got[0].Server != "https://api.cluster-a.example.com:6443" {
		t.Errorf("Server = %q, want the kubeconfig's server", got[0].Server)
	}
}

func TestArgoCDListClusters_SaysTheAddress_LO107(t *testing.T) {
	client := fake.NewSimpleClientset(argoCDSecret("prod-eu", "prod-eu", "https://api.example.com", `{"bearerToken":"x"}`))
	got, err := newArgoCDProviderWithClient(client, "argocd").ListClusters()
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, err %v", got, err)
	}
	if got[0].Server != "https://api.example.com" {
		t.Errorf("Server = %q, want the Secret's server", got[0].Server)
	}
}
