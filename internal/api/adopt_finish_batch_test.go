package api

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/MoranWeissman/sharko/internal/argosecrets"
	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/prtracker"
)

func batchSecret(name string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name: "cluster-" + name, Namespace: adoptFinishNS,
			Labels:      map[string]string{argosecrets.LabelSecretType: "cluster"},
			Annotations: map[string]string{argosecrets.AnnotationAdoptPendingPR: "12"},
		},
		Data: map[string][]byte{"name": []byte(name), "server": []byte("https://" + name + ".example.com"), "config": []byte(`{}`)},
	}
}

// One merged pull request that brings in three clusters finishes all three.
func TestFinishAdopt_BatchMergedFinishesEveryCluster(t *testing.T) {
	client := fake.NewSimpleClientset(batchSecret("a"), batchSecret("b"), batchSecret("c"))
	srv := &Server{argoSecretManager: argosecrets.NewManager(client, adoptFinishNS), auditLog: audit.NewLog(10)}
	pr := prtracker.PRInfo{PRID: 12, Cluster: "a", Operation: prtracker.OpAdoptCluster,
		FollowUp: &prtracker.ClusterFollowUp{Finish: prtracker.FinishAdopt, AlsoClusters: []string{"b", "c"}}}
	if _, err := srv.FinishAdoptOnPRComplete(context.Background(), pr, "merged"); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a", "b", "c"} {
		s, err := client.CoreV1().Secrets(adoptFinishNS).Get(context.Background(), "cluster-"+n, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if s.Annotations[orchestrator.AnnotationAdopted] != "true" || s.Labels[argosecrets.LabelManagedBy] != argosecrets.ManagedByValue {
			t.Errorf("%s not adopted: %v %v", n, s.Labels, s.Annotations)
		}
	}
}

// Closed without merging: every cluster loses its waiting mark, nothing else.
func TestFinishAdopt_BatchClosedReleasesEveryCluster(t *testing.T) {
	client := fake.NewSimpleClientset(batchSecret("a"), batchSecret("b"))
	srv := &Server{argoSecretManager: argosecrets.NewManager(client, adoptFinishNS), auditLog: audit.NewLog(10)}
	pr := prtracker.PRInfo{PRID: 12, Cluster: "a", Operation: prtracker.OpAdoptCluster,
		FollowUp: &prtracker.ClusterFollowUp{Finish: prtracker.FinishAdopt, AlsoClusters: []string{"b"}}}
	if _, err := srv.FinishAdoptOnPRComplete(context.Background(), pr, "closed"); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a", "b"} {
		s, _ := client.CoreV1().Secrets(adoptFinishNS).Get(context.Background(), "cluster-"+n, metav1.GetOptions{})
		if len(s.Annotations) != 0 {
			t.Errorf("%s still has %v", n, s.Annotations)
		}
	}
}
