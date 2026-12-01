package api

import (
	"context"
	"fmt"

	"github.com/MoranWeissman/sharko/internal/audit"
)

// Audit events for a preview (dry run) of an add-on change. A preview changes
// nothing, so it must not be logged as the real change, and it must not fall
// back to a name taken from the route (the audit middleware names a line
// after the route when nobody names it, which would read "addons_created").
// Same idea as the cluster previews (LO-34), for the add-on routes (SERVER-8).
const (
	addonAddCheckedEvent       = "addon_add_checked"
	addonRemoveCheckedEvent    = "addon_remove_checked"
	addonConfigureCheckedEvent = "addon_configure_checked"
	addonUpgradeCheckedEvent   = "addon_upgrade_checked"
	addonEnableCheckedEvent    = "addon_enable_checked"
	addonDisableCheckedEvent   = "addon_disable_checked"
	defaultAddonsCheckedEvent  = "default_addons_checked"

	catalogEditCheckedEvent        = "catalog_addon_edit_checked"
	catalogRemoveCheckedEvent      = "catalog_addon_remove_checked"
	takeoverCheckedEvent           = "cluster_takeover_checked"
	legacyLabelsDropCheckedEvent   = "cluster_legacy_labels_drop_checked"
	enginePinUpgradeCheckedEvent   = "engine_pin_upgrade_checked"
	repoMigrationCheckedEvent      = "repo_migration_checked"
	clusterAddonValuesCheckedEvent = "cluster_addon_values_edit_checked"
)

// enrichDryRun stamps the audit line of an add-on preview: its own event
// name, what it was about, and "no change".
func enrichDryRun(ctx context.Context, event, resource, detail string) {
	audit.Enrich(ctx, audit.Fields{
		Event:    event,
		Resource: resource,
		Detail:   detail,
		Changes:  audit.ChangesNone,
	})
}

func addonOnClusterResource(cluster, addon string) string {
	return fmt.Sprintf("cluster:%s addon:%s", cluster, addon)
}
