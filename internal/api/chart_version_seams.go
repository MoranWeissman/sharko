// chart_version_seams.go — the two chart-repository lookups an upgrade and a
// catalog add need before they open a pull request, and the one place the
// errors of an upgrade are turned into an HTTP answer.
//
// The orchestrator owns the RULES (chart_version_check.go,
// values_follow_defaults.go). This file owns the network calls behind them,
// the same split catalog_v4_values_fetch.go uses.
package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/MoranWeissman/sharko/internal/helm"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// chartVersionExists is the real orchestrator.ChartVersionCheckFn.
//
// A chart repository that answers but does not list this chart at all is the
// same answer as "the version is not there": Sharko read the repository and
// what was asked for is not in it. Only a repository Sharko could not read is
// an error. An oci:// registry cannot be listed, so it is "not checkable".
//
// resolved is the version as the repository spells it ("6.8.0" when
// "v6.8.0" was typed, or the other way round). The caller writes that one.
//
// A repository that asks for a sign-in, or whose list of versions is too big
// to read, is said as such (orchestrator.ErrChartRepoNeedsLogin /
// ErrChartIndexTooLarge), so nobody is told to try again when that cannot
// help.
func chartVersionExists(ctx context.Context, repoURL, chart, version string) (resolved string, found, checkable bool, err error) {
	return chartVersionExistsWith(ctx, catalogChartFetcher(), repoURL, chart, version)
}

// chartVersionExistsWith is chartVersionExists through the given fetcher
// (wireTypedChartChecks hands it a guarded one).
func chartVersionExistsWith(ctx context.Context, f *helm.Fetcher, repoURL, chart, version string) (resolved string, found, checkable bool, err error) {
	checkCtx, cancel := context.WithTimeout(ctx, chartValuesFetchTimeout)
	defer cancel()
	resolved, found, err = f.HasVersion(checkCtx, repoURL, chart, version)
	if err != nil {
		switch {
		case errors.Is(err, helm.ErrOCIVersionCheckUnsupported):
			return "", false, false, nil
		case errors.Is(err, helm.ErrChartNotInIndex):
			return "", false, true, nil
		case errors.Is(err, helm.ErrIndexNeedsLogin):
			return "", false, true, fmt.Errorf("%w: %w", orchestrator.ErrChartRepoNeedsLogin, err)
		case errors.Is(err, helm.ErrIndexTooLarge):
			return "", false, true, fmt.Errorf("%w: %w", orchestrator.ErrChartIndexTooLarge, err)
		}
		return "", false, true, err
	}
	return resolved, found, true, nil
}

// chartDefaults is the real orchestrator.ChartDefaultsFn: a chart version's
// own values.yaml, untouched (no AI pass, no rewriting).
func chartDefaults(ctx context.Context, repoURL, chart, version string) ([]byte, error) {
	return chartDefaultsWith(ctx, catalogChartFetcher(), repoURL, chart, version)
}

// chartDefaultsWith is chartDefaults through the given fetcher.
func chartDefaultsWith(ctx context.Context, f *helm.Fetcher, repoURL, chart, version string) ([]byte, error) {
	fetchCtx, cancel := context.WithTimeout(ctx, chartValuesFetchTimeout)
	defer cancel()
	raw, err := f.FetchValues(fetchCtx, repoURL, chart, version)
	if err != nil {
		return nil, err
	}
	return []byte(raw), nil
}

// chartSchema is the real orchestrator.ChartSchemaFn: a chart version's own
// values.schema.json, or found=false when it has none.
func chartSchema(ctx context.Context, repoURL, chart, version string) ([]byte, bool, error) {
	fetchCtx, cancel := context.WithTimeout(ctx, chartValuesFetchTimeout)
	defer cancel()
	return catalogChartFetcher().FetchValuesSchema(fetchCtx, repoURL, chart, version)
}

// noChartSchema answers "this chart has no values.schema.json".
func noChartSchema(context.Context, string, string, string) ([]byte, bool, error) {
	return nil, false, nil
}

// wireChartChecks gives an orchestrator the chart lookups. Tests replace them
// per Server (chartVersionCheckFn / chartDefaultsFn / chartSchemaFn) so no
// test reaches the network.
func (s *Server) wireChartChecks(orch *orchestrator.Orchestrator) {
	check := s.chartVersionCheckFn
	if check == nil {
		check = chartVersionExists
	}
	defaults := s.chartDefaultsFn
	if defaults == nil {
		defaults = chartDefaults
	}
	schema := s.chartSchemaFn
	if schema == nil {
		schema = chartSchema
		if s.chartDefaultsFn != nil {
			// A test stubbed the chart and said nothing about a schema.
			schema = noChartSchema
		}
	}
	orch.SetChartVersionCheck(check)
	orch.SetChartDefaultsFetcher(defaults)
	orch.SetChartSchemaFetcher(schema)
}

