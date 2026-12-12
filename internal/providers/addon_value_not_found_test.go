package providers

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/MoranWeissman/sharko/internal/credsafe"
)

// The addon-enable gate (orchestrator/push_source_gate.go) says "add the
// value to your secrets store" only when the store said the value is not
// there, and "check the store and Sharko's access" otherwise. It decides by
// credsafe.IsNotFound, so GetSecretValue has to mark exactly the not-there
// cases — and still hide the store's own words.

func TestGetSecretValue_K8s_NotFoundIsMarked(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "src", Namespace: "sharko"},
		Data:       map[string][]byte{"token": []byte("v")},
	})
	p := newKubernetesSecretProviderWithClient(client, "sharko")

	if _, err := p.GetSecretValue(ctx, "missing/token"); !credsafe.IsNotFound(err) {
		t.Errorf("a missing Secret must be marked not found: %v", err)
	}
	if _, err := p.GetSecretValue(ctx, "src/other"); !credsafe.IsNotFound(err) {
		t.Errorf("a missing key must be marked not found: %v", err)
	}

	client.PrependReactor("get", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "src", errors.New("sa-name not allowed"))
	})
	_, err := p.GetSecretValue(ctx, "src/token")
	if err == nil || credsafe.IsNotFound(err) {
		t.Errorf("a refused read must not be marked not found: %v", err)
	}
	if err != nil && err.Error() != credsafe.SecretValueMessage {
		t.Errorf("a refused read must show only the fixed sentence, got %q", err.Error())
	}
}

func TestGetSecretValue_AWS_NotFoundIsMarked(t *testing.T) {
	ctx := context.Background()
	missing := &AWSSecretsManagerProvider{prefix: "sharko/", client: &failingSMClient{err: &types.ResourceNotFoundException{Message: aws.String("nope")}}}
	_, err := missing.GetSecretValue(ctx, "sharko/x")
	if !credsafe.IsNotFound(err) {
		t.Errorf("ResourceNotFoundException must be marked not found: %v", err)
	}
	if err != nil && err.Error() != credsafe.SecretValueMessage {
		t.Errorf("must show only the fixed sentence, got %q", err.Error())
	}

	denied := &AWSSecretsManagerProvider{prefix: "sharko/", client: &failingSMClient{err: errors.New("AccessDeniedException: arn:aws:iam::000000000000:role/x")}}
	_, err = denied.GetSecretValue(ctx, "sharko/x")
	if err == nil || credsafe.IsNotFound(err) {
		t.Errorf("an access denial must not be marked not found: %v", err)
	}
	if err != nil && err.Error() != credsafe.SecretValueMessage {
		t.Errorf("must show only the fixed sentence, got %q", err.Error())
	}
}
