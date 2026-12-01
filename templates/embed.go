package templates

import "embed"

// TemplateFS contains the addons repo bootstrap templates.
// The init handler needs it set, and the v3 to v4 migration scaffold
// (internal/orchestrator/migration_scaffold.go) walks it.
//
//go:embed all:bootstrap
var TemplateFS embed.FS
