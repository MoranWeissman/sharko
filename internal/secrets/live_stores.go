package secrets

import (
	"errors"
	"fmt"

	"github.com/MoranWeissman/sharko/internal/providers"
)

// ErrNoSecretsStore means nobody has chosen where addon secret values come
// from yet. On a fresh install that is normal: the store is picked in
// Settings after Sharko has started. A pass that finds this skips quietly;
// it is a setup state, not a failure of a run.
var ErrNoSecretsStore = errors.New("no secrets store is chosen yet — choose one in Settings → Secrets Provider")

// SetLiveProviders makes the job read the two stores the server has RIGHT
// NOW, on every use, instead of the copies it was given when it was built.
//
// Why (RC-420, finding 2): the job used to keep the cluster-login store and
// the add-on secret store it was built with, forever. Saving a new store in
// Settings reached every request handler at once but never this job, so it
// kept asking the old store until Sharko restarted. And on a fresh install,
// where the store is chosen in Settings after start, the job was never built
// at all. The cluster connection job had the same bug and was fixed the same
// way (R2-1, serve.go wires it to Server.ClusterCredentialsProvider).
//
//   - creds returns the server's current per-cluster credential router. The
//     router reads each cluster's login the way it was registered: an inline
//     kubeconfig from the ArgoCD cluster Secret, a stored one from the
//     configured store. The job used to ask the configured store for every
//     cluster, so an inline-registered cluster's login was looked up in the
//     wrong place whenever a store was configured.
//   - values returns the server's current add-on secret store setting. The
//     store itself is built from it on first use and built again only when
//     the setting changes, so a pass does not make a new cloud client each
//     time. nil, or an empty type, means no store is chosen yet
//     (ErrNoSecretsStore).
//
// Call before Start. Either function may be nil to keep the value the job
// was built with for that half.
func (r *Reconciler) SetLiveProviders(
	creds func() *providers.ClusterCredsRouter,
	values func() *providers.AddonSecretProviderConfig,
) {
	r.liveCredsFn = creds
	r.liveValuesCfgFn = values
}

// SetValuesStoreBuilder replaces how the add-on secret store is built from
// its setting. providers.NewAddonSecretProvider by default. Tests pass a fake
// so no real cloud or cluster client is ever built.
func (r *Reconciler) SetValuesStoreBuilder(build func(providers.AddonSecretProviderConfig) (providers.SecretProvider, error)) {
	if build != nil {
		r.buildValuesStore = build
	}
}

// credsRouter returns the router to fetch a cluster's login with: the live
// one when SetLiveProviders gave one, else one around the store the job was
// built with. May return nil; ClusterCredsRouter.Fetch on nil answers "no
// credentials provider configured".
func (r *Reconciler) credsRouter() *providers.ClusterCredsRouter {
	if r.liveCredsFn != nil {
		return r.liveCredsFn()
	}
	if r.credProvider == nil {
		return nil
	}
	// No ArgoCD reader: the job built with a fixed store reads only that
	// store, exactly as it did before the router existed.
	return &providers.ClusterCredsRouter{Backend: r.credProvider}
}

// clusterCredentials fetches one cluster's login, routed by how that cluster
// was registered (credsSource) and with its own IAM role when it has one.
func (r *Reconciler) clusterCredentials(c clusterRef) (*providers.Kubeconfig, error) {
	return r.credsRouter().Fetch(c.name, c.credLookup, c.credsSource, c.roleARN)
}

// valuesStore returns the add-on secret store to read values from, and the
// type name stamped into each Secret's sharko.dev/source annotation.
// ErrNoSecretsStore when none is chosen yet.
func (r *Reconciler) valuesStore() (providers.SecretProvider, string, error) {
	if r.liveValuesCfgFn == nil {
		if r.secretProvider == nil {
			return nil, "", ErrNoSecretsStore
		}
		return r.secretProvider, r.sourceType, nil
	}
	cfg := r.liveValuesCfgFn()
	if cfg == nil || cfg.Type == "" {
		return nil, "", ErrNoSecretsStore
	}

	r.valuesMu.Lock()
	defer r.valuesMu.Unlock()
	if r.valuesCache != nil && r.valuesCacheCfg == *cfg {
		return r.valuesCache, cfg.Type, nil
	}
	sp, err := r.buildValuesStore(*cfg)
	if err != nil {
		// Not cached: the next use tries again.
		return nil, "", fmt.Errorf("could not open the secrets store: %w", err)
	}
	r.valuesCache = sp
	r.valuesCacheCfg = *cfg
	return sp, cfg.Type, nil
}
