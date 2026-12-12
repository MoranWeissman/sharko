package ai

import (
	"context"

	"github.com/MoranWeissman/sharko/internal/models"
)

// fakeFleet is a FleetReader with fixed answers, for tests in this package.
// The end-to-end proof against the real services on a v4 repo is in
// internal/api/ai_fleet_v4_test.go.
type fakeFleet struct {
	clusters *models.ClustersResponse
	details  map[string]*models.ClusterDetailResponse
	addons   []models.AddonCatalogEntry
	catalog  *models.AddonCatalogResponse
	stats    *models.DashboardStatisticsResponse
	err      error
}

func (f *fakeFleet) ListClusters(context.Context) (*models.ClustersResponse, error) {
	if f.clusters == nil {
		return &models.ClustersResponse{}, f.err
	}
	return f.clusters, f.err
}

func (f *fakeFleet) GetClusterDetail(_ context.Context, name string) (*models.ClusterDetailResponse, error) {
	return f.details[name], f.err
}

func (f *fakeFleet) ListAddons(context.Context) ([]models.AddonCatalogEntry, error) {
	return f.addons, f.err
}

func (f *fakeFleet) GetCatalog(context.Context) (*models.AddonCatalogResponse, error) {
	if f.catalog == nil {
		return &models.AddonCatalogResponse{}, f.err
	}
	return f.catalog, f.err
}

func (f *fakeFleet) DashboardStats(context.Context) (*models.DashboardStatisticsResponse, error) {
	if f.stats == nil {
		return &models.DashboardStatisticsResponse{}, f.err
	}
	return f.stats, f.err
}