// Codes the UI and CLI can branch on for an upgrade that was refused.
const (
	CodeVersionNotFound     = "version_not_found"
	CodeChartRepoUnreadable = "chart_repo_unreadable"
	CodeNothingToChange     = "nothing_to_change"
	// CodeCatalogUnreadable: catalog.yaml could not be read, so the version
	// could not be checked or changed.
	CodeCatalogUnreadable = "catalog_unreadable"
	// CodeClusterFileInvalid: a cluster file the upgrade has to read is not
	// a valid cluster file. The message names the file.
	CodeClusterFileInvalid = "cluster_file_invalid"
	// CodeDowngradeNeedsConfirmation: an all-clusters upgrade to a version
	// lower than the catalog's, sent without confirm_downgrade. Send it
	// again with confirm_downgrade: true to go down on purpose.
	CodeDowngradeNeedsConfirmation = "downgrade_needs_confirmation"
	// CodeValuesRefusedBySchema: the new chart's values.schema.json refuses
	// the addon's values file. The message names the settings and the file.
	CodeValuesRefusedBySchema = "values_refused_by_chart_schema"
)

// writeUpgradeError maps an upgrade's errors onto honest status codes.
//
// Before this, every upgrade error was 502 "bad gateway" — a typo in a
// version, a cluster that does not run the addon, an addon that is not in
// the catalog. Those are the caller's to fix and are 4xx. 502 is kept for
// what it means: something Sharko talks to did not answer.
func writeUpgradeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, orchestrator.ErrChartVersionNotFound):
		writeCodedError(w, http.StatusBadRequest, CodeVersionNotFound, err.Error(), nil)
	case errors.Is(err, orchestrator.ErrChartVersionLookupFailed):
		writeCodedError(w, http.StatusBadGateway, CodeChartRepoUnreadable, err.Error(), nil)
	case errors.Is(err, orchestrator.ErrUpgradeCatalogUnreadable):
		writeCodedError(w, http.StatusBadGateway, CodeCatalogUnreadable, err.Error(), nil)
	case errors.Is(err, orchestrator.ErrUpgradeClusterFileInvalid):
		writeCodedError(w, http.StatusUnprocessableEntity, CodeClusterFileInvalid, err.Error(), nil)
	case errors.Is(err, orchestrator.ErrUpgradeDowngradeNeedsConfirmation):
		writeCodedError(w, http.StatusBadRequest, CodeDowngradeNeedsConfirmation, err.Error(), nil)
	case errors.Is(err, orchestrator.ErrUpgradeValuesRefusedBySchema):
		writeCodedError(w, http.StatusUnprocessableEntity, CodeValuesRefusedBySchema, err.Error(), nil)
	case errors.Is(err, orchestrator.ErrUpgradeNothingToDo):
		writeCodedError(w, http.StatusBadRequest, CodeNothingToChange, err.Error(), nil)
	case errors.Is(err, orchestrator.ErrUpgradeRequestInvalid):
		writeCodedError(w, http.StatusBadRequest, CodeInvalidRequest, err.Error(), nil)
	case errors.Is(err, orchestrator.ErrV4AddonNotInCatalog):
		writeCodedError(w, http.StatusNotFound, CodeNotInCatalog, err.Error(), nil)
	case orchestrator.IsV4RepoUnsupported(err), errors.Is(err, orchestrator.ErrMixedRepoLayout):
		writeCodedError(w, http.StatusConflict, CodeRepoLayout, err.Error(), nil)
	case errors.Is(err, orchestrator.ErrCatalogFileEmpty):
		writeCodedError(w, http.StatusUnprocessableEntity, CodeEmptyCatalogFile, err.Error(), nil)
	case err.Error() == "confirmation required: set yes: true in request body":
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		// Anything else is a failure Sharko did not expect (most often Git
		// turning a write down). Its raw text can carry what the Git host
		// sent back, so it goes to the log, and the answer is the cleaned
		// 502 with a request id (PRE-UP-6).
		writeServerError(w, http.StatusBadGateway, "upgrade_addon", err)
	}
}
