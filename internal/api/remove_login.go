package api

import (
	"context"
	"fmt"
	"strings"

	"github.com/MoranWeissman/sharko/internal/models"
)

// LO-103: removing a cluster never deletes its login from the secrets
// backend. Sharko did not put that login in AWS Secrets Manager (it never
// writes there), so it leaves it alone. Until this change nothing said so,
// and the person found out later, when Test Secrets Store still counted the
// secret and adding clusters from the secrets store offered the cluster
// again. The remove screen and the remove result now say it, and where.

// loginKeptInAWSAfter is what the login left in AWS still does. Pinned by
// exact text in remove_login_in_aws_lo103_test.go.
const loginKeptInAWSAfter = "Until it is deleted in AWS, Test Secrets Store still counts it, and adding clusters from the secrets store offers this cluster again."

// loginKeptInAWSMeans is the "what it means" line of the remove screen.
const loginKeptInAWSMeans = "Sharko did not put this login in AWS, so it does not delete it. " + loginKeptInAWSAfter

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

// loginInAWS reports where the named cluster's login is kept in AWS Secrets
// Manager, read from the cluster's record before anything is removed. ok is
// false unless the cluster backend is AWS Secrets Manager and the record says
// the login is read from it (secret-kubeconfig or eks-token). A pasted login
// lives in ArgoCD, and a record with no source written down is not known
// for sure, so neither gets the line.
func (s *Server) loginInAWS(ctx context.Context, name string) (prefix, key, region string, ok bool) {
	if s.connSvc == nil {
		return "", "", "", false
	}
	p := s.connSvc.GetProviderConfig()
	if p == nil || p.Type != "aws-sm" {
		return "", "", "", false
	}
	key, source, _ := s.credentialRouting(ctx, name)
	if source != models.CredsSourceSecretKubeconfig && source != models.CredsSourceEKSToken {
		return "", "", "", false
	}
	return p.Prefix, key, p.Region, true
}
