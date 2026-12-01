package api

import (
	"context"
	"fmt"
	"strings"

	"github.com/MoranWeissman/sharko/internal/models"
)

// LO-103: removing a cluster never deletes its login from the secrets
// backend. Sharko did not put that login there (it only reads the backend),
// so it leaves it alone. Until this change nothing said so, and the person
// found out later, when Test Secrets Store still counted the secret and
// adding clusters from the secrets store offered the cluster again. The
// remove screen and the remove result now say it, and where: the AWS
// Secrets Manager name and region, or the Kubernetes Secret and its
// namespace.

// loginKeptInAWSAfter is what the login left in AWS still does. Pinned by
// exact text in remove_login_in_aws_lo103_test.go.
const loginKeptInAWSAfter = "Until it is deleted in AWS, Test Secrets Store still counts it, and adding clusters from the secrets store offers this cluster again."

// loginKeptInAWSMeans is the "what it means" line of the remove screen.
const loginKeptInAWSMeans = "Sharko did not put this login in AWS, so it does not delete it. " + loginKeptInAWSAfter

// loginKeptInK8sAfter is what a login left in a Kubernetes Secret can still
// do. Test Secrets Store and adding clusters from the secrets store only see
// the Secrets in that namespace that carry Sharko's label, so this says
// "can", not "still counts". Pinned in remove_login_in_k8s_lo103_test.go.
const loginKeptInK8sAfter = "While it is there, Test Secrets Store can still count it, and adding clusters from the secrets store can offer this cluster again."

// loginKeptInK8sMeans is the "what it means" line of the remove screen.
const loginKeptInK8sMeans = "Sharko did not put this login there, so it does not delete it. " + loginKeptInK8sAfter

// defaultK8sLoginNamespace is the namespace the Kubernetes Secrets backend
// reads when the connection names none (providers.newKubernetesSecretProviderForNamespace).
const defaultK8sLoginNamespace = "sharko"

// LoginKeptInAWSSentence says where the cluster's login stays. key is the
// name Sharko reads the login by (the stored secret path, or the cluster
// name). With a name prefix Sharko reads "<prefix><key>" first and then
// "<key>", so both names are given.
func LoginKeptInAWSSentence(prefix, key, region string) string {
	names := fmt.Sprintf("%q", key)
	if prefix != "" && !strings.HasPrefix(key, prefix) {
		names = fmt.Sprintf("%q or %q", prefix+key, key)
	}
	where := "AWS Secrets Manager"
	if region != "" {
		where += " in region " + region
	}
	return fmt.Sprintf("Sharko does not delete this cluster's login. It stays in %s, under the name %s. Delete it there if you no longer need it.", where, names)
}

// LoginKeptInAWSResult is the line the remove result carries.
func LoginKeptInAWSResult(prefix, key, region string) string {
	return LoginKeptInAWSSentence(prefix, key, region) + " " + loginKeptInAWSAfter
}

// LoginKeptInK8sSentence says which Kubernetes Secret the cluster's login
// stays in. name is the Secret name Sharko reads the login by (the stored
// secret path, or the cluster name).
func LoginKeptInK8sSentence(name, namespace string) string {
	return fmt.Sprintf("Sharko does not delete this cluster's login. It stays in the Kubernetes Secret %q in namespace %s. Delete it there if you no longer need it.", name, namespace)
}

// LoginKeptInK8sResult is the line the remove result carries.
func LoginKeptInK8sResult(name, namespace string) string {
	return LoginKeptInK8sSentence(name, namespace) + " " + loginKeptInK8sAfter
}

// loginPlace is where a cluster's login is kept in the secrets backend.
type loginPlace struct {
	backend   string // "aws-sm" or "k8s-secrets"
	key       string // the name Sharko reads the login by
	prefix    string // aws-sm only
	region    string // aws-sm only
	namespace string // k8s-secrets only
}

// consequence is the remove screen's line for the login.
func (l loginPlace) consequence() UnregisterConsequence {
	if l.backend == "k8s-secrets" {
		return UnregisterConsequence{
			ID:          "login-in-k8s-secret",
			Title:       "Its login stays in a Kubernetes Secret",
			Detail:      LoginKeptInK8sSentence(l.key, l.namespace),
			WhatItMeans: loginKeptInK8sMeans,
			Severity:    "info",
		}
	}
	return UnregisterConsequence{
		ID:          "login-in-aws",
		Title:       "Its login stays in AWS Secrets Manager",
		Detail:      LoginKeptInAWSSentence(l.prefix, l.key, l.region),
		WhatItMeans: loginKeptInAWSMeans,
		Severity:    "info",
	}
}

// result is the remove result's login_kept line.
func (l loginPlace) result() string {
	if l.backend == "k8s-secrets" {
		return LoginKeptInK8sResult(l.key, l.namespace)
	}
	return LoginKeptInAWSResult(l.prefix, l.key, l.region)
}

// loginKept reports where the named cluster's login is kept in the secrets
// backend, read from the cluster's record before anything is removed. ok is
// false unless the backend is AWS Secrets Manager or Kubernetes Secrets and
// the record says the login is read from it (secret-kubeconfig or
// eks-token). A pasted login lives in ArgoCD, and a record with no source
// written down is not known for sure, so neither gets the line.
func (s *Server) loginKept(ctx context.Context, name string) (loginPlace, bool) {
	if s.connSvc == nil {
		return loginPlace{}, false
	}
	p := s.connSvc.GetProviderConfig()
	if p == nil {
		return loginPlace{}, false
	}
	var place loginPlace
	switch p.Type {
	case "aws-sm", "aws-secrets-manager":
		place = loginPlace{backend: "aws-sm", prefix: p.Prefix, region: p.Region}
	case "k8s-secrets", "kubernetes":
		ns := p.Namespace
		if ns == "" {
			ns = defaultK8sLoginNamespace
		}
		place = loginPlace{backend: "k8s-secrets", namespace: ns}
	default:
		return loginPlace{}, false
	}
	key, source, _ := s.credentialRouting(ctx, name)
	if source != models.CredsSourceSecretKubeconfig && source != models.CredsSourceEKSToken {
		return loginPlace{}, false
	}
	place.key = key
	return place, true
}
