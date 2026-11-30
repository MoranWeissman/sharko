package providers

import (
	"context"
	"reflect"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
)

// PRE-CL-1: the GetCredentials comment once listed four lookup steps,
// including name patterns (k8s-, eks-, cluster-) and a ListSecrets search.
// The code only ever tries two names, with GetSecretValue. This pins what
// the comment now says. Every value here is fake.

// countingSMClient is perNameSMClient plus a count of ListSecrets calls.
type countingSMClient struct {
	perNameSMClient
	lists int
}

func (c *countingSMClient) ListSecrets(ctx context.Context, in *secretsmanager.ListSecretsInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.ListSecretsOutput, error) {
	c.lists++
	return c.perNameSMClient.ListSecrets(ctx, in, opts...)
}

func TestGetCredentials_TriesOnlyTheTwoNamesItsCommentLists_PRECL1(t *testing.T) {
	cases := []struct {
		name   string
		prefix string
		in     string
		want   []string
	}{
		{"with a prefix: the prefixed name, then the name as it is", "clusters/", "fake-cluster", []string{"clusters/fake-cluster", "fake-cluster"}},
		{"with no prefix: the name as it is, once", "", "fake-cluster", []string{"fake-cluster"}},
		{"a name that already has the prefix still gets it added first", "clusters/", "clusters/fake-cluster", []string{"clusters/clusters/fake-cluster", "clusters/fake-cluster"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &countingSMClient{}
			p := &AWSSecretsManagerProvider{client: client, prefix: tc.prefix}
			p.eksTokenFn = func(context.Context, string, string, string) (string, error) {
				t.Fatal("a failed lookup must never make a sign-in token")
				return "", nil
			}
			if _, err := p.GetCredentials(tc.in); err == nil {
				t.Fatal("every name is missing, so the lookup must fail")
			}
			if !reflect.DeepEqual(client.calls, tc.want) {
				t.Errorf("names tried = %q, want exactly %q", client.calls, tc.want)
			}
			if client.lists != 0 {
				t.Errorf("GetCredentials called ListSecrets %d times; it must never search", client.lists)
			}
		})
	}
}
