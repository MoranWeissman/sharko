package api

import (
	"context"

	"github.com/MoranWeissman/sharko/internal/ai"
	"github.com/MoranWeissman/sharko/internal/argocd"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/models"
)

// aiFleetReader hands the assistant's read tools the SAME services the
// screens read: GET /clusters, GET /clusters/{name}, GET /addons/catalog,
// GET /addons/list and GET /dashboard/stats (walk C4, finding 1). The
// assistant used to parse the old v3 files itself and failed on every v4
// repo; through these services it reads either layout, and its numbers
// are the dashboard's numbers.
type aiFleetReader struct {
	s  *Server
	gp gitprovider.GitProvider
	ac *argocd.Client
}

var _ ai.FleetReader = (*aiFleetReader)(nil)

func (f *aiFleetReader) ListClusters(ctx context.Context) (*models.ClustersResponse, error) {
	return f.s.clusterSvc.ListClusters(ctx, f.gp, f.ac)
}

func (f *aiFleetReader) GetClusterDetail(ctx context.Context, name string) (*models.ClusterDetailResponse, error) {
	return f.s.clusterSvc.GetClusterDetail(ctx, name, f.gp, f.ac)
}

func (f *aiFleetReader) ListAddons(ctx context.Context) ([]models.AddonCatalogEntry, error) {
	return f.s.addonSvc.ListAddons(ctx, f.gp)
}

func (f *aiFleetReader) GetCatalog(ctx context.Context) (*models.AddonCatalogResponse, error) {
	return f.s.addonSvc.GetCatalog(ctx, f.gp, f.ac)
}

func (f *aiFleetReader) DashboardStats(ctx context.Context) (*models.DashboardStatisticsResponse, error) {
	return f.s.dashboardSvc.GetStats(ctx, f.gp, f.ac)
}
