import { toRepoFormat, type RepoFormat } from '@/lib/valuesFileLink';
import { useState, useEffect, useMemo, useCallback, useRef, useContext } from 'react';
import { Link, useParams, useNavigate, useSearchParams } from 'react-router-dom';
import {
  ArrowLeft,
  List,
  CheckCircle,
  AlertTriangle,
  CloudOff,
  Eye,
  Ban,
  ExternalLink,
  WifiOff,
  MessageSquare,
  Tag,
  Loader2,
  Package,
  FileCode,
  Clock,
  GitPullRequest,
  Wifi,
  ScanSearch,
  Pencil,
  KeyRound,
  Plus,
  Info,
  RefreshCw,
  RotateCcw,
  X,
  XCircle,
  Shield,
  ShieldCheck,
  Sparkles,
  Settings,
  Stethoscope,
  Activity,
} from 'lucide-react';
import { api, deregisterCluster, updateClusterAddons, updateClusterSettings, testClusterConnection, isTestClusterUnavailable, fetchTrackedPRs, previewEnableAddon, reconcileCluster, resyncClusterLabels, diagnoseCluster, doctorCluster } from '@/services/api';
import type { TestClusterUnavailable, PRWriteResult } from '@/services/api';
import { ApiError } from '@/services/api';
import { isCredentialLookupFailure } from '@/lib/verifyStage';
import { PRResultBanner, extractPR, writeFailureMessage } from '@/components/PRFeedback';
import { DryRunPreview } from '@/components/AddAddonFlow';
import { EnableAddonPicker } from '@/components/EnableAddonPicker';
import { V4EnableAddonDialog } from '@/components/V4EnableAddonDialog';
import type { Cluster, ClusterChange, ClusterComparisonResponse, AddonComparisonStatus, ConfigDiffResponse, VerifyStep, DryRunResult } from '@/services/models';
import { StatCard } from '@/components/StatCard';
import { StatusBadge } from '@/components/StatusBadge';
import { ConnectivityBadge } from '@/components/ConnectivityBadge';
import { SHARKO_CONN_TOOLTIP } from '@/components/WhoseConnectionLabel';
import {
  TEST_CONNECTION_LABEL,
  TEST_CONNECTION_HINT,
  CHECK_PERMISSIONS_LABEL,
  CHECK_PERMISSIONS_HINT,
  TEST_LOGIN_NOT_READ,
  SYNC_ADDON_LABELS_NOTHING_TO_APPLY,
  SYNC_ADDON_LABELS_HINT,
  syncAddonLabelsConfirmText,
  resyncToastType,
} from '@/components/ClusterActionHints';
import { InfoHint } from '@/components/InfoHint';
import { LoadingState } from '@/components/LoadingState';
import { ErrorState } from '@/components/ErrorState';
import { EmptyState } from '@/components/EmptyState';
import { YamlViewer } from '@/components/YamlViewer';
import { RoleGuard, OPERATOR_AND_UP } from '@/components/RoleGuard';
import { AuthContext } from '@/hooks/useAuth';
import { useConnectionHealth, isAWSLoginMessageId, isAWSUnreachableMessageId } from '@/hooks/useConnectionHealth';
import { ConfirmationModal } from '@/components/ConfirmationModal';
import { DetailNavPanel } from '@/components/DetailNavPanel';
import { DiagnoseResultView } from '@/components/DiagnoseModal';
import { DoctorResultView, DOCTOR_LABEL, DOCTOR_HINT } from '@/components/DoctorModal';
import {
  TakeoverDialog,
  DropLegacyLabelsDialog,
  TAKEOVER_LABEL,
  TAKEOVER_HINT,
  DROP_LABELS_LABEL,
  DROP_LABELS_HINT,
} from '@/components/TakeoverDialog';
import { AdoptClustersDialog } from '@/components/AdoptClustersDialog';
import { UnregisterConsequencesPanel } from '@/components/UnregisterConsequencesPanel';
import { TestConnectionModal } from '@/components/TestConnectionModal';
import { PendingPRsPanel } from '@/components/PendingPRsPanel';
import { CompletedChangesPanel } from '@/components/CompletedChangesPanel';
import { AutoMergeNote } from '@/components/AutoMergeNote';
import { PerClusterAddonOverridesEditor } from '@/components/PerClusterAddonOverridesEditor';
import { CLUSTER_VALUES_V4_TITLE } from '@/components/ReadOnlyValues';
import { HelperText } from '@/components/HelperText';
import { showToast } from '@/components/ToastNotification';
import { RowActionsMenu } from '@/components/RowActionsMenu';
import { InfoBanner } from '@/components/InfoBanner';
import { Popover, PopoverTrigger, PopoverContent } from '@/components/ui/popover';
import { prettyOperation } from '@/lib/utils';
import type { StatusSeverity } from '@/lib/clusterStatus';
import type { ConnectionsListResponse, TrackedPR, DiagnosticReport, DoctorClusterResponse } from '@/services/models';
import { prRef } from '@/lib/prRef'

type StatusFilter =
  | 'all'
  | 'healthy'
  | 'with_issues'
  | 'missing_in_argocd'
  | 'untracked'
  | 'deploying'
  | 'disabled_in_git';

// ClusterChangesSection — the unified "Changes" tab content (V2-cleanup-84.2).
// Pending changes (open PRs, via PendingPRsPanel) render on top; completed
// changes (GET /clusters/{name}/changes, via CompletedChangesPanel) render
// below. This wrapper tracks whether each half has loaded and whether it's
// empty, purely so it can collapse both into a single friendly empty state
// when the cluster genuinely has no changes at all — otherwise each panel
// shows its own loading/error/empty state independently.
function ClusterChangesSection({
  clusterName,
  onMergeDetected,
}: {
  clusterName: string;
  onMergeDetected: (pr: TrackedPR) => void;
}) {
  const [pendingPRs, setPendingPRs] = useState<TrackedPR[] | null>(null);
  const [completedChanges, setCompletedChanges] = useState<ClusterChange[] | null>(null);
  const [completedRefreshKey, setCompletedRefreshKey] = useState(0);

  const handlePendingData = useCallback((prs: TrackedPR[]) => setPendingPRs(prs), []);
  const handleCompletedData = useCallback((changes: ClusterChange[]) => setCompletedChanges(changes), []);

  const handleMergeDetected = useCallback(
    (pr: TrackedPR) => {
      onMergeDetected(pr);
      // A pending change just became a completed one — refetch the
      // completed-changes list so it shows up without a manual reload.
      setCompletedRefreshKey((n) => n + 1);
    },
    [onMergeDetected],
  );

  const bothLoaded = pendingPRs !== null && completedChanges !== null;
  const bothEmpty = bothLoaded && pendingPRs.length === 0 && completedChanges.length === 0;

  if (bothEmpty) {
    return (
      <EmptyState
        title="No changes yet"
        description="Enable, disable, or edit an addon on this cluster to see it here."
      />
    );
  }

  return (
    <div className="space-y-6">
      <div className="space-y-3">
        <h3 className="text-lg font-semibold text-[#0a2a4a] dark:text-gray-100">Pending changes</h3>
        <PendingPRsPanel
          cluster={clusterName}
          onMergeDetected={handleMergeDetected}
          onDataChange={handlePendingData}
        />
      </div>
      <CompletedChangesPanel
        cluster={clusterName}
        refreshKey={completedRefreshKey}
        onDataChange={handleCompletedData}
      />
    </div>
  );
}

// Format a UTC ISO-8601 timestamp as a relative "X ago" string. Mirrors the
// helper in ConnectivityBadge.tsx / ClusterStatusSummary.tsx — kept local
// here too rather than introducing a shared util for a three-line function.
function relativeTime(isoString: string): string {
  const then = new Date(isoString).getTime();
  const now = Date.now();
  const diffMs = now - then;
  if (diffMs < 0) return 'just now';
  const secs = Math.floor(diffMs / 1000);
  if (secs < 60) return `${secs}s ago`;
  const mins = Math.floor(secs / 60);
  if (mins < 60) return `${mins}m ago`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return `${hrs}h ago`;
  const days = Math.floor(hrs / 24);
  return `${days}d ago`;
}

// "Sync now" bounded-poll parameters (V2-cleanup-90.4 / L1): at most 4
// refetches, 2s apart, stopping early once last_reconcile.time changes.
const SYNC_POLL_MAX_ATTEMPTS = 4;
const SYNC_POLL_INTERVAL_MS = 2000;

// LO-41: a green "Synced" and a green "No differences" are only honest while
// the check behind them is fresh. A label can be taken off by hand a second
// after the check ran. Older than this, the pill and the tick turn neutral
// (the words "as of the last check, ..." stay).
export const SYNC_FRESH_WINDOW_MS = 10_000;
export function isSyncCheckFresh(isoTime: string | undefined, nowMs: number = Date.now()): boolean {
  if (!isoTime) return false;
  const t = new Date(isoTime).getTime();
  return !Number.isNaN(t) && nowMs - t < SYNC_FRESH_WINDOW_MS;
}

// Map GitOps sync states to severity levels and colors from clusterStatus.ts contract.
// Synced → good (green), OutOfSync → attention (amber), Sync failed → problem (red),
// Reconciling → pending (blue), Not synced yet → unknown (neutral/gray).
//
// Soft-tint colors (walk day 4 / S1 ride-along) — matches the existing
// StatusBadge pattern (light background + matching-hue text) instead of a
// solid fill with white text, so this pill reads consistently with every
// other status pill in the app.
function getSyncStatusStyle(state: 'synced' | 'out_of_sync' | 'failed' | 'reconciling' | 'unknown'): {
  severity: StatusSeverity;
  bgClass: string;
  textClass: string;
} {
  switch (state) {
    case 'synced':
      return {
        severity: 'good',
        bgClass: 'bg-green-50 dark:bg-green-900/30',
        textClass: 'text-green-700 dark:text-green-400',
      };
    case 'out_of_sync':
      return {
        severity: 'attention',
        bgClass: 'bg-amber-50 dark:bg-amber-900/30',
        textClass: 'text-amber-700 dark:text-amber-400',
      };
    case 'failed':
      return {
        severity: 'problem',
        bgClass: 'bg-red-50 dark:bg-red-900/30',
        textClass: 'text-red-700 dark:text-red-400',
      };
    case 'reconciling':
      return {
        severity: 'pending',
        bgClass: 'bg-[#d6eeff] dark:bg-blue-900/30',
        textClass: 'text-[#1a4a6a] dark:text-blue-300',
      };
    case 'unknown':
    default:
      return {
        severity: 'unknown',
        bgClass: 'bg-[#d6eeff] dark:bg-gray-700',
        textClass: 'text-[#1a4a6a] dark:text-gray-400',
      };
  }
}

/** Shown when saving addon changes found nothing to change on the cluster. */
export const TOGGLE_NOTHING_CHANGED =
  'Nothing to change — this cluster already has these addons.';
/** Shown to a non-admin in place of the ownership buttons. */
export const ADMIN_ONLY_OWNERSHIP_HINT =
  'Only an admin can take ownership of this cluster or remove its old labels.';
/** Same, once Sharko already owns the cluster: only the labels button is left for an admin. */
export const ADMIN_ONLY_LABELS_HINT = 'Only an admin can remove this cluster\'s old labels.';
/** Shown when removing the cluster failed and the server sent no sentence. */
export const REMOVE_CLUSTER_FAILED_FALLBACK =
  'Sharko could not write the cluster removal to Git. The cluster was not removed.';
/** Shown when saving the secret name failed and the server sent no sentence. */
export const SECRET_PATH_FAILED_FALLBACK =
  'Sharko could not write the secret name change to Git. Nothing was changed.';
/** Shown when Sharko could not open the pull request for addon changes. */
export const TOGGLE_NO_PR_ERROR =
  'Sharko could not open a pull request for these addon changes. Nothing was changed.';

// What the page says for a cluster ArgoCD knows and Sharko does not manage.
// Pinned by exact text in ClusterDetail.notmanaged.test.tsx.
// The 404 page for a cluster nobody knows. The Clusters page calls its table
// of open pull requests "Pending Registrations" when every row is a register,
// and "Pending Changes" otherwise, so both names are given (EP3 round S, S38).
// Pinned by exact text in ClusterDetail.notmanaged.test.tsx.
export const CLUSTER_NOT_FOUND_DESCRIPTION =
  'This cluster is not in your list of managed clusters. ' +
  'It may have been registered via a pending PR that has not yet merged. ' +
  'Open the Clusters page and look for an open PR under "Pending Registrations" or "Pending Changes".';

// The title of the amber banner shown while Sharko could not get a new EKS
// sign-in token but ArgoCD's connection still works (ep4 round S, S2). The
// body is the server's own sentence. Pinned by exact text in
// ClusterDetail.test.tsx.
export const TOKEN_RENEWAL_BANNER_TITLE = 'ArgoCD is still connected, for now';

/** Where Settings → Secrets Provider lives (Settings.tsx section key). */
export const SECRETS_PROVIDER_SETTINGS_ROUTE = '/settings?section=secrets-provider';
/**
 * The line under the Diagnostics banner when the secrets store is what is
 * failing and the server did not say it was an AWS login problem.
 *
 * Settings → Secrets Provider holds the store type, the region and the name
 * prefix. It holds no login for any store, so this line does not say to fix a
 * login there (ep4 round R, R1).
 */
/** Heading of the grey box shown when the connection checks were refused or turned away. */
export const DIAGNOSTICS_NOT_CHECKED_HEADING = "Sharko could not check its connections just now";
/** Label of the status-row field that says when Sharko last looked. Pinned by exact text. */
export const DRIFT_LAST_CHECK_LABEL = 'Last checked';
// LO-59: this pill is about the add-on choices (labels) Git and the cluster
// agree on. The connection page has its own "Out of sync" about the login, so
// a bare "Sync status" read like the two pages disagreed.
export const ADDON_CHOICE_LABEL = 'Add-on choice';
/** Note beside the Synced / Out of sync pill: the pill is the last check's answer, not a live one. */
export function syncAsOfNote(when: string): string {
  return `as of the last check, ${when}`;
}
export const DIFF_CHECKING_NOW = 'Checking now…';
export function diffCheckedAt(when: string): string {
  return `Checked ${when}. Labels changed since then show up at the next check.`;
}
export const DIFF_NO_DIFFERENCES = "No differences found at the last check — this secret's addon labels matched Git.";
/** Diff panel, when the last check failed: it compared nothing, so "no differences" would be false. */
export const DIFF_LAST_CHECK_FAILED =
  "The last check failed, so Sharko does not know whether this secret's addon labels match Git.";
/**
 * The Add-on choice pill when the last check was skipped. Nothing was
 * compared, so the pill never says "Synced" then (LO L1).
 */
export const SYNC_SKIPPED_LABEL = 'Skipped';
/** Last checked, after a skipped check that came with no reason. Never "OK". */
export const LAST_CHECK_SKIPPED_NO_REASON = 'skipped, nothing was compared';
/** Diff panel, when the last check was skipped (for example the Secret is not there yet). */
export const DIFF_LAST_CHECK_SKIPPED =
  "The last check did not compare this secret's addon labels with Git.";
/**
 * Under the labels that are on the connection but not in Git. Git is the
 * truth for those labels: every label write takes them off, also with
 * self-heal off, so say so before it happens (CLUSTERS-2).
 */
export const DIFF_REMOVED_TAKEN_OFF =
  "Sharko takes these off the next time it writes this cluster's labels, and Sync addon labels takes them off too. To keep one, add it to this cluster's labels in Git.";
export const DIAGNOSTICS_SECRETS_FIX_SENTENCE =
  'Check your secrets store settings in Settings → Secrets Provider, then test it there.';
/** The docs page that shows how to give Sharko an AWS login off EKS. */
export const AWS_LOGIN_DOCS_URL =
  'https://sharko.readthedocs.io/en/latest/operator/configuration/#aws-login';
export const AWS_LOGIN_DOCS_LINK_TEXT = 'Give Sharko an AWS login';
/** The remove window's box that keeps the cluster's ArgoCD connection (LO-51). */
export const KEEP_ARGO_CONNECTION_LABEL = "Keep this cluster's connection in ArgoCD"
export const KEEP_ARGO_CONNECTION_HELP =
  'Sharko stops managing the cluster, but ArgoCD keeps its login and anything it already runs there. Only the Sharko label comes off.'

/** The docs page that moves a pasted kubeconfig into a secrets store. */
export const INLINE_MIGRATE_DOCS_URL =
  'https://sharko.readthedocs.io/en/latest/operator/migrate-inline-credentials/';
export const INLINE_MIGRATE_LINK_TEXT = 'Move it to a secrets store';
/** Header line for a cluster whose login is a pasted kubeconfig. Pinned by exact text. */
export const INLINE_CREDS_NOTE =
  'This cluster uses a pasted kubeconfig that is kept only in ArgoCD. If that ArgoCD Secret is lost, so is the login.';
/** Settings: what stands in for the secret name on a pasted-kubeconfig cluster. */
export const INLINE_SETTINGS_LABEL = 'Cluster login';
export const INLINE_SETTINGS_VALUE = 'Pasted kubeconfig, kept only in ArgoCD. It has no secret name.';
export const NOT_MANAGED_TITLE = "Sharko doesn't manage this cluster yet";
/** LO-12: says where a person changes the per-cluster values. */
export const CONFIG_OVERRIDES_EDIT_SENTENCE =
  'To change these values, edit the cluster files in your Git repo.';
// The banner on a cluster whose adopt was cut off after its pull request
// merged (LO-110). Pinned by exact text in
// ClusterDetail.adoptunfinished.test.tsx. Adopt words only: an adopt does
// not "take over" anything (UI-7).
export const ADOPT_UNFINISHED_TITLE = 'The adopt of this cluster did not finish';
export const ADOPT_UNFINISHED_TEXT =
  "Its pull request merged, but Sharko has not started managing the cluster's ArgoCD connection yet. " +
  'Finishing the adopt does that. No new pull request is opened.';
export const ADOPT_FINISH_LABEL = 'Finish adopt';
// The same banner for a take over cut off the same way (LO-110). The
// page calls this action "Take ownership" everywhere (UI-4). Pinned in
// ClusterDetail.unfinishedjoin.test.tsx.
export const TAKEOVER_UNFINISHED_TITLE = 'Taking ownership of this cluster did not finish';
export const TAKEOVER_UNFINISHED_TEXT =
  "Its pull request merged, but Sharko does not own the cluster's ArgoCD connection yet. " +
  'Finish taking ownership to do that. No new pull request is opened.';
export const TAKEOVER_FINISH_LABEL = 'Finish taking ownership';
// The banner on a cluster an adopt or take over of an older version left
// half done (LO-99). Running it again is refused, so the way out is to
// remove it from Sharko, keep its ArgoCD connection, and adopt it again.
export const CONNECTION_NOT_OWNED_TITLE = "Sharko does not own this cluster's ArgoCD connection";
export const CONNECTION_NOT_OWNED_TEXT =
  "This cluster is in Sharko's list, but its ArgoCD connection is not Sharko's. " +
  'This happens when an older version of Sharko was cut off while adopting it or taking ownership of it. ' +
  'To finish it, remove the cluster from Sharko and keep its ArgoCD connection. ' +
  'Once that pull request is merged, adopt it again.';
export const CONNECTION_NOT_OWNED_ACTION_LABEL = 'Remove from Sharko, keep the connection';
export function notManagedDescription(name: string): string {
  return `ArgoCD already knows "${name}". Adopt it to bring it under Sharko, or take ownership of its connection.`;
}

/**
 * LO-11: true when the cluster list says this cluster is in ArgoCD and not
 * managed by Sharko. False for anything else, including a list that cannot be
 * read: the caller then asks for the comparison like before.
 */
async function listedAsNotManaged(name: string): Promise<boolean> {
  if (typeof api.getClusters !== 'function') return false;
  try {
    const resp = await api.getClusters();
    const hit = resp?.clusters?.find((c) => c.name === name);
    return hit !== undefined && hit.managed === false;
  } catch {
    return false;
  }
}

export function ClusterDetail() {
  const { name } = useParams<{ name: string }>();
  const navigate = useNavigate();
  const [data, setData] = useState<ClusterComparisonResponse | null>(null);
  // Pending PRs scoped to this cluster, indexed by addon name. We fetch
  // ALL open PRs for this cluster once and bucket per-addon in the FE so
  // the addons table can render an inline pending-PR badge without N
  // round-trips. PRs that didn't attribute an `addon` (e.g. cluster
  // register/deregister) are dropped from this map — they belong to the
  // cluster's separate PR panel.
  const [pendingPRsByAddon, setPendingPRsByAddon] = useState<Record<string, TrackedPR[]>>({});
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  /**
   * The HTTP status the comparison fetch failed with, or null when the
   * failure never reached the server (a dropped connection, a thrown
   * TypeError). A NUMBER, deliberately.
   *
   * This page used to decide whether to render the "cluster not found" empty
   * state by SEARCHING THE SERVER'S ERROR SENTENCE for "not found", "404" and
   * "cluster not found" — and its own comment admitted it was guessing. The
   * producer is `writeError(w, 404, "cluster not found")` in four handlers, so
   * the moment anyone rewords that sentence, or a different 404 arrives
   * phrased another way, this page silently renders the wrong screen. The
   * product owner's ruling is that presentation structure follows typed
   * facts, never equality between human sentences. The status code is the
   * typed fact, it is already on ApiError, and it was there the whole time.
   */
  const [errorStatus, setErrorStatus] = useState<number | null>(null);
  // True when the 404 carries the typed fact "ArgoCD knows this cluster,
  // Sharko does not manage it" (code `not_managed`, argocd_known true). The
  // page then offers Adopt and Take ownership instead of "not found". Decided
  // by the code in the body, never by the sentence.
  const [notManaged, setNotManaged] = useState(false);
  // The same fact for the loader, which must not depend on a render.
  const notManagedRef = useRef(false);
  const [notManagedAdoptOpen, setNotManagedAdoptOpen] = useState(false);
  // The Adopt dialog opened from the "adopt did not finish" banner (LO-110).
  const [finishAdoptOpen, setFinishAdoptOpen] = useState(false);
  // The address ArgoCD has for a cluster Sharko does not manage, from
  // /clusters/available. Shown in the Adopt dialog. Empty when unknown.
  // Kept with the cluster name it belongs to. The page stays mounted when
  // only the name in the address changes, so an address found for one
  // cluster must never show for the next one (EP3 round S, S30).
  const [notManagedServer, setNotManagedServer] = useState<{ name: string; url: string } | null>(null);
  const notManagedServerURL = notManagedServer && notManagedServer.name === name ? notManagedServer.url : undefined;
  // Set when an adopt or take ownership finished while its dialog was open.
  // The page reloads when the dialog closes, not before: a reload that finds
  // the cluster managed now would swap the page and take the open dialog
  // (and its result) off the screen.
  const reloadOnDialogCloseRef = useRef(false);
  // S2 (walk day 5 ride-along): manual refresh in the page header, on top
  // of the 30s auto-poll below. A separate flag from `loading` — fetchData
  // runs in background mode here (no full-page loading state), so the
  // button needs its own in-flight signal to show a spinner and disable
  // itself while the request is out.
  const [isRefreshing, setIsRefreshing] = useState(false);
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all');
  const [searchParams, setSearchParams] = useSearchParams();
  const activeSection = searchParams.get('section') || 'addons';
  // v4-wave2 8.1: a failing git/ArgoCD/vault connection surfaces here too,
  // not just on the Connections settings page. Only fires the two health
  // probes once the Diagnostics tab is actually open.
  const connHealth = useConnectionHealth(activeSection === 'diagnostics');
  // When switching section, preserve other query params (notably ?addon=…
  // which drives the deep-link scroll + highlight for the addons section).
  const setActiveSection = (s: string) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.set('section', s);
        return next;
      },
      { replace: true },
    );
  };
  // Deep-link: /clusters/X?section=addons&addon=Y → scroll to + briefly ring
  // the addon row. Read once; the useEffect below consumes it.
  const highlightAddon = searchParams.get('addon') || '';
  const [highlightedAddon, setHighlightedAddon] = useState<string>('');

  // When the page loads (or the addon query param changes) on the addons
  // section, turn the highlight on. Fade it out after 2s by clearing the
  // state — ComparisonRow removes its ring class. We intentionally DON'T
  // strip the ?addon= from the URL so the browser back-button returns to
  // the addon-page cleanly.
  useEffect(() => {
    if (!highlightAddon) return;
    if (activeSection !== 'addons') {
      // Moran landed here with ?addon=X but on a different section; switch
      // into addons so the highlight can actually run.
      setActiveSection('addons');
      return;
    }
    setHighlightedAddon(highlightAddon);
    const t = setTimeout(() => setHighlightedAddon(''), 2000);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [highlightAddon, activeSection]);
  const [configDiff, setConfigDiff] = useState<ConfigDiffResponse | null>(null);
  const [configDiffLoading, setConfigDiffLoading] = useState(false);
  const [configDiffError, setConfigDiffError] = useState<string | null>(null);
  const [clusterValuesYaml, setClusterValuesYaml] = useState<string | null>(null);
  const [configFetched, setConfigFetched] = useState(false);
  const [argocdBaseURL, setArgocdBaseURL] = useState<string>('');
  // Values editor — derive a GitHub deep-link from the active
  // connection so users can pop into github.com to see the file in context.
  const [gitRepoBase, setGitRepoBase] = useState<string>('');
  const [gitDefaultBranch, setGitDefaultBranch] = useState<string>('main');

  // Remove cluster
  const [removeModalOpen, setRemoveModalOpen] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [removeError, setRemoveError] = useState<string | null>(null);
  const [removePreview, setRemovePreview] = useState<DryRunResult | null>(null);
  const [removePreviewLoading, setRemovePreviewLoading] = useState(false);
  const [removePreviewError, setRemovePreviewError] = useState<string | null>(null);
  // Story 6.5 review fix — the consequences panel has to actually have
  // rendered (data OR an error the user has seen) before the confirm
  // button unlocks. Defaults to false so a freshly-opened modal always
  // starts locked, never briefly enabled before the panel reports in.
  const [consequencesReady, setConsequencesReady] = useState(false);
  // LO-51: keep the cluster's ArgoCD connection when taking it out of Sharko.
  const [keepArgoConnection, setKeepArgoConnection] = useState(false);

  // Brownfield takeover (v4 Wave 2, Epic 6). Both dialogs start on a
  // read — the preflight for the takeover, a dry run for the label drop —
  // so opening either one changes nothing.
  const [takeoverOpen, setTakeoverOpen] = useState(false);
  const [dropLabelsOpen, setDropLabelsOpen] = useState(false);

  // Test connection
  const [testResult, setTestResult] = useState<
    | { reachable?: boolean; success?: boolean; stage?: string; server_version?: string; error?: string; error_message?: string; suggestions?: string[]; steps?: VerifyStep[] }
    | TestClusterUnavailable
    | 'testing'
    | null
  >(null);
  // Check permissions (HD1, V3) — result now lives in the Diagnostics
  // section and PERSISTS until re-run or leaving, instead of a fading modal.
  const [diagnoseReport, setDiagnoseReport] = useState<DiagnosticReport | null>(null);
  const [diagnoseLoading, setDiagnoseLoading] = useState(false);
  const [diagnoseError, setDiagnoseError] = useState<string | null>(null);
  // Connection doctor (V2-cleanup-88.4/88.5, persisted in-section HD1) — the
  // six real-attempt checks against this cluster's connection. Result
  // persists in the Diagnostics section.
  const [doctorResult, setDoctorResult] = useState<DoctorClusterResponse | null>(null);
  const [doctorLoading, setDoctorLoading] = useState(false);
  const [doctorError, setDoctorError] = useState<string | null>(null);
  // Test connection modal (V2-cleanup-91.1/F5) — replaces inline results panel.
  const [testOpen, setTestOpen] = useState(false);

  // Manual "sync now" (V2-cleanup-89.4) — nudges the cluster-secret
  // reconciler instead of waiting for its periodic tick.
  const [syncingNow, setSyncingNow] = useState(false);
  // V2-cleanup-90.4 (L1) — bounded-poll state for the "sync now" refetch.
  // syncPollTimerRef holds the currently-scheduled setTimeout so it can be
  // cleared on unmount; syncPollCancelledRef is flipped in that same
  // cleanup so an in-flight fetchData that resolves just after unmount
  // never calls setState on a gone component.
  const syncPollTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const syncPollCancelledRef = useRef(false);

  useEffect(() => {
    return () => {
      syncPollCancelledRef.current = true;
      if (syncPollTimerRef.current) {
        clearTimeout(syncPollTimerRef.current);
        syncPollTimerRef.current = null;
      }
    };
  }, []);

  // One-time "Sync" (the panel's apply-git-to-secret action, v4-8-5;
  // renamed from "Re-sync now" — walk day 4 / S1) from the Managed cluster
  // secret panel. State declared here; the handler itself is declared below
  // (after fetchData) next to handleSyncNow.
  const [resyncModalOpen, setResyncModalOpen] = useState(false);
  const [resyncing, setResyncing] = useState(false);
  // Diff toggle for the Managed cluster secret panel's toolbar (walk day 4
  // / S1) — click-to-show, same pattern as the codebase's other
  // click-to-toggle help panels, rather than always rendering the diff.
  const [diffOpen, setDiffOpen] = useState(false);
  const authRole = useContext(AuthContext)?.role ?? null;

  // Secret path editing
  const [editingSecretPath, setEditingSecretPath] = useState(false);
  const [secretPathValue, setSecretPathValue] = useState('');
  const [secretPathSaving, setSecretPathSaving] = useState(false);
  // Defect 2.2: secret-path save now keeps the PR result so we can render a
  // clickable PR link (PRResultBanner) instead of dumping the raw URL as text.
  // `message` carries the non-PR / error fallback. `isError` (error review
  // package 2 walk finding) distinguishes a genuine failure from a plain
  // success message so the render below doesn't paint a failed save in
  // success-teal styling.
  const [secretPathResult, setSecretPathResult] = useState<{ pr?: PRWriteResult; message?: string; isError?: boolean } | null>(null);
  const [secretPathPreview, setSecretPathPreview] = useState<DryRunResult | null>(null);
  const [secretPathPreviewLoading, setSecretPathPreviewLoading] = useState(false);
  const [secretPathPreviewError, setSecretPathPreviewError] = useState<string | null>(null);

  // AI-enabled state — fetched once on mount so the "Ask AI" button on
  // sync_failing rows knows whether to render.
  const [aiEnabled, setAiEnabled] = useState<boolean>(false);

  // Addon toggles
  const [addonToggles, setAddonToggles] = useState<Record<string, boolean>>({});
  const [originalToggles, setOriginalToggles] = useState<Record<string, boolean>>({});
  const [applyingToggles, setApplyingToggles] = useState(false);
  const [toggleError, setToggleError] = useState<string | null>(null);
  // Defect 2.2: apply-toggles keeps the PR result so the success line is a
  // clickable PR link (PRResultBanner) instead of "Changes applied. PR: <url>".
  const [toggleResult, setToggleResult] = useState<{ pr?: PRWriteResult; message?: string } | null>(null);
  const [togglePreview, setTogglePreview] = useState<DryRunResult | null>(null);
  const [togglePreviewLoading, setTogglePreviewLoading] = useState(false);
  const [togglePreviewError, setTogglePreviewError] = useState<string | null>(null);

  // Enable-addon picker (Manage Addons card)
  const [pickerOpen, setPickerOpen] = useState(false);
  // Catalog names fetched eagerly on mount (V3-BUG-2 fix).
  const [pickerCatalogNames, setPickerCatalogNames] = useState<string[]>([]);
  const [pickerCatalogLoading, setPickerCatalogLoading] = useState(false);
  const [pickerCatalogError, setPickerCatalogError] = useState<string | null>(null);
  const [catalogFetched, setCatalogFetched] = useState(false);

  // v4 Wave 1 Story 4.3 (UI half): whether the connected repo has been
  // bootstrapped in the v4 data-file format. /repo/status's `initialized`
  // reports exactly this — since Story 4.2, the engine pin
  // (engine/application.yaml) is the ONLY marker a v4 bootstrap PR is
  // guaranteed to write, so `initialized: true` means "this repo is v4".
  // Defaults to false (the v3 flow) so a fetch failure, a repo that
  // hasn't been bootstrapped yet, or a test that doesn't mock
  // getRepoStatus all fall back to the existing, unaffected v3 behavior
  // below — this is additive, never a replacement for the v3 toggle
  // flow.
  const [isV4, setIsV4] = useState(false);
  const [repoFormat, setRepoFormat] = useState<RepoFormat | undefined>(undefined);
  useEffect(() => {
    let cancelled = false;
    // Defensive typeof guard: several test suites mock `api` as a small,
    // hand-picked object (only the methods that specific suite exercises)
    // rather than spreading the real module, so `getRepoStatus` may not
    // exist on the mock. Skipping the call there is exactly right —
    // isV4 stays false, the existing v3 behavior those suites assert on.
    if (typeof api.getRepoStatus !== 'function') return;
    api.getRepoStatus()
      .then((res) => {
        if (cancelled) return;
        setIsV4(res.initialized);
        // v4.0.4 U9b: where the values-file link points.
        setRepoFormat(toRepoFormat(res.format));
      })
      .catch(() => { if (!cancelled) { setIsV4(false); setRepoFormat(undefined); } });
    return () => { cancelled = true; };
  }, []);

  // v4 enable dialog (V4EnableAddonDialog) — opened from the
  // EnableAddonPicker instead of staging into addonToggles when isV4,
  // since a v4 write is validated per-addon BEFORE any PR exists (the
  // bulk toggle-and-apply flow below is v3-only: it PATCHes labels onto
  // managed-clusters.yaml, which v4 no longer authors — design doc
  // §2.4).
  const [v4EnableAddon, setV4EnableAddon] = useState<string | null>(null);

  // addon_secrets_ready pre-warn (V2-cleanup-88.5, L4): when this cluster
  // has no resolvable connection credentials, staging a secret-bearing
  // addon for enable fires a background dry-run of the exact same
  // pre-flight gate EnableAddon applies, so a would-be 422 shows up here as
  // an inline warning INSTEAD of surprising the user after "Apply
  // Changes". Keyed by addon name; the message is the backend's own
  // MissingClusterCredentialsError text, rendered verbatim.
  const [addonSecretWarnings, setAddonSecretWarnings] = useState<Record<string, string>>({});

  // Compute display status from test result + server state.
  //
  // Priority order (walk day 4 / S4 — "the connected→unknown flip" fix):
  //
  //  1. testResult — a test the user ran THIS session, for instant feedback
  //     right after clicking Test connection. Lives in tab-local React
  //     state, so it dies on remount (leaving the page and coming back).
  //  2. data.cluster.sharko_status — Sharko's OWN persisted test result
  //     (internal/observations, via GET .../comparison). This is the fix:
  //     before it existed here, losing testResult on remount fell straight
  //     through to ArgoCD's OWN connection report (cluster_connection_state
  //     below) with nothing of Sharko's own in between — so a connectivity
  //     test that had genuinely passed could read "Unknown" the moment the
  //     user navigated away and back, even though Sharko still remembered
  //     it. sharko_status already speaks the same 5-state ladder StatusBadge
  //     renders (Unknown/Connected/Verified/Operational/Unreachable — see
  //     internal/observations.ClusterStatus), so it maps straight across.
  //  3. cluster_connection_state — ArgoCD's OWN live signal, kept as a
  //     fallback for installs without an observation store wired.
  //  4. total_healthy > 0 — last-resort inference from ArgoCD's addon health.
  const computedStatus = useMemo((): string => {
    if (testResult && testResult !== 'testing') {
      // A "test unavailable" result (no secrets backend on the active
      // connection) does NOT mean the cluster is unreachable — it means
      // the test feature itself is unavailable. Fall through to the
      // server-reported state instead of marking the cluster red.
      // Nor does a failed login read (ep4 round T): Sharko never asked the
      // cluster, so it cannot say the cluster is unreachable.
      if (!isTestClusterUnavailable(testResult) && !isCredentialLookupFailure(testResult)) {
        if (testResult.reachable || testResult.success) return 'connected';
        return 'unreachable';
      }
    }
    // A failed last check is never shown as Connected: Sharko's own last test
    // failed, or ArgoCD reports its connection to the cluster as failed. This
    // comes BEFORE the saved "Connected"/"Operational" words, which describe
    // an older, better moment.
    if (data?.cluster?.test_failing) return 'unreachable';
    const argoState = (data?.cluster_connection_state ?? '').toLowerCase();
    if (argoState === 'failed' || argoState === 'unreachable') return 'unreachable';
    const persisted = (data?.cluster?.sharko_status ?? '').toLowerCase();
    if (persisted === 'connected' || persisted === 'verified' || persisted === 'operational' || persisted === 'unreachable') {
      return persisted;
    }
    if (data?.cluster_connection_state) {
      const state = data.cluster_connection_state.toLowerCase();
      if (state === 'successful' || state === 'connected') return 'connected';
      if (state === 'unreachable' || state === 'failed') return 'unreachable';
    }
    // If cluster has healthy addons, show operational
    if (data && data.total_healthy > 0) return 'operational';
    return 'unknown';
  }, [testResult, data]);

  // "Not connected yet" (V2-cleanup-85.1): before this fix, an un-probed
  // cluster showed the same "Unknown" fact three separate times — the type
  // badge, the status badge, and a banner — because each one independently
  // falls back to "no information" when Sharko has never heard from ArgoCD
  // about this cluster. Collapse them into a single signal: no ArgoCD
  // connection status has been observed AND there's no server URL to derive
  // a type from. Deliberately narrow (both conditions, not either) so a
  // cluster that resolves a type from its server URL, or has a real
  // argocd_connection_status, keeps its normal badges — this only touches
  // the case where every signal is simultaneously empty.
  const notConnected = useMemo((): boolean => {
    const argoStatus = (data?.argocd_connection_status ?? '').trim().toLowerCase();
    const serverUrl = (data?.cluster?.server_url ?? '').trim();
    return (argoStatus === '' || argoStatus === 'unknown') && serverUrl === '';
  }, [data]);

  // True once a load has filled the addon on/off map for this cluster.
  const togglesSeededRef = useRef(false);
  const fetchData = useCallback(async (background = false): Promise<ClusterComparisonResponse | undefined> => {
    if (!name) return undefined;
    try {
      if (!background) {
        setLoading(true);
        setError(null);
        setErrorStatus(null);
        setNotManaged(false);
        togglesSeededRef.current = false;
      }
      // LO-11: ask the cluster list first when the page is opened (and on
      // reloads of the not-managed page). A cluster the list says Sharko does
      // not manage has no comparison, so asking for it only fills the browser
      // console with a 404. The list is the answer; the comparison 404 stays
      // as the fallback when the list cannot say.
      if (!background || notManagedRef.current) {
        const listed = await listedAsNotManaged(name);
        if (listed) {
          setData(null);
          setError(notManagedDescription(name));
          setErrorStatus(404);
          setNotManaged(true);
          notManagedRef.current = true;
          return undefined;
        }
      }
      // Fetch cluster-scoped open PRs alongside the comparison so the
      // addons table can render per-row pending-PR badges. The .catch
      // keeps the page rendering when the PR-tracker is disabled.
      const [result, connections, prsResp] = await Promise.all([
        api.getClusterComparison(name),
        api.getConnections().catch(() => null),
        fetchTrackedPRs({ status: 'open', cluster: name }).catch(() => null),
      ]);
      setData(result);
      // Clear an earlier error only once there is fresh data to show. A
      // background reload that fails keeps whatever is on screen (the
      // error page, the not-managed page, or the last good data).
      setError(null);
      setErrorStatus(null);
      setNotManaged(false);
      notManagedRef.current = false;

      // Bucket pending PRs by addon so ComparisonRow can look up its own
      // row in O(1). PRs without an `addon` field (cluster register/
      // deregister, init) are dropped — they belong on the cluster's PRs
      // section, not in the addon row.
      if (prsResp?.prs) {
        const byAddon: Record<string, TrackedPR[]> = {};
        for (const pr of prsResp.prs) {
          if (!pr.addon) continue;
          if (pr.last_status.toLowerCase() !== 'open') continue;
          if (!byAddon[pr.addon]) byAddon[pr.addon] = [];
          byAddon[pr.addon].push(pr);
        }
        setPendingPRsByAddon(byAddon);
      } else {
        setPendingPRsByAddon({});
      }
      // Initialize addon toggles from cluster data. Only include rows that are
      // genuine catalog addons (git_configured === true). Rows with status
      // 'untracked_in_argocd' or 'sharko_system' are NOT catalog addons and
      // must never enter the toggle map — if they did, they'd appear in the
      // picker and could be sent to the PATCH endpoint as labels, producing
      // an inconsistent gitops state (V2-cleanup-32 fix).
      //
      // V3-AP1: DO NOT reseed toggles on a background refetch when there are
      // unsaved changes or an open preview — the background poll would silently
      // discard the user's pending toggle edit and strand the preview. Only
      // seed toggles on the foreground/first load (background === false).
      //
      // A background reload still seeds them when no load has seeded them
      // yet: the page was the not-managed page or an error page, and an
      // adopt or take over just made it a managed cluster. Without this the
      // page shows an empty addon map (EP3 round S, S28).
      if (!background || !togglesSeededRef.current) {
        togglesSeededRef.current = true;
        const toggleMap: Record<string, boolean> = {};
        result.addon_comparisons.forEach((a: { addon_name: string; git_enabled: boolean; git_configured: boolean; status?: string }) => {
          if (!a.git_configured) return;
          if (a.status === 'untracked_in_argocd' || a.status === 'sharko_system') return;
          toggleMap[a.addon_name] = a.git_enabled;
        });
        setAddonToggles(toggleMap);
        setOriginalToggles(toggleMap);
      }
      if (connections) {
        const active = (connections as ConnectionsListResponse).connections.find(
          (c) => c.name === (connections as ConnectionsListResponse).active_connection || c.is_active
        );
        // Links use only the public address from the Helm chart, never the
        // address Sharko itself calls (often inside the cluster).
        const publicURL = (connections as ConnectionsListResponse).argocd_public_url;
        if (publicURL) {
          setArgocdBaseURL(publicURL.replace(/\/$/, ''));
        }
        if (active?.git_provider === 'github' && active.git_repo_identifier) {
          setGitRepoBase(`https://github.com/${active.git_repo_identifier}`);
        }
        if (active?.gitops?.base_branch) {
          setGitDefaultBranch(active.gitops.base_branch);
        }
      }
      // V2-cleanup-90.4 (L1): return the freshly-fetched comparison so
      // callers (the "Sync now" bounded poll) can read the new
      // last_reconcile.time without waiting for a render + effect round
      // trip through `data` state.
      return result;
    } catch (e: unknown) {
      if (!background) {
        setError(
          e instanceof Error
            ? e.message
            : `Failed to load comparison for cluster: ${name}`,
        );
        setErrorStatus(e instanceof ApiError ? e.status : null);
        const isNotManaged =
          e instanceof ApiError &&
          e.status === 404 &&
          e.body?.code === 'not_managed' &&
          e.body?.argocd_known === true;
        setNotManaged(isNotManaged);
        notManagedRef.current = isNotManaged;
      }
      return undefined;
    } finally {
      setLoading(false);
    }
  }, [name]);

  // S2 (walk day 5 ride-along): the page-header Refresh button. fetchData
  // itself already fetches the cluster-scoped tracked PRs alongside the
  // comparison (see the Promise.all above) — background=true keeps this a
  // quiet refetch (no full-page loading flash), while isRefreshing gives
  // the button its own spinner/disabled state.
  const handleRefresh = useCallback(async () => {
    setIsRefreshing(true);
    try {
      await fetchData(true);
    } finally {
      setIsRefreshing(false);
    }
  }, [fetchData]);

  // Stable onSaved for the per-cluster overrides editor — passing a fresh
  // arrow function on every render would defeat the editor's React.memo
  // prop-equality check and re-trigger its useEffects every parent tick.
  const handlePerClusterOverridesSaved = useCallback(() => {
    setConfigFetched(false);
  }, []);


  const handlePreviewRemoveCluster = useCallback(async () => {
    if (!name) return;
    setRemovePreviewLoading(true);
    setRemovePreviewError(null);
    try {
      const result = await (keepArgoConnection
        ? deregisterCluster(name, undefined, true, 'git')
        : deregisterCluster(name, undefined, true));
      setRemovePreview(result);
    } catch (e: unknown) {
      setRemovePreviewError(e instanceof Error ? e.message : 'Failed to generate preview');
    } finally {
      setRemovePreviewLoading(false);
    }
  }, [name, keepArgoConnection]);

  const handleRemoveCluster = useCallback(async () => {
    if (!name) return;
    setRemoving(true);
    setRemoveError(null);
    try {
      // Let the global GitOps auto-merge setting decide — don't pass an override.
      const result = await (keepArgoConnection
        ? deregisterCluster(name, undefined, false, 'git')
        : deregisterCluster(name));
      // deregisterCluster wraps its PR fields under `git` — hand THAT to the
      // banner (extractPR reads pr_url/pr_id/merged off the object it's given).
      const git = result?.git ?? null;
      const merged = git?.merged ?? false;
      // v4.0.4 review fix: the server answers 200 with status "failed" when
      // the Git step did not happen. Stay here and say so.
      const failure = writeFailureMessage(result, REMOVE_CLUSTER_FAILED_FALLBACK);
      if (failure) {
        setRemoveError(failure);
        setRemoving(false);
        return;
      }

      // V3-D5: on successful removal navigate to Clusters list with the removal
      // PR in router state — the Clusters page shows it as a dismissible note.
      // The detail page is soon-dead for auto-merge, and for manual the cluster
      // stays in the list with its open-PR badge, so better to land where the
      // action lives. On failure: stay on the page + show the error (unchanged).
      setRemoveModalOpen(false);
      setRemoving(false);
      navigate('/clusters', {
        state: {
          removalPR: {
            cluster: name,
            pr_url: git?.pr_url,
            pr_id: git?.pr_id,
            merged: merged,
            // Where the cluster's login stays in AWS (LO-103). Sharko
            // never deletes it; the Clusters page says so.
            login_kept: result?.login_kept,
          },
        },
      });
    } catch (e: unknown) {
      setRemoveError(e instanceof Error ? e.message : 'Failed to remove cluster');
      setRemoving(false);
    }
  }, [name, navigate, keepArgoConnection]);

  const hasToggleChanges = useMemo(() => {
    return Object.keys(addonToggles).some((k) => addonToggles[k] !== originalToggles[k]);
  }, [addonToggles, originalToggles]);

  // Builds the enabled/staged-only toggle payload shared by preview + apply
  // so the two paths can never diverge (V2-cleanup-32 fix logic).
  const buildTogglePayload = useCallback(() => {
    const payload: Record<string, boolean> = {};
    for (const [k, v] of Object.entries(addonToggles)) {
      const wasEnabled = originalToggles[k] === true;
      const isEnabled = v === true;
      // Include if currently enabled, was enabled (being removed), or is newly staged
      if (wasEnabled || isEnabled) {
        payload[k] = v;
      }
    }
    return payload;
  }, [addonToggles, originalToggles]);

  const handlePreviewToggles = useCallback(async () => {
    if (!name) return;
    setTogglePreviewLoading(true);
    setTogglePreviewError(null);
    try {
      const payload = buildTogglePayload();
      const result = await updateClusterAddons(name, payload, true);
      setTogglePreview(result);
    } catch (e: unknown) {
      setTogglePreviewError(e instanceof Error ? e.message : 'Failed to generate preview');
    } finally {
      setTogglePreviewLoading(false);
    }
  }, [name, buildTogglePayload]);

  const handleApplyToggles = useCallback(async () => {
    if (!name) return;
    setApplyingToggles(true);
    setToggleError(null);
    setToggleResult(null);
    try {
      // Send only keys that are currently enabled OR being staged for a change
      // (enabled→disabled or never-enabled→enabled). Do NOT send keys for addons
      // that are disabled-in-git with no pending change — those are catalog addons
      // the operator never touched on this cluster. Sending them as `false` would
      // add spurious labels to managed-clusters.yaml (V2-cleanup-32 fix).
      const payload = buildTogglePayload();
      const result = await updateClusterAddons(name, payload);
      // v4 PATCH /clusters/{name} returns the PR under `git` — extractPR
      // reads that shape. Every v4 change goes through a pull request, so
      // the only truthful outcomes are: a PR (open or merged), a partial
      // failure (no PR could be opened), or nothing to change.
      const { prUrl } = extractPR(result);
      // "failed" (HTTP 200, v3 path) and "partial" with no PR both mean
      // nothing was written — show it as an error (v4.0.4 review fix).
      const failure = writeFailureMessage(result, TOGGLE_NO_PR_ERROR);
      if (failure) {
        setToggleError(failure);
        return;
      } else if (prUrl) {
        setToggleResult({ pr: result });
      } else {
        setToggleResult({ message: TOGGLE_NOTHING_CHANGED });
      }
      setOriginalToggles({ ...addonToggles });
      setTogglePreview(null);
      setTogglePreviewError(null);
      // Same fix as the v4 enable dialog's onApplied: refetch immediately
      // so a newly-opened enable PR shows up as a pending row right away
      // instead of waiting for the next 10-30s background poll.
      void fetchData(true);
    } catch (e: unknown) {
      setToggleError(e instanceof Error ? e.message : 'Failed to apply changes');
    } finally {
      setApplyingToggles(false);
    }
  }, [name, addonToggles, buildTogglePayload, fetchData]);

  const handlePreviewSecretPath = useCallback(async () => {
    if (!name) return;
    setSecretPathPreviewLoading(true);
    setSecretPathPreviewError(null);
    try {
      const result = await updateClusterSettings(name, { secret_path: secretPathValue, dry_run: true });
      setSecretPathPreview(result);
    } catch (e: unknown) {
      setSecretPathPreviewError(e instanceof Error ? e.message : 'Failed to generate preview');
    } finally {
      setSecretPathPreviewLoading(false);
    }
  }, [name, secretPathValue]);

  // handleSyncNow triggers a manual reconcile (V2-cleanup-89.4) instead of
  // waiting for the reconciler's periodic tick. The endpoint returns 202 as
  // soon as the trigger is accepted — the reconcile itself runs
  // asynchronously server-side, so a single blind refetch could easily land
  // before it finished.
  //
  // V2-cleanup-90.4 (L1): replaced the single blind 1.5s refetch with a
  // bounded poll — up to SYNC_POLL_MAX_ATTEMPTS refetches,
  // SYNC_POLL_INTERVAL_MS apart, stopping as soon as last_reconcile.time
  // changes from the value observed right before the click. The timer is
  // tracked in a ref so it can be cleared on unmount (no setState-after-
  // unmount), and the spinner stays lit through the FIRST refetch landing,
  // not just until the 202 is accepted.
  const handleSyncNow = useCallback(async () => {
    if (!name) return;
    setSyncingNow(true);
    const preClickTime = data?.cluster?.last_reconcile?.time;
    try {
      await reconcileCluster(name);
      showToast(`Refresh triggered for cluster "${name}".`, 'success');

      let attempt = 0;
      const pollOnce = async () => {
        attempt += 1;
        const result = await fetchData(true);
        if (syncPollCancelledRef.current) return;
        // Spinner stays lit only through the first refetch landing —
        // whether or not that refetch detected a change.
        if (attempt === 1) {
          setSyncingNow(false);
        }
        const newTime = result?.cluster?.last_reconcile?.time;
        const changed = newTime !== undefined && newTime !== preClickTime;
        if (changed || attempt >= SYNC_POLL_MAX_ATTEMPTS) {
          syncPollTimerRef.current = null;
          return;
        }
        syncPollTimerRef.current = setTimeout(() => {
          void pollOnce();
        }, SYNC_POLL_INTERVAL_MS);
      };

      syncPollTimerRef.current = setTimeout(() => {
        void pollOnce();
      }, SYNC_POLL_INTERVAL_MS);
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Failed to trigger refresh', 'error');
      setSyncingNow(false);
    }
  }, [name, fetchData, data]);

  // handleResyncNow — one-time "Re-sync now" from the drift view (v4-8-5).
  // Unlike handleSyncNow above (a fleet-wide nudge that returns 202 and
  // runs async), this is a targeted, synchronous, single-cluster action:
  // it always re-applies Sharko's addon labels for THIS cluster to match
  // git, regardless of the managed_cluster_self_heal setting, and returns
  // 200 with the diff it applied — no polling needed, one refetch is enough.
  const handleResyncNow = useCallback(async () => {
    if (!name) return;
    setResyncing(true);
    try {
      const result = await resyncClusterLabels(name);
      showToast(result.message, resyncToastType(result.outcome));
      setResyncModalOpen(false);
      await fetchData(true);
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Failed to re-sync cluster labels', 'error');
    } finally {
      setResyncing(false);
    }
  }, [name, fetchData]);

  const handleTestConnection = useCallback(async () => {
    if (!name) return;
    // F5 (V2-cleanup-91.1): open the modal instead of rendering inline.
    setTestOpen(true);
  }, [name]);

  // HD1 (V3): run Check permissions and render the result in the Diagnostics
  // section. Same POST /clusters/{name}/diagnose call the old modal made; only
  // WHERE the result renders (in-section) and its LIFETIME (persists) changed.
  const handleCheckPermissions = useCallback(async () => {
    if (!name) return;
    setDiagnoseLoading(true);
    setDiagnoseError(null);
    try {
      const report = await diagnoseCluster(name);
      setDiagnoseReport(report);
    } catch (e: unknown) {
      setDiagnoseError(e instanceof Error ? e.message : 'Diagnosis failed');
    } finally {
      setDiagnoseLoading(false);
    }
  }, [name]);

  // HD1 (V3): run the connection doctor and render its six checks in the
  // Diagnostics section (persists). Same POST /clusters/{name}/doctor call.
  const handleRunDoctor = useCallback(async () => {
    if (!name) return;
    setDoctorLoading(true);
    setDoctorError(null);
    try {
      const result = await doctorCluster(name);
      setDoctorResult(result);
    } catch (e: unknown) {
      setDoctorError(e instanceof Error ? e.message : 'Connection doctor failed');
    } finally {
      setDoctorLoading(false);
    }
  }, [name]);

  // Open the enable-addon picker. The catalog is now fetched eagerly on mount
  // (V3-BUG-2 fix) so this just opens the picker; the lazy-fetch fallback is
  // kept as a no-op (the early-return when pickerCatalogNames is populated) for
  // safety — it never runs in normal flow since the mount effect beat it.
  const handleOpenPicker = useCallback(async () => {
    setPickerOpen(true);
    setPickerCatalogError(null);
    if (pickerCatalogNames.length > 0) return; // already fetched (eagerly or fallback)
    setPickerCatalogLoading(true);
    try {
      const catalog = await api.getAddonCatalog();
      setPickerCatalogNames(catalog.addons.map((a) => a.addon_name));
    } catch (e: unknown) {
      setPickerCatalogError(e instanceof Error ? e.message : 'Failed to load catalog');
    } finally {
      setPickerCatalogLoading(false);
    }
  }, [pickerCatalogNames]);

  // addon_secrets_ready pre-warn (V2-cleanup-88.5, L4). Only worth the
  // round-trip when this cluster has no resolvable connection credentials
  // (addon_secrets_ready === false) — a ready cluster's dry-run always
  // succeeds regardless of the addon, so there's nothing to warn about.
  // A secret-LESS addon's dry-run also always succeeds (EnableAddon's
  // pre-flight gate is a no-op for it) — this only fires for the real
  // "secret-bearing addon + cred-less cluster" combination, and the
  // message rendered is the backend's own text, verbatim.
  const checkAddonSecretWarning = useCallback(async (addonName: string) => {
    if (!name) return;
    if (data?.cluster.addon_secrets_ready !== false) return;
    try {
      await previewEnableAddon(name, addonName);
      // Dry-run succeeded — no secrets gate applies to this addon; clear
      // any stale warning from a previous selection of the same addon.
      setAddonSecretWarnings((prev) => {
        if (!(addonName in prev)) return prev;
        const next = { ...prev };
        delete next[addonName];
        return next;
      });
    } catch (e: unknown) {
      setAddonSecretWarnings((prev) => ({
        ...prev,
        [addonName]: e instanceof Error ? e.message : 'Sharko cannot confirm this addon can be enabled on this cluster yet.',
      }));
    }
  }, [name, data]);

  const handleSelectSuggestion = useCallback(async (suggestion: string) => {
    if (!name) return;
    try {
      await updateClusterSettings(name, { secret_path: suggestion });
      showToast(`Secret name updated to: ${suggestion}`, 'success');
      // Auto-retry the test with the new secret name
      setTestResult('testing');
      const result = await testClusterConnection(name);
      setTestResult(result);
    } catch (err) {
      setTestResult({ reachable: false, error: err instanceof Error ? err.message : 'Failed to update secret name' });
    }
  }, [name]);

  const fetchConfigDiff = useCallback(async () => {
    if (!name) return;
    try {
      setConfigDiffLoading(true);
      setConfigDiffError(null);
      const result = await api.getConfigDiff(name);
      setConfigDiff(result);
    } catch (e: unknown) {
      setConfigDiffError(
        e instanceof Error ? e.message : 'Failed to load config diff',
      );
    } finally {
      setConfigDiffLoading(false);
    }
  }, [name]);

  useEffect(() => {
    void fetchData();
  }, [fetchData]);

  // V3-BUG-2 fix: fetch the addon catalog eagerly on mount so `pickerCatalogNames`
  // is populated independent of whether the "Add addon" picker was ever opened.
  // Before this, a 0-addon cluster hid the "Add addon" button because `noCatalog`
  // was true (derived from the empty per-cluster `addonToggles` map) — but the button's
  // click was the only trigger for the catalog fetch, creating a catch-22. Now the
  // catalog fetch runs once on load, and `noCatalog` is recomputed off the REAL catalog.
  useEffect(() => {
    if (catalogFetched) return;
    setCatalogFetched(true);
    setPickerCatalogLoading(true);
    setPickerCatalogError(null);
    api
      .getAddonCatalog()
      .then((catalog) => {
        setPickerCatalogNames(catalog.addons.map((a) => a.addon_name));
      })
      .catch((e: unknown) => {
        setPickerCatalogError(e instanceof Error ? e.message : 'Failed to load catalog');
      })
      .finally(() => {
        setPickerCatalogLoading(false);
      });
  }, [catalogFetched]);

  // Fetch AI-enabled status once on mount. The AI assistant is OPT-IN and
  // hidden by default (V2-cleanup-55.4, master gate in Layout.tsx): every
  // "Ask AI" affordance on this page — the connection banners and the
  // sync_failing rows — renders only when an AI provider is configured.
  useEffect(() => {
    api
      .getAIStatus()
      .then((res) => setAiEnabled(res.enabled))
      .catch(() => setAiEnabled(false));
  }, []);

  // Adaptive polling: 10s while any addon is actively changing (deploying or
  // sync_failing), 30s otherwise. The interval is recreated whenever the
  // "active" state flips so the cadence adjusts immediately.
  const hasActiveAddon = useMemo(() => {
    if (!data) return false;
    return data.addon_comparisons.some(
      (a) => a.status === 'deploying' || a.status === 'sync_failing',
    );
  }, [data]);

  // No background reload while the Adopt or Take ownership dialog is open.
  // On the not-managed page those dialogs live inside the error screen, and
  // a reload that finds the cluster managed would take them off the screen
  // in the middle of the flow. The page reloads when the dialog closes.
  const actionDialogOpen = notManagedAdoptOpen || takeoverOpen || finishAdoptOpen;
  useEffect(() => {
    if (actionDialogOpen) return;
    const intervalMs = hasActiveAddon ? 10_000 : 30_000;
    const interval = setInterval(() => {
      void fetchData(true);
    }, intervalMs);
    return () => clearInterval(interval);
  }, [fetchData, hasActiveAddon, actionDialogOpen]);

  // The not-managed page: find the address ArgoCD has for this cluster, so
  // the Adopt dialog can show it. Best effort; no address shows "--".
  useEffect(() => {
    if (!notManaged || !name) return;
    let cancelled = false;
    Promise.resolve(api.getAvailableClusters?.())
      .then((list) => {
        if (cancelled || !Array.isArray(list)) return;
        const hit = list.find((c) => c.name === name);
        if (hit?.server_url) setNotManagedServer({ name, url: hit.server_url });
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [notManaged, name]);

  // One array for the life of the page, so the Adopt dialog does not start
  // over every time this page renders.
  const notManagedClusters = useMemo<Cluster[]>(
    () => (name ? [{ name, labels: {}, managed: false, server_url: notManagedServerURL }] : []),
    [name, notManagedServerURL],
  );

  // The cluster the "Finish adopt" button hands the Adopt dialog. Built from
  // strings only, so it stays the same array while the page reloads.
  const finishAdoptServerURL = data?.cluster?.server_url;
  const finishAdoptClusters = useMemo<Cluster[]>(
    () => (name ? [{ name, labels: {}, managed: true, server_url: finishAdoptServerURL }] : []),
    [name, finishAdoptServerURL],
  );

  const closeNotManagedDialog = useCallback((close: () => void) => {
    close();
    if (reloadOnDialogCloseRef.current) {
      reloadOnDialogCloseRef.current = false;
      void fetchData(true);
    }
  }, [fetchData]);

  useEffect(() => {
    if (activeSection === 'config' && !configFetched && name) {
      setConfigFetched(true);
      void fetchConfigDiff();
      api
        .getClusterValues(name)
        .then((res) => setClusterValuesYaml(res.values_yaml))
        .catch(() => {
          // Cluster values file may not exist — that's OK
        });
    }
  }, [activeSection, configFetched, name, fetchConfigDiff]);

  const filteredAddons = useMemo(() => {
    if (!data) return [];
    const addons = data.addon_comparisons;
    if (statusFilter === 'all') return addons;

    return addons.filter((addon) => {
      switch (statusFilter) {
        case 'healthy':
          return addon.status === 'healthy';
        case 'with_issues':
          // sync_failing is a real issue — show it in the with_issues filter.
          // deploying is informational (active rollout with no error) — not an issue.
          return ['progressing', 'unknown_health', 'unhealthy', 'unknown_state', 'sync_failing'].includes(
            addon.status ?? '',
          );
        case 'missing_in_argocd':
          return addon.status === 'missing_in_argocd';
        case 'untracked':
          return addon.status === 'untracked_in_argocd';
        case 'deploying':
          return addon.status === 'deploying';
        case 'disabled_in_git':
          return addon.status === 'disabled_in_git';
        default:
          return true;
      }
    });
  }, [data, statusFilter]);

  // Pending-addon rows (walk day 5 finding): an addon whose enable PR
  // hasn't merged yet has no comparison row at all — git doesn't know
  // about it until the PR lands, so it fetches, resolves, and shows
  // nothing to the operator right after they click "Done". Same gap the
  // catalog's PendingAddonCard closed for the marketplace grid; here we
  // close it for the per-cluster addon table.
  //
  // Built straight off pendingPRsByAddon (already scoped to this cluster's
  // open PRs with an addon attribution) rather than re-filtering the raw
  // PR list — one row per addon name that has an open PR but no matching
  // comparison entry. Once the PR merges and the comparison refetches, the
  // addon gets a real row and drops out of this list on its own.
  const existingAddonNames = useMemo(() => {
    const names = new Set<string>();
    (data?.addon_comparisons ?? []).forEach((a) => names.add(a.addon_name.trim().toLowerCase()));
    return names;
  }, [data]);

  const pendingAddonRows = useMemo(() => {
    return Object.entries(pendingPRsByAddon)
      .filter(([addonName]) => !existingAddonNames.has(addonName.trim().toLowerCase()))
      .map(([addonName, prs]) => ({ addonName, prs }));
  }, [pendingPRsByAddon, existingAddonNames]);

  // Pending rows aren't health-classified (no deployed/version/issue data
  // to filter on), so — same convention as the catalog's pending ghosts —
  // they only show in the unfiltered view, not under a status filter chip.
  const visiblePendingAddonRows = statusFilter === 'all' ? pendingAddonRows : [];

  const handleStatusFilter = (filter: StatusFilter) => {
    setStatusFilter(statusFilter === filter ? 'all' : filter);
  };

  if (loading) {
    return <LoadingState message="Loading cluster details..." />;
  }

  // Defensive guard for the pending-PR pseudo-row case. A "discovered"
  // cluster whose registration PR hasn't merged yet will 404 here.
  // We can't reliably distinguish "404 because pending PR" from "404
  // because misspelled URL" without the pending-registrations list cached.
  // Show an empty state with a link back to /clusters — the operator gets
  // one click to the surface that DOES know about pending PRs.
  //
  // The branch is chosen by the STATUS CODE. It used to be chosen by reading
  // the server's sentence and looking for "not found" / "404" in it — see
  // errorStatus for why that had to go.
  if (error) {
    if (errorStatus === 404 && notManaged && name) {
      return (
        <>
          <EmptyState
            title={NOT_MANAGED_TITLE}
            description={notManagedDescription(name)}
            action={
              <div className="flex flex-wrap items-center justify-center gap-2">
                <RoleGuard roles={OPERATOR_AND_UP}>
                  <button
                    type="button"
                    data-testid="not-managed-adopt"
                    onClick={() => setNotManagedAdoptOpen(true)}
                    className="inline-flex items-center gap-2 rounded-md bg-teal-600 px-4 py-2 text-sm font-semibold text-white hover:bg-teal-700 dark:bg-teal-700 dark:hover:bg-teal-600"
                  >
                    Adopt
                  </button>
                </RoleGuard>
                <RoleGuard adminOnly>
                  <button
                    type="button"
                    data-testid="not-managed-takeover"
                    onClick={() => setTakeoverOpen(true)}
                    className="inline-flex items-center gap-2 rounded-md border border-[#5a9dd0] bg-[#f0f7ff] px-4 py-2 text-sm font-semibold text-[#0a3a5a] hover:bg-[#d6eeff] dark:border-gray-600 dark:bg-gray-700 dark:text-gray-300 dark:hover:bg-gray-600"
                  >
                    {TAKEOVER_LABEL}
                  </button>
                </RoleGuard>
                <button
                  type="button"
                  onClick={() => navigate('/clusters')}
                  className="inline-flex items-center gap-2 rounded-md px-4 py-2 text-sm font-medium text-[#0a3a5a] hover:bg-[#d6eeff] dark:text-gray-300 dark:hover:bg-gray-700"
                >
                  <ArrowLeft className="h-4 w-4" />
                  Back to Clusters
                </button>
              </div>
            }
          />
          <AdoptClustersDialog
            open={notManagedAdoptOpen}
            onClose={() => closeNotManagedDialog(() => setNotManagedAdoptOpen(false))}
            clusters={notManagedClusters}
            onSuccess={() => {
              reloadOnDialogCloseRef.current = true;
            }}
            onDiagnose={() => navigate('/clusters')}
          />
          <TakeoverDialog
            clusterName={name}
            open={takeoverOpen}
            onClose={() => closeNotManagedDialog(() => setTakeoverOpen(false))}
            onDone={() => {
              reloadOnDialogCloseRef.current = true;
            }}
          />
        </>
      );
    }
    if (errorStatus === 404) {
      return (
        <EmptyState
          title={`Cluster "${name}" not found`}
          description={
CLUSTER_NOT_FOUND_DESCRIPTION
          }
          action={
            <button
              type="button"
              onClick={() => navigate('/clusters')}
              className="inline-flex items-center gap-2 rounded-md bg-[#0a2a4a] px-4 py-2 text-sm font-semibold text-white hover:bg-[#0d3558] dark:bg-blue-700 dark:hover:bg-blue-600"
            >
              <ArrowLeft className="h-4 w-4" />
              Back to Clusters
            </button>
          }
        />
      );
    }
    return <ErrorState message={error} onRetry={fetchData} />;
  }

  if (!data) return null;

  // An add-on still rolling out has its own count. The server's five totals
  // leave it out, so count the rows here: the tile, the menu number and the
  // table all agree.
  const deployingCount = (data.addon_comparisons ?? []).filter((a) => a.status === 'deploying').length;
  const allCount =
    deployingCount +
    data.total_healthy +
    data.total_with_issues +
    data.total_missing_in_argocd +
    data.total_untracked_in_argocd +
    data.total_disabled_in_git;

  const statItems: Array<{
    key: StatusFilter;
    title: string;
    value: number;
    color: 'default' | 'success' | 'error' | 'warning';
    icon: React.ReactNode;
  }> = [
    {
      key: 'all',
      title: 'All Addons',
      value: allCount,
      color: 'default',
      icon: <List className="h-5 w-5" />,
    },
    {
      key: 'healthy',
      title: 'Healthy',
      value: data.total_healthy,
      color: 'success',
      icon: <CheckCircle className="h-5 w-5" />,
    },
    {
      key: 'with_issues',
      title: 'With Issues',
      value: data.total_with_issues,
      color: 'error',
      icon: <AlertTriangle className="h-5 w-5" />,
    },
    // Canonical vocabulary (V2-cleanup-61.2, D1+D2): "Missing from ArgoCD"
    // is the problem state (red); "Not managed" is the attention state.
    {
      key: 'missing_in_argocd',
      title: 'Missing from ArgoCD',
      value: data.total_missing_in_argocd,
      color: 'error',
      icon: <CloudOff className="h-5 w-5" />,
    },
    {
      key: 'untracked',
      title: 'Not managed',
      value: data.total_untracked_in_argocd,
      color: 'warning',
      icon: <Eye className="h-5 w-5" />,
    },
    {
      key: 'deploying',
      title: 'Deploying',
      value: deployingCount,
      color: 'default',
      icon: <Loader2 className="h-5 w-5" />,
    },
    {
      key: 'disabled_in_git',
      title: 'Not Enabled',
      value: data.total_disabled_in_git,
      color: 'default',
      icon: <Ban className="h-5 w-5" />,
    },
  ];

  const navSections = [
    {
      items: [
        { key: 'addons', label: 'Addons', badge: data ? allCount : undefined, icon: Package },
        { key: 'config', label: 'Config', icon: FileCode },
        { key: 'history', label: 'Changes', icon: Clock },
        { key: 'diagnostics', label: 'Diagnostics', icon: Activity },
        { key: 'settings', label: 'Settings', icon: Settings },
      ],
    },
    {
      items: [
        { key: 'remove', label: 'Remove Cluster', destructive: true },
      ],
    },
  ];

  // Manage-Addons list state (V2-cleanup-81.1) — computed once here so both
  // the "Add addon" button in the Addons section header and the
  // enabled-list body below can share it without duplicating the logic.
  // Visible-row source: only catalog rows (git_configured=true) — junk
  // (untracked/sharko_system) was filtered out at toggle-map seeding time.
  const allCatalogNames = Object.keys(addonToggles).sort();
  // noCatalog (V3-BUG-2 fix): true ONLY when the REAL catalog — fetched eagerly
  // on mount — is genuinely empty. Before this fix, `noCatalog` keyed off
  // `allCatalogNames` (seeded from per-cluster enabled addons), which was empty
  // for a 0-addon cluster even when the catalog had addons available. That hid
  // the "Add addon" button whose click fetches the catalog (catch-22).
  // Now: the catalog is the authoritative source. If the catalog fetch hasn't
  // completed yet, fall back to the old logic (show button if cluster has addons)
  // to avoid breaking existing behavior — but once the catalog loads, key off
  // the real catalog count regardless of per-cluster enabled state.
  const noCatalog = catalogFetched && !pickerCatalogLoading
    ? pickerCatalogNames.length === 0
    : allCatalogNames.length === 0 && pickerCatalogNames.length === 0;
  // V3-AM1: The top manage strip now shows ONLY pending changes
  // (staged enables + staged removes), not all enabled addons.
  // A pending-enable = addon wasn't originally enabled but is now toggled true.
  // A pending-remove = addon was originally enabled but is now toggled false.
  const pendingEnableRows = allCatalogNames.filter(
    (n) => !originalToggles[n] && addonToggles[n],
  );
  const pendingRemoveRows = allCatalogNames.filter(
    (n) => originalToggles[n] && !addonToggles[n],
  );
  // Rows to show in the top strip: only addons with pending deltas.
  const visibleRows = Array.from(
    new Set([...pendingEnableRows, ...pendingRemoveRows]),
  ).sort();
  // The picker must not show addons that are already enabled OR staged for
  // enable (i.e. addonToggles[n] === true).
  const pickerEnabledNames = new Set(
    Object.entries(addonToggles)
      .filter(([, v]) => v)
      .map(([k]) => k),
  );
  // Connectivity-check system row visibility.
  // Values: 'verified_check' | 'check_pending' | 'check_failed'
  const connStatus = data?.cluster?.connectivity_status ?? '';
  const showCheckRow =
    connStatus === 'verified_check' ||
    connStatus === 'check_pending' ||
    connStatus === 'check_failed';
  // W8 (V3 RW1.4): The connectivity check surfaces two ways — the admin
  // manage-list synthetic row (gated on connectivity_status above) AND a
  // comparison-table row (an addon_comparisons entry with status
  // 'sharko_system'). The explaining InfoBanner should appear whenever EITHER
  // is present, so the "what is this?" copy lives in exactly one place no
  // matter which representation is on screen.
  const hasSystemCheckAddon =
    data?.addon_comparisons?.some((a) => a.status === 'sharko_system') ?? false;
  const showConnectivityCheckBanner = showCheckRow || hasSystemCheckAddon;
  // A failed EKS token renewal while ArgoCD still says "Successful" (ep4
  // round S, S2): the old token still works, so ArgoCD's connection has NOT
  // failed and the addon health below is live. This gets its own amber
  // banner, and the red "unreachable" banners — with their "may be stale"
  // line — stay off until ArgoCD itself reports a failure.
  const tokenRenewalProblem =
    data?.argocd_connection_status === 'Successful' ? (data?.token_renewal_problem ?? '') : '';

  return (
    <div className="space-y-6">
      {/* Back button */}
      <button
        type="button"
        onClick={() => navigate('/clusters')}
        className="inline-flex items-center gap-1.5 text-sm font-medium text-teal-600 hover:text-teal-800 dark:text-teal-400 dark:hover:text-teal-300"
      >
        <ArrowLeft className="h-4 w-4" />
        Back to Clusters Overview
      </button>

      {/* Heading + actions. Cluster name, type, version, and connection
        * status live in the vitals ribbon below (V2-cleanup-78.1) so they
        * appear once, consistently, on every section instead of duplicated
        * here and again in the old Overview stat cards. */}
      <div className="flex items-start justify-between">
        <div>
          {/* The generic "Kubernetes cluster managed by ArgoCD" sentence
            * that used to sit here was removed (UI copy pass) — the
            * cluster name, status strip, and table below already show the
            * page's purpose. */}
          {/* The old "Last sync check" line that used to live here was a
            * duplicate of the "Managed cluster secret" panel's own Last sync
            * row below (walk day 4 locks, S1 ride-along) — removed rather
            * than kept in sync in two places. */}
          {/* Migrate nudge (V2-cleanup-89.6) — this cluster was registered
            * via the "Paste a kubeconfig" path, whose availability an admin
            * can now turn off install-wide. A light nudge toward the
            * GitOps-clean alternative; not a warning or a blocker. */}
          {data?.cluster?.creds_source === 'inline-kubeconfig' && (
            <p className="mt-1 text-sm text-[#5a8aaa] dark:text-gray-500" data-testid="inline-creds-note">
              {INLINE_CREDS_NOTE}{' '}
              <a
                href={INLINE_MIGRATE_DOCS_URL}
                target="_blank"
                rel="noopener noreferrer"
                className="underline hover:text-teal-600"
              >
                {INLINE_MIGRATE_LINK_TEXT}
              </a>
            </p>
          )}
          {/* HD1 (V3) removed the bare refresh button, betting the 30s
            * auto-poll + Sync-now's refetch were enough — the walk found
            * that wasn't true: sometimes you want to check right now
            * without waiting. S2 (walk day 5) brings back a plain manual
            * refresh here, open to every role since it only reads data.
            * G4 (V3): Sync-related controls moved to dedicated GitOps area below. */}
        </div>
        <div className="flex items-center gap-3">
          <button
            type="button"
            onClick={handleRefresh}
            disabled={isRefreshing}
            title="Check Git and ArgoCD again now"
            data-testid="page-refresh"
            className="inline-flex items-center gap-1.5 rounded-lg border border-[#5a9dd0] bg-[#f0f7ff] px-3 py-1.5 text-xs font-medium text-[#0a3a5a] hover:bg-[#d6eeff] disabled:cursor-not-allowed disabled:opacity-50 dark:border-gray-600 dark:bg-gray-700 dark:text-gray-300 dark:hover:bg-gray-600"
          >
            {isRefreshing ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}
            Refresh page
          </button>
          <RoleGuard roles={['admin', 'operator']}>
            {/* Test connection — light button */}
            <button
              onClick={handleTestConnection}
              title={SHARKO_CONN_TOOLTIP}
              className="inline-flex items-center gap-1.5 rounded-lg border border-[#5a9dd0] bg-[#f0f7ff] px-3 py-1.5 text-xs font-medium text-[#0a3a5a] hover:bg-[#d6eeff] dark:border-gray-600 dark:bg-gray-700 dark:text-gray-300 dark:hover:bg-gray-600"
            >
              <Wifi className="h-3.5 w-3.5" />
              {TEST_CONNECTION_LABEL}
            </button>
            <InfoHint text={TEST_CONNECTION_HINT} label="What does Test connection do?" />
          </RoleGuard>
          {/* Brownfield takeover (v4 Wave 2, Epic 6). Admin-only, because
            * both of these change who owns a live cluster connection. Both
            * open on a read — nothing happens until the dialog's own
            * confirm.
            *
            * "Take ownership" is hidden once the cluster's live ArgoCD
            * Secret already carries the app.kubernetes.io/managed-by=sharko
            * label (walk day 4 locks, S2) — the server's own preflight would
            * just report "nothing to do" for a cluster like that, so the UI
            * does not offer a no-op action. The server side of that
            * preflight is unchanged: it stays a safe, idempotent green
            * check for anyone who reaches it another way (the API, or a
            * stale bookmark). */}
          <RoleGuard
            roles={['admin']}
            fallback={
              <span data-testid="takeover-admin-only" className="text-xs text-[#3a6a8a] dark:text-gray-400">
                {data?.cluster?.already_managed_by_sharko ? ADMIN_ONLY_LABELS_HINT : ADMIN_ONLY_OWNERSHIP_HINT}
              </span>
            }
          >
            {!data?.cluster?.already_managed_by_sharko && (
              <>
                <button
                  type="button"
                  onClick={() => setTakeoverOpen(true)}
                  title={TAKEOVER_HINT}
                  data-testid="open-takeover"
                  className="inline-flex items-center gap-1.5 rounded-lg border border-[#5a9dd0] bg-[#f0f7ff] px-3 py-1.5 text-xs font-medium text-[#0a3a5a] hover:bg-[#d6eeff] dark:border-gray-600 dark:bg-gray-700 dark:text-gray-300 dark:hover:bg-gray-600"
                >
                  <Shield className="h-3.5 w-3.5" />
                  {TAKEOVER_LABEL}
                </button>
                <InfoHint text={TAKEOVER_HINT} label="What does taking ownership of a cluster do?" />
              </>
            )}
            {/* Only for a cluster that came in through adopt or take over:
              * those carry the previous owner's labels. A cluster Sharko
              * registered itself has none, so the button would only open a
              * dialog that says there is nothing to remove. */}
            {(data?.cluster?.adopted === true || data?.cluster?.taken_over === true) && (
              <>
                <button
                  type="button"
                  onClick={() => setDropLabelsOpen(true)}
                  title={DROP_LABELS_HINT}
                  data-testid="open-drop-labels"
                  className="inline-flex items-center gap-1.5 rounded-lg border border-[#5a9dd0] bg-[#f0f7ff] px-3 py-1.5 text-xs font-medium text-[#0a3a5a] hover:bg-[#d6eeff] dark:border-gray-600 dark:bg-gray-700 dark:text-gray-300 dark:hover:bg-gray-600"
                >
                  <Tag className="h-3.5 w-3.5" />
                  {DROP_LABELS_LABEL}
                </button>
                <InfoHint text={DROP_LABELS_HINT} label="What does removing the old labels do?" />
              </>
            )}
          </RoleGuard>
        </div>
      </div>

      {name && (
        <>
          <TakeoverDialog
            clusterName={name}
            open={takeoverOpen}
            onClose={() => setTakeoverOpen(false)}
            onDone={() => setConfigFetched(false)}
          />
          <DropLegacyLabelsDialog
            clusterName={name}
            open={dropLabelsOpen}
            onClose={() => setDropLabelsOpen(false)}
            onDone={() => setConfigFetched(false)}
          />
          <AdoptClustersDialog
            open={finishAdoptOpen}
            onClose={() => closeNotManagedDialog(() => setFinishAdoptOpen(false))}
            clusters={finishAdoptClusters}
            onSuccess={() => {
              reloadOnDialogCloseRef.current = true;
            }}
            onDiagnose={() => {
              setFinishAdoptOpen(false);
              setActiveSection('diagnostics');
            }}
          />
        </>
      )}

      <ConfirmationModal
        open={removeModalOpen}
        onClose={() => {
          setRemoveModalOpen(false);
          setRemovePreview(null);
          setRemovePreviewError(null);
          setKeepArgoConnection(false);
        }}
        onConfirm={handleRemoveCluster}
        title={`Remove cluster "${name}"?`}
        description="This opens a pull request that removes the cluster from your GitOps repo. Nothing changes until you merge it."
        confirmText="Remove"
        destructive
        loading={removing}
        confirmDisabled={!consequencesReady}
        extraContent={
          <div className="space-y-3">
            {/* Story 6.5 — the consequences come FIRST, before the preview
              * button and before the confirm. Nothing has been deleted at
              * this point and nothing will be until the confirm below.
              * onReadyChange gates the confirm button itself (see
              * confirmDisabled above) — no removing a cluster before this
              * panel has actually shown what removing it does. */}
            {name && (
              <UnregisterConsequencesPanel
                clusterName={name}
                open={removeModalOpen}
                keepConnection={keepArgoConnection}
                onReadyChange={setConsequencesReady}
              />
            )}
            <label className="flex items-start gap-2 text-sm text-[#0a3a5a] dark:text-gray-300">
              <input
                type="checkbox"
                data-testid="keep-argo-connection"
                className="mt-0.5"
                checked={keepArgoConnection}
                onChange={(e) => {
                  setKeepArgoConnection(e.target.checked)
                  setRemovePreview(null)
                }}
              />
              <span>
                <span className="font-medium">{KEEP_ARGO_CONNECTION_LABEL}</span>
                <span className="block text-xs text-[#3a6a8a] dark:text-gray-400">{KEEP_ARGO_CONNECTION_HELP}</span>
              </span>
            </label>
            {!removePreview && !removePreviewLoading && (
              <button
                type="button"
                onClick={handlePreviewRemoveCluster}
                className="inline-flex items-center gap-2 rounded-md border border-[#5a9dd0] bg-[#f0f7ff] px-3 py-1.5 text-sm font-medium text-[#0a3a5a] hover:bg-[#d6eeff] dark:border-gray-600 dark:bg-gray-800 dark:text-gray-300 dark:hover:bg-gray-700"
              >
                <Eye className="h-4 w-4" />
                Preview changes
              </button>
            )}
            {removePreviewLoading && (
              <div
                role="status"
                className="flex items-center gap-2 rounded-md ring-2 ring-[#6aade0] bg-[#f0f7ff] p-3 text-sm text-[#0a3a5a] dark:ring-gray-700 dark:bg-gray-900 dark:text-gray-300"
              >
                <Loader2 className="h-4 w-4 shrink-0 animate-spin" aria-hidden="true" />
                <span>Generating preview...</span>
              </div>
            )}
            {removePreview && <DryRunPreview result={removePreview} />}
            {removePreviewError && (
              <div
                role="alert"
                className="flex items-start gap-2 rounded-md border border-red-300 bg-red-50 p-3 text-sm text-red-900 dark:border-red-700 dark:bg-red-950/40 dark:text-red-200"
              >
                <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
                <p>{removePreviewError}</p>
              </div>
            )}
            <AutoMergeNote className="text-sm" />
          </div>
        }
      />
      <TestConnectionModal
        clusterName={name ?? ''}
        open={testOpen}
        onClose={() => setTestOpen(false)}
        onSuggestionSelect={handleSelectSuggestion}
        onResult={(r) => setTestResult(r)}
      />
      {removeError && (
        <p className="text-sm text-red-600 dark:text-red-400">{removeError}</p>
      )}

      {/* Vitals ribbon — persistent across every section (V2-cleanup-78.1).
        * Opening a cluster now leads with its addons, so the identity +
        * connection info that used to live in the Overview tab's stat cards
        * is condensed into a slim strip that stays visible no matter which
        * tab is active. */}
      <div className="flex flex-wrap items-center gap-x-5 gap-y-2 rounded-lg ring-2 ring-[#6aade0] bg-[#f0f7ff] px-4 py-2.5 dark:ring-gray-700 dark:bg-gray-800">
        <div className="flex items-center gap-2">
          <h2 className="text-sm font-semibold text-[#0a2a4a] dark:text-gray-100">{data.cluster.name}</h2>
        </div>
        {data.cluster.server_version && (
          <div className="flex items-center gap-1.5 text-xs text-[#2a5a7a] dark:text-gray-400">
            <Tag className="h-3.5 w-3.5 text-teal-500" />
            <span className="text-[10px] uppercase tracking-wide text-[#5a8aaa] dark:text-gray-500">Cluster Version</span>
            <span className="font-mono font-medium text-[#0a2a4a] dark:text-gray-200">{data.cluster.server_version}</span>
          </div>
        )}
        <div className="flex items-center gap-2">
          {/* Status badge is suppressed in the "not connected yet" state —
            * same reason as the type badge above (V2-cleanup-85.1). */}
          {!notConnected && <StatusBadge status={computedStatus} size="sm" lastTestAt={data.cluster.last_test_at} />}
          <ConnectivityBadge
            connectivityStatus={data.cluster.connectivity_status}
            connectivityDetail={data.cluster.connectivity_detail}
            sharkoStatus={data.cluster.sharko_status}
            lastTestAt={data.cluster.last_test_at}
            testFailing={data.cluster.test_failing}
            testErrorCode={data.cluster.test_error_code}
          />
        </div>
      </div>

      {tokenRenewalProblem && (
        <div
          className="flex items-start gap-3 rounded-xl border-2 border-amber-300 bg-amber-50 px-5 py-4 dark:border-amber-700 dark:bg-amber-900/20"
          role="status"
          data-testid="token-renewal-banner"
        >
          <AlertTriangle className="h-5 w-5 shrink-0 mt-0.5 text-amber-600 dark:text-amber-400" />
          <div>
            <p className="text-sm font-semibold text-amber-800 dark:text-amber-300">{TOKEN_RENEWAL_BANNER_TITLE}</p>
            <p className="mt-0.5 text-sm text-amber-700 dark:text-amber-400">{tokenRenewalProblem}</p>
          </div>
        </div>
      )}

      {data.cluster.adopt_unfinished === true && (
        <div
          className="flex flex-wrap items-start justify-between gap-3 rounded-xl border-2 border-amber-300 bg-amber-50 px-5 py-4 dark:border-amber-700 dark:bg-amber-900/20"
          role="status"
          data-testid="adopt-unfinished-banner"
        >
          <div className="flex items-start gap-3">
            <AlertTriangle className="h-5 w-5 shrink-0 mt-0.5 text-amber-600 dark:text-amber-400" />
            <div>
              <p className="text-sm font-semibold text-amber-800 dark:text-amber-300">{ADOPT_UNFINISHED_TITLE}</p>
              <p className="mt-0.5 text-sm text-amber-700 dark:text-amber-400">{ADOPT_UNFINISHED_TEXT}</p>
            </div>
          </div>
          <RoleGuard roles={OPERATOR_AND_UP}>
            <button
              type="button"
              data-testid="finish-adopt"
              onClick={() => setFinishAdoptOpen(true)}
              className="inline-flex shrink-0 items-center gap-2 rounded-md bg-teal-600 px-4 py-2 text-sm font-semibold text-white hover:bg-teal-700 dark:bg-teal-700 dark:hover:bg-teal-600"
            >
              {ADOPT_FINISH_LABEL}
            </button>
          </RoleGuard>
        </div>
      )}

      {data.cluster.takeover_unfinished === true && (
        <div
          className="flex flex-wrap items-start justify-between gap-3 rounded-xl border-2 border-amber-300 bg-amber-50 px-5 py-4 dark:border-amber-700 dark:bg-amber-900/20"
          role="status"
          data-testid="takeover-unfinished-banner"
        >
          <div className="flex items-start gap-3">
            <AlertTriangle className="h-5 w-5 shrink-0 mt-0.5 text-amber-600 dark:text-amber-400" />
            <div>
              <p className="text-sm font-semibold text-amber-800 dark:text-amber-300">{TAKEOVER_UNFINISHED_TITLE}</p>
              <p className="mt-0.5 text-sm text-amber-700 dark:text-amber-400">{TAKEOVER_UNFINISHED_TEXT}</p>
            </div>
          </div>
          {/* Admin only, like the take over button itself. */}
          <RoleGuard roles={['admin']}>
            <button
              type="button"
              data-testid="finish-takeover"
              onClick={() => setTakeoverOpen(true)}
              className="inline-flex shrink-0 items-center gap-2 rounded-md bg-teal-600 px-4 py-2 text-sm font-semibold text-white hover:bg-teal-700 dark:bg-teal-700 dark:hover:bg-teal-600"
            >
              {TAKEOVER_FINISH_LABEL}
            </button>
          </RoleGuard>
        </div>
      )}

      {data.cluster.connection_not_owned === true && (
        <div
          className="flex flex-wrap items-start justify-between gap-3 rounded-xl border-2 border-amber-300 bg-amber-50 px-5 py-4 dark:border-amber-700 dark:bg-amber-900/20"
          role="status"
          data-testid="connection-not-owned-banner"
        >
          <div className="flex items-start gap-3">
            <AlertTriangle className="h-5 w-5 shrink-0 mt-0.5 text-amber-600 dark:text-amber-400" />
            <div>
              <p className="text-sm font-semibold text-amber-800 dark:text-amber-300">{CONNECTION_NOT_OWNED_TITLE}</p>
              <p className="mt-0.5 text-sm text-amber-700 dark:text-amber-400">{CONNECTION_NOT_OWNED_TEXT}</p>
            </div>
          </div>
          {/* Admin only, like removing a cluster. It opens the remove
            * dialog with "keep the connection" already ticked; nothing
            * happens until that dialog's own confirm. */}
          <RoleGuard roles={['admin']}>
            <button
              type="button"
              data-testid="remove-keep-connection"
              onClick={() => {
                setRemoveError(null);
                setKeepArgoConnection(true);
                setRemoveModalOpen(true);
              }}
              className="inline-flex shrink-0 items-center gap-2 rounded-md bg-teal-600 px-4 py-2 text-sm font-semibold text-white hover:bg-teal-700 dark:bg-teal-700 dark:hover:bg-teal-600"
            >
              {CONNECTION_NOT_OWNED_ACTION_LABEL}
            </button>
          </RoleGuard>
        </div>
      )}

      {/* Connection health banners — relocated from the old Overview tab so
        * a stale-data warning stays visible on every section, especially the
        * new default (Addons). The redundant green "Cluster connected"
        * banner was dropped here since the ribbon above already shows
        * connection status at a glance. */}
      {computedStatus === 'unreachable' && !tokenRenewalProblem && (() => {
        const hasArgoCDError = data.argocd_connection_status && data.argocd_connection_status !== 'Successful';
        if (hasArgoCDError) {
          // Consolidated banner: ArgoCD error IS the root cause
          return (
            <div className="flex items-start justify-between gap-3 rounded-xl border-2 border-red-300 bg-red-50 px-5 py-4 dark:border-red-700 dark:bg-red-900/20">
              <div className="flex items-start gap-3 text-red-700 dark:text-red-400">
                <WifiOff className="h-5 w-5 shrink-0 mt-0.5" />
                <div>
                  <span className="text-sm font-semibold">Cluster Unreachable — ArgoCD Connection Failed</span>
                  {data.argocd_connection_message && (
                    <p className="mt-0.5 text-sm text-red-600 dark:text-red-400">{data.argocd_connection_message}</p>
                  )}
                  <p className="mt-1 text-sm text-red-600 dark:text-red-400">Addon health data below reflects the last known state and may be stale.</p>
                </div>
              </div>
              {/* Ask AI — hidden unless an AI provider is configured (opt-in, V2-cleanup-55.4) */}
              {aiEnabled && (
                <button
                  onClick={() => window.dispatchEvent(new CustomEvent('open-assistant', { detail: { message: `ArgoCD cannot connect to cluster ${name}. Error: ${data.argocd_connection_message}. What could cause this and how do I fix it?`, nonce: crypto.randomUUID() } }))}
                  className="flex shrink-0 items-center gap-1.5 rounded-lg border border-red-200 bg-[#f0f7ff] px-3 py-1.5 text-xs text-red-700 hover:bg-red-50 dark:border-red-800 dark:bg-gray-800 dark:text-red-400"
                >
                  <MessageSquare className="h-3.5 w-3.5" />
                  Ask AI
                </button>
              )}
            </div>
          );
        }
        // Generic unreachable banner (no ArgoCD-specific error)
        return (
          <div className="flex items-center justify-between rounded-xl border-2 border-red-300 bg-red-50 px-5 py-3 dark:border-red-700 dark:bg-red-900/20">
            <div className="flex items-center gap-2 text-red-700 dark:text-red-400">
              <WifiOff className="h-5 w-5 shrink-0" />
              <div>
                <span className="text-sm font-semibold">Cluster unreachable</span>
                {data.cluster_connection_state && (
                  <span className="ml-2 text-sm text-red-600 dark:text-red-400">({data.cluster_connection_state})</span>
                )}
                <p className="text-sm text-red-600 dark:text-red-400">Addon health data below reflects the last known state and may be stale.</p>
              </div>
            </div>
            {/* Ask AI — hidden unless an AI provider is configured (opt-in, V2-cleanup-55.4) */}
            {aiEnabled && (
              <button
                onClick={() => window.dispatchEvent(new CustomEvent('open-assistant', { detail: { message: `Cluster ${name} is unreachable (${data.cluster_connection_state}). What could be wrong and how can I fix it?`, nonce: crypto.randomUUID() } }))}
                className="flex shrink-0 items-center gap-1.5 rounded-lg border border-red-200 bg-[#f0f7ff] px-3 py-1.5 text-xs text-red-700 hover:bg-red-50 dark:border-red-800 dark:bg-gray-800 dark:text-red-400"
              >
                <MessageSquare className="h-3.5 w-3.5" />
                Ask AI
              </button>
            )}
          </div>
        );
      })()}

      {/* ArgoCD connection banner — distinguishes the states so a cluster
        * Sharko hasn't yet probed isn't mis-labelled as "Connection Failed":
        *
        *   - not connected at all (see `notConnected` above) → single
        *     "Not connected yet" banner (V2-cleanup-85.1); this also
        *     replaces the old "Status unknown" copy for this case, since
        *     the type + status badges are hidden here too and this banner
        *     is now the one place that says so.
        *   - argocd_connection_status missing / "Unknown", but the cluster
        *     otherwise has a server URL → neutral "ArgoCD status unknown"
        *     banner (rare: e.g. server URL known from Git but ArgoCD hasn't
        *     reported back yet)
        *   - argocd_connection_status === "Successful"    → no banner (happy path)
        *   - anything else                                 → red "Connection Failed" banner
        *
        * The !== 'unreachable' guard prevents double-rendering when
        * the consolidated "Cluster Unreachable" banner is already
        * shown.
        */}
      {(() => {
        if (computedStatus === 'unreachable') return null;
        if (notConnected) {
          return (
            <div className="flex items-start gap-3 rounded-xl ring-2 ring-[#6aade0] bg-[#f0f7ff] px-5 py-3 dark:ring-gray-700 dark:bg-gray-800">
              <AlertTriangle className="h-5 w-5 shrink-0 text-[#3a6a8a] dark:text-gray-300 mt-0.5" />
              <div>
                <p className="text-sm font-semibold text-[#0a2a4a] dark:text-gray-100">Not connected yet</p>
                <p className="mt-0.5 text-sm text-[#3a6a8a] dark:text-gray-400">Sharko hasn't reached this cluster through ArgoCD. Once it connects, its type, status and health will appear here.</p>
              </div>
            </div>
          );
        }
        const argoStatus = data.argocd_connection_status;
        if (!argoStatus) return null;
        if (argoStatus === 'Successful') return null;
        const lowered = argoStatus.toLowerCase();
        // "Unknown" is not a failure — it's the absence of an
        // observation. Render a neutral banner instead of the red
        // Connection Failed copy.
        //
        // Title + body name ArgoCD specifically (walk day 4 / S4): this
        // banner is ArgoCD's OWN connection report, a different signal from
        // Sharko's own connectivity test (the StatusBadge in the vitals
        // ribbon above, and the ConnectivityBadge next to it). Before this
        // fix the generic "Status unknown" title could sit right below a
        // StatusBadge reading "Connected" — Sharko's persisted test result —
        // which read as a contradiction when it was really just two
        // different questions with two different answers.
        if (lowered === 'unknown' || lowered === '') {
          return (
            <div className="flex items-start gap-3 rounded-xl ring-2 ring-[#6aade0] bg-[#f0f7ff] px-5 py-3 dark:ring-gray-700 dark:bg-gray-800">
              <AlertTriangle className="h-5 w-5 shrink-0 text-[#3a6a8a] dark:text-gray-300 mt-0.5" />
              <div>
                <p className="text-sm font-semibold text-[#0a2a4a] dark:text-gray-100">ArgoCD status unknown</p>
                <p className="mt-0.5 text-sm text-[#3a6a8a] dark:text-gray-400">ArgoCD hasn't reported a connection status for this cluster — a separate thing from Sharko's own connectivity test above.</p>
              </div>
            </div>
          );
        }
        return (
          <div className="flex items-start justify-between gap-3 rounded-xl ring-2 ring-red-300 bg-red-50 px-5 py-4 dark:ring-red-700 dark:bg-red-950/30">
            <div className="flex items-start gap-3">
              <AlertTriangle className="h-5 w-5 shrink-0 text-red-600 dark:text-red-400 mt-0.5" />
              <div>
                <p className="text-sm font-semibold text-red-700 dark:text-red-400">ArgoCD Connection Failed</p>
                {data.argocd_connection_message && (
                  <p className="mt-0.5 text-sm text-red-600 dark:text-red-400">{data.argocd_connection_message}</p>
                )}
              </div>
            </div>
            {/* Ask AI — hidden unless an AI provider is configured (opt-in, V2-cleanup-55.4) */}
            {aiEnabled && (
              <button
                onClick={() => window.dispatchEvent(new CustomEvent('open-assistant', { detail: { message: `ArgoCD cannot connect to cluster ${name}. Error: ${data.argocd_connection_message}. What could cause this and how do I fix it?`, nonce: crypto.randomUUID() } }))}
                className="flex shrink-0 items-center gap-1.5 rounded-lg border border-red-200 bg-[#f0f7ff] px-3 py-1.5 text-xs text-red-700 hover:bg-red-50 dark:border-red-800 dark:bg-gray-800 dark:text-red-400"
              >
                <MessageSquare className="h-3.5 w-3.5" />
                Ask AI
              </button>
            )}
          </div>
        );
      })()}

      {/* Managed cluster secret panel (walk day 4 locks, S1) — rebuilt from
        * the old "Cluster secret sync" / GitOps Sync Area (V3 G4 + GF5). The
        * title now names the real ArgoCD Secret this page is about, the same
        * way ArgoCD names an app's real resource instead of a generic label.
        * Toolbar uses ArgoCD's own vocabulary — Refresh / Sync / Diff — and
        * nothing else; those names are locked, do not invent alternates. */}
      {(() => {
        const lastRec = data?.cluster?.last_reconcile;
        const drift = lastRec?.label_drift;
        const added = drift?.added ?? [];
        const removed = drift?.removed ?? [];
        const changed = drift?.changed ?? [];
        const diffCount = added.length + removed.length + changed.length;
        const hasDrift = diffCount > 0;

        let syncStatusLabel = 'Not synced yet';
        let syncState: 'synced' | 'out_of_sync' | 'failed' | 'reconciling' | 'unknown' = 'unknown';
        if (syncingNow) {
          syncStatusLabel = 'Syncing';
          syncState = 'reconciling';
        } else if (lastRec?.outcome === 'succeeded') {
          syncStatusLabel = hasDrift ? `Out of sync — ${diffCount} addon difference${diffCount === 1 ? '' : 's'}` : 'Synced';
          syncState = hasDrift ? 'out_of_sync' : 'synced';
        } else if (lastRec?.outcome === 'failed') {
          syncStatusLabel = 'Sync failed';
          syncState = 'failed';
        } else if (lastRec?.outcome === 'skipped') {
          // A skipped check compared nothing and wrote nothing (for example
          // Sharko could not read this cluster's addon file in Git), so it is
          // never "Synced". Neutral, not green: nothing is known to be wrong
          // and nothing is known to be right.
          syncStatusLabel = SYNC_SKIPPED_LABEL;
          syncState = 'unknown';
        }
        // LO-41: green only while the check is fresh; an older "Synced" is
        // drawn neutral because the labels may have changed since.
        const checkFresh = isSyncCheckFresh(lastRec?.time);
        const { bgClass, textClass } = getSyncStatusStyle(
          syncState === 'synced' && !checkFresh ? 'unknown' : syncState,
        );

        return (
          <div className="space-y-3 rounded-lg ring-2 ring-[#6aade0] bg-[#f0f7ff] px-5 py-4 dark:ring-gray-700 dark:bg-gray-800">
            <div className="flex items-start gap-1.5">
              <div>
                <h3 className="text-base font-semibold text-[#0a2a4a] dark:text-gray-100">
                  ArgoCD cluster connection
                  {data?.cluster?.managed_secret_name && (
                    <span className="font-normal text-[#5a8aaa] dark:text-gray-500"> — {data.cluster.managed_secret_name}</span>
                  )}
                </h3>
                <p className="mt-0.5 text-sm text-[#3a6a8a] dark:text-gray-400">
                  Shows connection health and whether this cluster&rsquo;s addon selection matches Git.
                </p>
              </div>
              <InfoHint
                text="ArgoCD stores this connection as a Kubernetes Secret. Its addon labels are read by the ApplicationSet cluster generator — that's what installs and removes addons on this cluster."
                label="How does this connection work?"
              />
            </div>

            {/* Toolbar — left-aligned, ArgoCD vocabulary only (locked): Refresh, Sync, Diff. */}
            <div className="flex items-center gap-2">
              <RoleGuard roles={['admin', 'operator']}>
                <button
                  onClick={handleSyncNow}
                  disabled={syncingNow}
                  data-testid="secret-sync-refresh"
                  className="inline-flex items-center gap-1.5 rounded-lg border border-[#5a9dd0] bg-[#f0f7ff] px-3 py-1.5 text-xs font-medium text-[#0a3a5a] hover:bg-[#d6eeff] disabled:cursor-not-allowed disabled:opacity-50 dark:border-gray-600 dark:bg-gray-700 dark:text-gray-300 dark:hover:bg-gray-600"
                >
                  {syncingNow ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}
                  Refresh
                </button>
                <InfoHint
                  text="Checks this cluster's ArgoCD secret against Git right now, instead of waiting for the reconciler's regular check."
                  label="What does Refresh do?"
                />
              </RoleGuard>
              <RoleGuard roles={['admin', 'operator']}>
                <button
                  onClick={() => setResyncModalOpen(true)}
                  disabled={!hasDrift}
                  data-testid="secret-sync-sync"
                  className="inline-flex items-center gap-1.5 rounded-lg border border-[#5a9dd0] bg-[#f0f7ff] px-3 py-1.5 text-xs font-medium text-[#0a3a5a] hover:bg-[#d6eeff] disabled:cursor-not-allowed disabled:opacity-50 dark:border-gray-600 dark:bg-gray-700 dark:text-gray-300 dark:hover:bg-gray-600"
                >
                  <RotateCcw className="h-3.5 w-3.5" />
                  {/* HL-1 (honest labels): this action re-applies only
                      Sharko's own addon label keys — it does not rebuild
                      config, server or name — so it is not called "Sync"
                      anymore. Round 3 ruling (2026-08-16) renamed it again,
                      from "Re-apply addon labels" to "Sync addon labels".
                      testid stays secret-sync-sync on purpose. */}
                  Sync addon labels
                </button>
                <InfoHint
                  // B13 item 9: the nothing-to-do sentence is SHARED with the
                  // Cluster connections list, which offers the same button in
                  // the same situation. It used to say "this secret already
                  // matches git" here and something else there.
                  //
                  // BOTH halves are shared now. The drift half used to read
                  // "Applies git's addon labels to this cluster's secret now."
                  // here while the connections list said the same thing in
                  // different words — see SYNC_ADDON_LABELS_HINT.
                  text={hasDrift ? SYNC_ADDON_LABELS_HINT : SYNC_ADDON_LABELS_NOTHING_TO_APPLY}
                  label="What does Sync addon labels do?"
                />
              </RoleGuard>
              <button
                onClick={() => {
                  // Opening the Diff checks again right now, so it never
                  // shows an old answer as if it were today's. A viewer may
                  // not start a check; their Diff says when the last one ran.
                  if (!diffOpen && authRole !== null && OPERATOR_AND_UP.includes(authRole) && !syncingNow) {
                    void handleSyncNow();
                  }
                  setDiffOpen((open) => !open);
                }}
                data-testid="secret-sync-diff"
                className="inline-flex items-center gap-1.5 rounded-lg border border-[#5a9dd0] bg-[#f0f7ff] px-3 py-1.5 text-xs font-medium text-[#0a3a5a] hover:bg-[#d6eeff] dark:border-gray-600 dark:bg-gray-700 dark:text-gray-300 dark:hover:bg-gray-600"
              >
                <Eye className="h-3.5 w-3.5" />
                Diff
              </button>
            </div>

            {/* Status row — Add-on choice, Last sync, Connection (ArgoCD's own report). */}
            <div className="flex flex-wrap items-center gap-x-5 gap-y-1.5 text-xs text-[#3a6a8a] dark:text-gray-400">
              <div className="flex items-center gap-1.5">
                <span className="text-[10px] uppercase tracking-wide text-[#5a8aaa] dark:text-gray-500" data-testid="addon-choice-label">{ADDON_CHOICE_LABEL}</span>
                <span data-testid="addon-choice-pill" className={`inline-flex items-center rounded-full px-2 py-0.5 font-medium ${bgClass} ${textClass}`}>
                  {syncStatusLabel}
                </span>
                {lastRec && (
                  <span data-testid="sync-as-of-note" className="text-[11px] text-[#5a8aaa] dark:text-gray-500">
                    {syncAsOfNote(relativeTime(lastRec.time))}
                  </span>
                )}
              </div>
              <div className="flex items-center gap-1.5">
                <span className="text-[10px] uppercase tracking-wide text-[#5a8aaa] dark:text-gray-500">{DRIFT_LAST_CHECK_LABEL}</span>
                {lastRec ? (
                  <span data-testid="last-checked-value" title={new Date(lastRec.time).toLocaleString()}>
                    {relativeTime(lastRec.time)}
                    {lastRec.outcome === 'failed'
                      ? ` — ${lastRec.message || 'failed'}`
                      : lastRec.outcome === 'skipped'
                        // The reason is the server's own sentence, shown as
                        // sent. A skipped check is never "OK".
                        ? ` — ${lastRec.message || LAST_CHECK_SKIPPED_NO_REASON}`
                        : ' — OK'}
                  </span>
                ) : (
                  <span>Not checked yet</span>
                )}
              </div>
              {/* Suppressed in the "not connected yet" case (V2-cleanup-85.1
                * convention, walk day 4 / S1) — that single collapsed banner
                * is already the one place that says Sharko has no ArgoCD
                * signal at all for this cluster; repeating "Unknown" here
                * would just be the same fact stated a second time. */}
              {!notConnected && (
                <div className="flex items-center gap-1.5">
                  <span className="text-[10px] uppercase tracking-wide text-[#5a8aaa] dark:text-gray-500">Connection</span>
                  <span>{data?.argocd_connection_status || 'Unknown'}</span>
                </div>
              )}
            </div>

            {/* Diff — a plain-words list of what differs between git and the
              * live secret (walk day 4 / S1). Click-to-show, same pattern as
              * the codebase's other click-to-toggle help panels. */}
            {diffOpen && (
              <div className="rounded-md ring-2 ring-[#6aade0] bg-white p-3 dark:ring-gray-700 dark:bg-gray-900" data-testid="secret-sync-diff-panel">
                {lastRec && (
                  <p data-testid="diff-checked-at" className="mb-2 text-xs text-[#5a8aaa] dark:text-gray-500">
                    {syncingNow ? DIFF_CHECKING_NOW : diffCheckedAt(relativeTime(lastRec.time))}
                  </p>
                )}
                {!lastRec ? (
                  <p className="text-sm text-[#3a6a8a] dark:text-gray-400">Sharko hasn't checked this secret against Git yet — click Refresh to check now.</p>
                ) : !hasDrift && lastRec.outcome !== 'succeeded' ? (
                  // A failed or skipped check carries no list of differences.
                  // "No list" is not "no differences": nothing was compared.
                  <div data-testid="diff-not-compared">
                    <p className="text-sm font-medium text-[#2a5a7a] dark:text-gray-300">
                      {lastRec.outcome === 'failed' ? DIFF_LAST_CHECK_FAILED : DIFF_LAST_CHECK_SKIPPED}
                    </p>
                    {lastRec.message && (
                      <p className="mt-1 text-xs text-[#5a8aaa] dark:text-gray-500">{lastRec.message}</p>
                    )}
                  </div>
                ) : !hasDrift ? (
                  <div className="flex items-center gap-2">
                    <CheckCircle
                      data-testid="diff-no-differences-icon"
                      className={`h-4 w-4 shrink-0 ${checkFresh ? 'text-green-600 dark:text-green-400' : 'text-[#5a8aaa] dark:text-gray-500'}`}
                    />
                    <p
                      data-testid="diff-no-differences-text"
                      className={`text-sm font-medium ${checkFresh ? 'text-green-700 dark:text-green-400' : 'text-[#2a5a7a] dark:text-gray-300'}`}
                    >
                      {DIFF_NO_DIFFERENCES}
                    </p>
                  </div>
                ) : (
                  <div className="space-y-2.5">
                    {added.length > 0 && (
                      <div>
                        <p className="text-sm text-[#2a5a7a] dark:text-gray-300">
                          This secret is missing {added.length} addon label{added.length === 1 ? '' : 's'} that Git expects.
                        </p>
                        <p className="mt-0.5 font-mono text-xs text-[#5a8aaa] dark:text-gray-500">{added.join(', ')}</p>
                      </div>
                    )}
                    {removed.length > 0 && (
                      <div>
                        <p className="text-sm text-[#2a5a7a] dark:text-gray-300">
                          This secret has {removed.length} addon label{removed.length === 1 ? '' : 's'} that Git doesn't expect.
                        </p>
                        <p className="mt-0.5 font-mono text-xs text-[#5a8aaa] dark:text-gray-500">{removed.join(', ')}</p>
                        <p data-testid="drift-removed-taken-off" className="mt-0.5 text-xs text-[#5a8aaa] dark:text-gray-500">
                          {DIFF_REMOVED_TAKEN_OFF}
                        </p>
                      </div>
                    )}
                    {changed.length > 0 && (
                      <div>
                        <p className="text-sm text-[#2a5a7a] dark:text-gray-300">
                          {changed.length} addon label{changed.length === 1 ? '' : 's'} {changed.length === 1 ? 'has' : 'have'} a different value than Git.
                        </p>
                        <p className="mt-0.5 font-mono text-xs text-[#5a8aaa] dark:text-gray-500">{changed.join(', ')}</p>
                      </div>
                    )}
                    <RoleGuard roles={['admin', 'operator']}>
                      {/* HL-1: names the renamed button, and only promises
                          the labels — the old "apply git's version" read
                          wider than what the action writes. Round 3
                          ruling (2026-08-16): button name updated again.

                          THIRD wording of the same write, closed here: this
                          line used to say "Click Sync addon labels above to
                          put git's addon labels back on this secret." — its
                          own words for the write the shared hint a few
                          hundred lines above already describes, and in the
                          retired vocabulary ("secret", not "connection").

                          It stays an instruction — its job is to point at a
                          control the reader may not have noticed, which the
                          hint never does. Only the pointer half is written
                          here; every word about what the write DOES comes
                          from SYNC_ADDON_LABELS_HINT, so this line and the
                          button's own hint cannot say different things
                          again. Pinned by exact text in
                          ClusterDetail.driftdiff.test.tsx. */}
                      <p className="text-xs text-[#5a8aaa] dark:text-gray-500" data-testid="drift-sync-pointer">
                        {`Click Sync addon labels above. ${SYNC_ADDON_LABELS_HINT}`}
                      </p>
                    </RoleGuard>
                  </div>
                )}
              </div>
            )}
          </div>
        );
      })()}

      <ConfirmationModal
        open={resyncModalOpen}
        onClose={() => setResyncModalOpen(false)}
        onConfirm={handleResyncNow}
        // HL-1, renamed by the Round 3 ruling (2026-08-16): same per-kind
        // treatment as the Secrets pages — this is a cluster connection, so
        // the confirm carries the action's real name.
        title={`Sync addon labels on "${name}"?`}
        // The confirm sentence is SHARED with the Cluster connections list,
        // which puts the same write behind the same confirm box — see
        // syncAddonLabelsConfirmText. It used to read "Applies git's addon
        // labels to this cluster's ArgoCD secret — one time; the self-heal
        // setting is not changed" here, and something different there.
        // `name` comes off the /clusters/:name route param, so it is always
        // there when this page renders; `?? ''` is only to satisfy the
        // route-param type, never a real case.
        description={syncAddonLabelsConfirmText(name ?? '')}
        confirmText="Sync addon labels"
        loading={resyncing}
      />

      {/* Main layout: nav panel + content */}
      <div className="flex gap-6">
        <RoleGuard
          adminOnly
          fallback={
            <DetailNavPanel
              sections={[navSections[0]]}
              activeKey={activeSection}
              onSelect={(key) => {
                setActiveSection(key);
              }}
            />
          }
        >
          <DetailNavPanel
            sections={navSections}
            activeKey={activeSection}
            onSelect={(key) => {
              if (key === 'remove') {
                setRemoveError(null);
                setRemoveModalOpen(true);
              } else {
                setActiveSection(key);
              }
            }}
          />
        </RoleGuard>

        <div className="flex-1 space-y-6">
          {/* Addons section */}
          {activeSection === 'addons' && (
            <>
              {/* Section header with the single add-addon entry point
                * (V2-cleanup-81.1). "Deploy Addon" and the nested "Manage
                * Addons > Enable addon" both enabled a catalog addon on this
                * cluster — redundant, and a box-in-a-box under a section
                * already titled "Addons". Collapsed to this one button; the
                * enabled-addons list (still admin-only) sits directly below,
                * no card chrome. */}
              <div className="flex items-center justify-between">
                <h3 className="text-lg font-semibold text-[#0a2a4a] dark:text-gray-100">Addons</h3>
                <RoleGuard roles={OPERATOR_AND_UP}>
                  {/* V3-BUG-2 fix: show the "Add addon" button whenever the
                    * catalog is non-empty (keying off the real eagerly-fetched catalog
                    * once loaded), regardless of whether this cluster has enabled addons. */}
                  {!noCatalog && (
                    <button
                      type="button"
                      data-testid="manage-addons-enable-btn"
                      onClick={() => { void handleOpenPicker(); }}
                      className="inline-flex items-center gap-1.5 rounded-lg bg-teal-600 px-3 py-1.5 text-sm font-medium text-white hover:bg-teal-700 dark:bg-teal-700 dark:hover:bg-teal-600"
                    >
                      <Plus className="h-4 w-4" />
                      Add addon
                    </button>
                  )}
                </RoleGuard>
              </div>

              {/* Admin: enabled-addons list + searchable enable picker —
                * sits directly under the Addons header, no separate card. */}
              <RoleGuard roles={OPERATOR_AND_UP}>
                {/* V3-BUG-2 fix: show "No addons in catalog." only when the real
                  * catalog (eagerly fetched) is genuinely empty. Before the catalog
                  * loads, `noCatalog` falls back to the old per-cluster logic to
                  * avoid flashing empty-state on clusters with enabled addons. */}
                {noCatalog && (
                  <p className="text-sm text-[#3a6a8a] dark:text-gray-500">
                    No addons in catalog.
                  </p>
                )}

                {/* Row list */}
                {!noCatalog && (
                  <div className="space-y-1">
                    {/* Connectivity-check system row */}
                    {showCheckRow && (
                      <div
                        data-testid="connectivity-check-row"
                        className="flex items-start gap-3 rounded-md bg-[#e8f4ff] px-3 py-2.5 opacity-80 dark:bg-gray-700/60"
                      >
                        <ShieldCheck className="mt-0.5 h-4 w-4 shrink-0 text-[#5a8aaa] dark:text-gray-400" />
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="text-sm font-medium text-[#3a6a8a] dark:text-gray-300">
                              Connectivity check
                            </span>
                            <span className="rounded-full bg-[#c0ddf0] px-2 py-0.5 text-xs font-semibold uppercase tracking-wide text-[#2a5a7a] dark:bg-gray-600 dark:text-gray-300">
                              Sharko system — automatic
                            </span>
                          </div>
                          {/* W7 (V3 RW1.4): the explanation paragraph was removed here —
                              it now lives in exactly ONE place, the InfoBanner above the
                              addon list, so the description is never rendered twice. */}
                        </div>
                      </div>
                    )}

                    {/* V3-AM1: Pending addon rows (staged enables + staged removes).
                        When no pending changes, this strip is empty — the "No addons"
                        message does NOT appear here (enabled addons are in the comparison
                        table, not duplicated here). */}
                    {visibleRows.length > 0 && (
                      visibleRows.map((addonName) => {
                        const isPendingEnable =
                          !originalToggles[addonName] && addonToggles[addonName];
                        const isPendingRemove =
                          originalToggles[addonName] && !addonToggles[addonName];
                        // addon_secrets_ready pre-warn (V2-cleanup-88.5, L4)
                        // — only relevant while the addon is still staged
                        // to be enabled (not once it's removed again).
                        const secretWarning = isPendingEnable ? addonSecretWarnings[addonName] : undefined;

                        return (
                          <div key={addonName} className="flex flex-col gap-1">
                          <div
                            data-testid={`manage-addon-row-${addonName}`}
                            className={`flex items-center justify-between gap-3 rounded-md px-3 py-2 ${
                              isPendingEnable
                                ? 'bg-teal-50 ring-1 ring-teal-300 dark:bg-teal-900/20 dark:ring-teal-700'
                                : isPendingRemove
                                ? 'bg-[#e8f4ff] opacity-60 ring-1 ring-[#6aade0] dark:bg-gray-700/40'
                                : 'bg-[#e8f4ff] dark:bg-gray-700/40'
                            }`}
                          >
                            <div className="flex min-w-0 flex-1 items-center gap-2">
                              <span
                                className={`truncate text-sm font-medium ${
                                  isPendingRemove
                                    ? 'line-through text-[#5a8aaa] dark:text-gray-500'
                                    : 'text-[#0a2a4a] dark:text-gray-200'
                                }`}
                              >
                                {addonName}
                              </span>
                              {(isPendingEnable || isPendingRemove) && (
                                <span className="shrink-0 rounded-full bg-teal-600 px-2 py-0.5 text-xs font-semibold uppercase tracking-wide text-white dark:bg-teal-700">
                                  {isPendingEnable ? 'pending' : 'removing'}
                                </span>
                              )}
                            </div>
                            {/* Remove button — not available when already pending-remove */}
                            {!isPendingRemove && (
                              <button
                                type="button"
                                data-testid={`manage-addon-remove-${addonName}`}
                                aria-label={`Remove ${addonName}`}
                                onClick={() =>
                                  setAddonToggles((prev) => ({ ...prev, [addonName]: false }))
                                }
                                className="shrink-0 rounded p-0.5 text-[#5a8aaa] hover:bg-[#c0ddf0] hover:text-[#0a2a4a] dark:hover:bg-gray-600 dark:hover:text-gray-200"
                              >
                                <X className="h-4 w-4" />
                              </button>
                            )}
                            {/* Undo-remove button when pending-remove */}
                            {isPendingRemove && (
                              <button
                                type="button"
                                data-testid={`manage-addon-undo-${addonName}`}
                                aria-label={`Undo remove ${addonName}`}
                                onClick={() =>
                                  setAddonToggles((prev) => ({ ...prev, [addonName]: true }))
                                }
                                className="shrink-0 rounded p-0.5 text-teal-600 hover:bg-teal-100 dark:hover:bg-teal-900/30"
                              >
                                Undo
                              </button>
                            )}
                          </div>
                          {secretWarning && (
                            <p
                              data-testid={`manage-addon-secret-warning-${addonName}`}
                              className="mx-1 rounded-md bg-amber-50 px-2.5 py-1.5 text-sm text-amber-800 ring-1 ring-amber-200 dark:bg-amber-900/20 dark:text-amber-300 dark:ring-amber-800"
                            >
                              {secretWarning}
                            </p>
                          )}
                          </div>
                        );
                      })
                    )}
                  </div>
                )}

                {/* Apply / Discard footer — V3-AP1: render whenever there are pending
                    changes OR an open preview so a shown preview ALWAYS carries its Apply
                    + Discard buttons (even if a background poll tried to reseed toggles).
                    W9 (V3 RW1.7): preview-then-confirm flow — when no preview yet, primary
                    button triggers preview; once preview is shown, primary button confirms. */}
                {(hasToggleChanges || togglePreview) && (
                  <div className="mt-4 flex items-center gap-3">
                    {!togglePreview && (
                      <button
                        type="button"
                        onClick={handlePreviewToggles}
                        disabled={applyingToggles || togglePreviewLoading}
                        className="inline-flex items-center gap-2 rounded-md bg-teal-600 px-4 py-2 text-sm font-medium text-white hover:bg-teal-700 disabled:opacity-50 dark:bg-teal-700 dark:hover:bg-teal-600"
                      >
                        {togglePreviewLoading ? <Loader2 className="h-4 w-4 animate-spin" /> : <GitPullRequest className="h-4 w-4" />}
                        Review & open PR
                      </button>
                    )}
                    {togglePreview && (
                      <button
                        type="button"
                        onClick={handleApplyToggles}
                        disabled={applyingToggles}
                        className="inline-flex items-center gap-2 rounded-md bg-teal-600 px-4 py-2 text-sm font-medium text-white hover:bg-teal-700 disabled:opacity-50 dark:bg-teal-700 dark:hover:bg-teal-600"
                      >
                        {applyingToggles && <Loader2 className="h-4 w-4 animate-spin" />}
                        Open PR
                      </button>
                    )}
                    <button
                      type="button"
                      onClick={() => {
                        setAddonToggles({ ...originalToggles });
                        setToggleError(null);
                        setToggleResult(null);
                        setTogglePreview(null);
                        setTogglePreviewError(null);
                      }}
                      disabled={applyingToggles}
                      className="rounded-md border border-[#5a9dd0] bg-[#f0f7ff] px-4 py-2 text-sm font-medium text-[#0a3a5a] hover:bg-[#d6eeff] disabled:opacity-50 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-300 dark:hover:bg-gray-700"
                    >
                      Discard
                    </button>
                  </div>
                )}
                {togglePreview && (
                  <div className="mt-3">
                    <DryRunPreview result={togglePreview} />
                  </div>
                )}
                {togglePreviewError && (
                  <p className="mt-2 text-sm text-red-600 dark:text-red-400">{togglePreviewError}</p>
                )}
                {toggleError && (
                  <p className="mt-2 text-sm text-red-600 dark:text-red-400">{toggleError}</p>
                )}
                {toggleResult?.pr && (
                  <div className="mt-2">
                    <PRResultBanner
                      result={toggleResult.pr}
                      mergedMessage="PR merged — addon changes applied"
                      openMessage="PR opened — addon changes apply once it merges"
                    />
                  </div>
                )}
                {toggleResult?.message && (
                  <p className="mt-2 text-sm text-green-600 dark:text-green-400">
                    {toggleResult.message}
                  </p>
                )}

                {/* Enable-addon picker dialog */}
                <EnableAddonPicker
                  open={pickerOpen}
                  allAddonNames={pickerCatalogNames.length > 0 ? pickerCatalogNames : allCatalogNames}
                  enabledNames={pickerEnabledNames}
                  loading={pickerCatalogLoading}
                  error={pickerCatalogError}
                  onEnable={(addonName) => {
                    if (isV4) {
                      // v4 Wave 1 Story 4.3: route through the v4
                      // per-addon endpoint instead of staging into the
                      // v3 bulk-toggle-and-apply flow.
                      setPickerOpen(false);
                      setV4EnableAddon(addonName);
                      return;
                    }
                    setAddonToggles((prev) => ({ ...prev, [addonName]: true }));
                    // Pre-warn (V2-cleanup-88.5) instead of letting the
                    // user hit the 422 blind on Apply Changes.
                    void checkAddonSecretWarning(addonName);
                  }}
                  onClose={() => setPickerOpen(false)}
                  onRetry={() => {
                    setPickerCatalogError(null);
                    setPickerCatalogNames([]);
                    void handleOpenPicker();
                  }}
                />

                {/* v4 Wave 1 Story 4.3 (UI half): the v4-format enable
                    flow — preview shows the exact files, a 422 shows the
                    plain-words problems list before any PR talk, success
                    shows the PR reference. Refetches the comparison on
                    apply so the newly-enabled addon shows up. */}
                {name && v4EnableAddon && (
                  <V4EnableAddonDialog
                    open={!!v4EnableAddon}
                    cluster={name}
                    addon={v4EnableAddon}
                    mode="enable"
                    onClose={() => setV4EnableAddon(null)}
                    onApplied={() => { void fetchData(true); }}
                  />
                )}
              </RoleGuard>

              {/* W8: Connectivity-check InfoBanner — explains the test app so it's
                  not mistaken for a user addon. Renders ABOVE the stat cards whenever
                  the connectivity check is present in EITHER representation (the
                  manage-list synthetic row or a sharko_system comparison row). This
                  is the single home for the explanation copy (W7). */}
              {showConnectivityCheckBanner && (
                <InfoBanner
                  variant="info"
                  title="Connectivity check"
                >
                  A tiny test app Sharko deploys through ArgoCD to confirm this cluster can receive deployments, then removes itself once you enable your first addon.
                </InfoBanner>
              )}

              {/* Status filter cards — hide zero-count categories */}
              <div className="flex flex-wrap gap-4">
                {statItems
                  .filter((item) => item.key === 'all' || item.value > 0)
                  .map((item) => (
                    <div key={item.key} className="min-w-[140px] flex-1">
                      <StatCard
                        title={item.title}
                        value={item.value}
                        icon={item.icon}
                        color={item.color}
                        selected={statusFilter === item.key}
                        onClick={() => handleStatusFilter(item.key)}
                      />
                    </div>
                  ))}
              </div>

              {/* Comparison table */}
              <div className="overflow-x-auto rounded-xl ring-2 ring-[#6aade0] bg-[#f0f7ff] shadow-sm dark:ring-gray-700 dark:bg-gray-800">
                <table className="w-full text-left text-sm">
                  <thead className="border-b border-[#6aade0] bg-[#d0e8f8] text-xs text-[#2a5a7a] dark:border-gray-700 dark:bg-gray-900 dark:text-gray-400">
                    <tr>
                      <th className="px-4 py-3">Addon name</th>
                      <th className="px-4 py-3">Status</th>
                      <th className="px-4 py-3">Declared (Git)</th>
                      <th className="px-4 py-3">Running (in cluster)</th>
                      <th className="px-4 py-3">Namespace</th>
                      <th className="px-4 py-3">Issues</th>
                      <th className="px-4 py-3"></th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-[#6aade0] dark:divide-gray-700">
                    {filteredAddons.map((addon) => (
                      <ComparisonRow
                        key={addon.addon_name}
                        addon={addon}
                        clusterName={name ?? ''}
                        argocdBaseURL={argocdBaseURL}
                        highlighted={highlightedAddon === addon.addon_name}
                        pendingPRs={pendingPRsByAddon[addon.addon_name] ?? []}
                        onRefresh={() => void fetchData(true)}
                        aiEnabled={aiEnabled}
                        onStageRemove={(addonName) => {
                          setAddonToggles((prev) => ({ ...prev, [addonName]: false }));
                        }}
                      />
                    ))}
                    {visiblePendingAddonRows.map(({ addonName, prs }) => (
                      <PendingAddonRow key={`pending-${addonName}`} addonName={addonName} prs={prs} />
                    ))}
                    {filteredAddons.length === 0 && visiblePendingAddonRows.length === 0 && (
                      <tr>
                        <td
                          colSpan={7}
                          className="px-6 py-8 text-center text-[#3a6a8a] dark:text-gray-500"
                        >
                          No addons match the current filter.
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>
            </>
          )}

          {/* Config section */}
          {activeSection === 'config' && (
            <div className="space-y-6">
              {/* Per-cluster overrides editor (Tier 2) */}
              <RoleGuard roles={['admin', 'operator']}>
                <PerClusterAddonOverridesEditor
                  clusterName={name!}
                  addons={data.addon_comparisons}
                  gitRepoBase={gitRepoBase}
                  gitDefaultBranch={gitDefaultBranch}
                  repoFormat={repoFormat}
                  onSaved={handlePerClusterOverridesSaved}
                />
              </RoleGuard>

              {configDiffLoading && <LoadingState message="Loading config..." />}
              {configDiffError && (
                <ErrorState
                  message={configDiffError}
                  onRetry={() => {
                    setConfigDiffError(null);
                    setConfigFetched(false);
                  }}
                />
              )}
              {clusterValuesYaml && (
                <YamlViewer
                  yaml={clusterValuesYaml}
                  title={repoFormat === 'v4' ? CLUSTER_VALUES_V4_TITLE : 'Cluster Values'}
                />
              )}
              {configDiff && (
                <ConfigOverridesPanel
                  data={configDiff}
                  loading={false}
                  error={null}
                  onRetry={fetchConfigDiff}
                />
              )}
              {!configDiffLoading && !configDiffError && !configDiff && !clusterValuesYaml && (
                <p className="text-sm text-[#2a5a7a]">No configuration overrides for this cluster.</p>
              )}
            </div>
          )}

          {/* Changes section — every cluster change is a PR, so this is one
            * unified change story: pending changes (open PRs) on top,
            * completed changes (GET /clusters/{name}/changes) below. The
            * ArgoCD sync-activity timeline that used to render here was
            * replaced by the durable PR-based change log (V2-cleanup-84.2).
            * Section key stays 'history' to preserve existing deep links. */}
          {activeSection === 'history' && (
            <ClusterChangesSection
              clusterName={name!}
              onMergeDetected={(pr: TrackedPR) => {
                showToast(`Merged ${prRef(pr.pr_id)}: ${prettyOperation(pr.operation)}${pr.cluster ? ` on ${pr.cluster}` : ''}.`)
                void fetchData()
              }}
            />
          )}

          {/* Diagnostics section (HD1, V3) — persistent diagnostic results.
            * Check permissions, Diagnose connection (the doctor), and Test
            * connection all show their LAST result here until re-run or leaving.
            * Replaces the fading modals that used to live in the header. */}
          {activeSection === 'diagnostics' && (
            <div className="space-y-4">
              <div className="flex items-center gap-1.5">
                <h3 className="text-lg font-semibold text-[#0a2a4a] dark:text-gray-100">Diagnostics</h3>
                <InfoHint
                  text="Two of these checks read ArgoCD-side state as well as Sharko's own credentials, to verify configuration consistency."
                  label="What exactly do these checks look at?"
                />
              </div>
              <HelperText>
                Tests whether <strong>Sharko itself</strong> can reach and operate on this cluster using the credentials you registered — this is not testing ArgoCD's connection. Run after connection or credential changes; results persist until you re-run.
              </HelperText>
              {/* v4-wave2 8.1 — a failing git/ArgoCD/vault connection surfaces
                * here too, not just on the Connections settings page, since a
                * broken global connection is often the real reason the checks
                * below fail. */}
              {connHealth.uncheckedMessage && !connHealth.anyFailing && (
                <div
                  data-testid="diag-unchecked"
                  className="flex items-start gap-3 rounded-lg ring-2 ring-[#6aade0] bg-[#f0f7ff] p-4 dark:ring-gray-700 dark:bg-gray-800"
                >
                  <Info className="mt-0.5 h-5 w-5 shrink-0 text-[#3a6a8a] dark:text-gray-400" />
                  <div className="min-w-0 flex-1">
                    <p className="text-sm font-semibold text-[#0a2a4a] dark:text-gray-100">
                      {DIAGNOSTICS_NOT_CHECKED_HEADING}
                    </p>
                    <p className="mt-1 text-sm text-[#2a5a7a] dark:text-gray-400">{connHealth.uncheckedMessage}</p>
                  </div>
                </div>
              )}
              {connHealth.anyFailing && (
                <div className="flex items-start gap-3 rounded-lg ring-2 ring-red-300 bg-red-50 p-4 dark:ring-red-800 dark:bg-red-900/20">
                  <AlertTriangle className="mt-0.5 h-5 w-5 shrink-0 text-red-600 dark:text-red-400" />
                  <div className="min-w-0 flex-1">
                    <p className="text-sm font-semibold text-red-800 dark:text-red-300">
                      A connection Sharko depends on is currently failing
                    </p>
                    <ul className="mt-1 space-y-0.5 text-sm text-red-700 dark:text-red-400">
                      {connHealth.failingMessages.map((msg, i) => (
                        <li key={i}>{msg}</li>
                      ))}
                    </ul>
                    <p className="mt-2 text-sm text-red-700 dark:text-red-400">
                      The checks below may fail for the same reason.
                      {(connHealth.git === 'error' || connHealth.argocd === 'error') && (
                        <>
                          {' '}
                          <Link to="/settings?section=connections" className="underline hover:text-red-900 dark:hover:text-red-300">
                            Fix it in Settings → Connection
                          </Link>
                        </>
                      )}
                    </p>
                    {connHealth.vault === 'error' && !isAWSLoginMessageId(connHealth.vaultMessageId) && (
                      <p className="mt-1 text-sm text-red-700 dark:text-red-400" data-testid="diag-secrets-fix">
                        <Link to={SECRETS_PROVIDER_SETTINGS_ROUTE} className="underline hover:text-red-900 dark:hover:text-red-300">
                          {DIAGNOSTICS_SECRETS_FIX_SENTENCE}
                        </Link>
                      </p>
                    )}
                    {connHealth.vault === 'error' && isAWSLoginMessageId(connHealth.vaultMessageId) && (
                      <p className="mt-1 text-sm text-red-700 dark:text-red-400" data-testid="diag-aws-fix">
                        {/* Only "no answer from AWS" links Settings → Secrets
                            Provider: it asks to check the region, and the
                            region is all that page holds. A refused login or
                            no login at all is fixed outside Sharko, so those
                            show the docs page only (ep4 round R, R1). */}
                        {isAWSUnreachableMessageId(connHealth.vaultMessageId) && (
                          <>
                            <Link to={SECRETS_PROVIDER_SETTINGS_ROUTE} className="underline hover:text-red-900 dark:hover:text-red-300">
                              Open Settings → Secrets Provider
                            </Link>
                            {' · '}
                          </>
                        )}
                        <a
                          href={AWS_LOGIN_DOCS_URL}
                          target="_blank"
                          rel="noopener noreferrer"
                          className="underline hover:text-red-900 dark:hover:text-red-300"
                        >
                          {AWS_LOGIN_DOCS_LINK_TEXT}
                        </a>
                      </p>
                    )}
                  </div>
                </div>
              )}
              <RoleGuard roles={['admin', 'operator']}>
                <div className="space-y-3">
                  {/* Test connection result (also triggered from header) */}
                  {testResult && testResult !== 'testing' && (
                    <div className="rounded-lg ring-2 ring-[#6aade0] bg-[#f0f7ff] p-4 dark:ring-gray-700 dark:bg-gray-800">
                      <div className="flex items-center gap-2 mb-2">
                        <Wifi className="h-4 w-4 text-teal-600 dark:text-teal-400" />
                        <h4 className="text-sm font-semibold text-[#0a2a4a] dark:text-gray-100">Test Connection Result</h4>
                      </div>
                      {isTestClusterUnavailable(testResult) ? (
                        <p className="text-sm text-amber-700 dark:text-amber-400">
                          {testResult.error}
                        </p>
                      ) : testResult.reachable || testResult.success ? (
                        <div className="flex items-center gap-2 text-sm text-green-700 dark:text-green-400">
                          <CheckCircle className="h-4 w-4" />
                          <span>Cluster reachable{testResult.server_version ? ` — ${testResult.server_version}` : ''}</span>
                        </div>
                      ) : isCredentialLookupFailure(testResult) ? (
                        <div className="space-y-2">
                          <div data-testid="test-login-not-read" className="flex items-center gap-2 text-sm text-amber-700 dark:text-amber-400">
                            <AlertTriangle className="h-4 w-4" />
                            <span>{TEST_LOGIN_NOT_READ}</span>
                          </div>
                          {testResult.error_message && (
                            <p className="text-xs text-[#2a5a7a] dark:text-gray-400">{testResult.error_message}</p>
                          )}
                        </div>
                      ) : (
                        <div className="space-y-2">
                          <div className="flex items-center gap-2 text-sm text-red-700 dark:text-red-400">
                            <XCircle className="h-4 w-4" />
                            <span>Connection failed</span>
                          </div>
                          {testResult.error_message && (
                            <p className="text-xs text-[#2a5a7a] dark:text-gray-400">{testResult.error_message}</p>
                          )}
                        </div>
                      )}
                    </div>
                  )}
                  {/* Check permissions — runs POST /clusters/{name}/diagnose;
                    * the report renders below and PERSISTS until re-run (HD1). */}
                  <div className="rounded-lg ring-2 ring-[#6aade0] bg-[#f0f7ff] p-4 dark:ring-gray-700 dark:bg-gray-800">
                    <div className="flex items-center justify-between gap-2 mb-2">
                      <div className="flex items-center gap-2">
                        <ScanSearch className="h-4 w-4 text-teal-600 dark:text-teal-400" />
                        <h4 className="text-sm font-semibold text-[#0a2a4a] dark:text-gray-100">{CHECK_PERMISSIONS_LABEL}</h4>
                      </div>
                      <button
                        data-testid="run-check-permissions"
                        onClick={() => { void handleCheckPermissions(); }}
                        disabled={diagnoseLoading}
                        className="inline-flex items-center gap-1.5 rounded-lg border border-[#5a9dd0] bg-[#f0f7ff] px-3 py-1.5 text-xs font-medium text-[#0a3a5a] hover:bg-[#d6eeff] disabled:opacity-50 dark:border-gray-600 dark:bg-gray-700 dark:text-gray-300 dark:hover:bg-gray-600"
                      >
                        {diagnoseLoading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <ScanSearch className="h-3.5 w-3.5" />}
                        {diagnoseReport || diagnoseError ? 'Re-run' : 'Run'}
                      </button>
                    </div>
                    <HelperText className="mt-1">{CHECK_PERMISSIONS_HINT}</HelperText>
                    {diagnoseError && (
                      <div className="mt-3 rounded-md bg-red-50 p-4 text-sm text-red-700 dark:bg-red-900/20 dark:text-red-400">
                        {diagnoseError}
                      </div>
                    )}
                    {diagnoseReport && !diagnoseLoading && (
                      <div className="mt-3">
                        <DiagnoseResultView report={diagnoseReport} />
                      </div>
                    )}
                  </div>

                  {/* Diagnose connection (the doctor) — runs POST /clusters/{name}/doctor;
                    * the six checks render below and PERSIST until re-run (HD1). */}
                  <div className="rounded-lg ring-2 ring-[#6aade0] bg-[#f0f7ff] p-4 dark:ring-gray-700 dark:bg-gray-800">
                    <div className="flex items-center justify-between gap-2 mb-2">
                      <div className="flex items-center gap-2">
                        <Stethoscope className="h-4 w-4 text-teal-600 dark:text-teal-400" />
                        <h4 className="text-sm font-semibold text-[#0a2a4a] dark:text-gray-100">{DOCTOR_LABEL}</h4>
                      </div>
                      <button
                        data-testid="run-connection-doctor"
                        onClick={() => { void handleRunDoctor(); }}
                        disabled={doctorLoading}
                        className="inline-flex items-center gap-1.5 rounded-lg border border-[#5a9dd0] bg-[#f0f7ff] px-3 py-1.5 text-xs font-medium text-[#0a3a5a] hover:bg-[#d6eeff] disabled:opacity-50 dark:border-gray-600 dark:bg-gray-700 dark:text-gray-300 dark:hover:bg-gray-600"
                      >
                        {doctorLoading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Stethoscope className="h-3.5 w-3.5" />}
                        {doctorResult || doctorError ? 'Re-run' : 'Run'}
                      </button>
                    </div>
                    <HelperText className="mt-1">{DOCTOR_HINT}</HelperText>
                    {doctorError && (
                      <div className="mt-3 rounded-md bg-red-50 p-4 text-sm text-red-700 dark:bg-red-900/20 dark:text-red-400">
                        {doctorError}
                      </div>
                    )}
                    {doctorResult && !doctorLoading && (
                      <div className="mt-3">
                        <DoctorResultView result={doctorResult} />
                      </div>
                    )}
                  </div>
                </div>
              </RoleGuard>
            </div>
          )}

          {/* Settings section — houses admin troubleshooting controls that
            * used to sit among the Overview stat cards (V2-cleanup-78.1).
            * Secret name is viewable by everyone (it's not sensitive — it's
            * the lookup key into the secrets backend) but only admins can
            * edit it, same as before the move. */}
          {activeSection === 'settings' && (
            <div className="space-y-4">
              <h3 className="text-lg font-semibold text-[#0a2a4a] dark:text-gray-100">Cluster Settings</h3>
              {data.cluster.creds_source === 'inline-kubeconfig' ? (
                <div
                  data-testid="inline-settings-row"
                  className="flex items-center gap-2 rounded-lg ring-2 ring-[#6aade0] bg-[#f0f7ff] px-4 py-3 shadow-sm dark:ring-gray-700 dark:bg-gray-800"
                >
                  <KeyRound className="h-4 w-4 text-teal-500" />
                  <div className="min-w-0 flex-1">
                    <HelperText className="text-xs">{INLINE_SETTINGS_LABEL}</HelperText>
                    <p className="text-sm font-semibold text-[#0a2a4a] dark:text-gray-100">{INLINE_SETTINGS_VALUE}</p>
                    <a
                      href={INLINE_MIGRATE_DOCS_URL}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="text-xs text-teal-600 underline hover:text-teal-800 dark:text-teal-400"
                    >
                      {INLINE_MIGRATE_LINK_TEXT}
                    </a>
                  </div>
                </div>
              ) : (
              <div className="flex items-center gap-2 rounded-lg ring-2 ring-[#6aade0] bg-[#f0f7ff] px-4 py-3 shadow-sm dark:ring-gray-700 dark:bg-gray-800">
                <KeyRound className="h-4 w-4 text-teal-500" />
                <div className="min-w-0 flex-1">
                  <HelperText className="text-xs">Secret name</HelperText>
                  {editingSecretPath ? (
                    <div className="flex items-center gap-2 mt-0.5">
                      <input
                        type="text"
                        value={secretPathValue}
                        onChange={(e) => setSecretPathValue(e.target.value)}
                        placeholder="e.g. k8s-my-cluster"
                        className="w-40 rounded border border-[#5a9dd0] bg-white px-2 py-0.5 text-xs focus:border-teal-500 focus:outline-none focus:ring-1 focus:ring-teal-500 dark:border-gray-600 dark:bg-gray-900 dark:text-gray-100"
                      />
                      <button
                        type="button"
                        disabled={secretPathSaving || secretPathPreviewLoading}
                        onClick={handlePreviewSecretPath}
                        className="inline-flex items-center gap-1 rounded border border-[#5a9dd0] bg-[#f0f7ff] px-2 py-0.5 text-xs text-[#0a3a5a] hover:bg-[#d6eeff] disabled:opacity-50 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-300 dark:hover:bg-gray-700"
                      >
                        {secretPathPreviewLoading ? <Loader2 className="h-3 w-3 animate-spin" /> : <Eye className="h-3 w-3" />}
                        Preview changes
                      </button>
                      <button
                        type="button"
                        disabled={secretPathSaving}
                        onClick={async () => {
                          if (!name) return;
                          setSecretPathSaving(true);
                          setSecretPathResult(null);
                          try {
                            const result = await updateClusterSettings(name, { secret_path: secretPathValue });
                            const { prUrl } = extractPR(result);
                            const failure = writeFailureMessage(result, SECRET_PATH_FAILED_FALLBACK);
                            setSecretPathResult(
                              failure
                                ? { message: failure, isError: true }
                                : prUrl
                                  ? { pr: result }
                                  : { message: result?.message || 'Secret name updated' },
                            );
                            if (failure) return;
                            setEditingSecretPath(false);
                            setSecretPathPreview(null);
                            setSecretPathPreviewError(null);
                          } catch (e: unknown) {
                            setSecretPathResult({ message: e instanceof Error ? e.message : 'Failed to update', isError: true });
                          } finally {
                            setSecretPathSaving(false);
                          }
                        }}
                        className="rounded bg-teal-600 px-2 py-0.5 text-xs text-white hover:bg-teal-700 disabled:opacity-50"
                      >
                        {secretPathSaving ? <Loader2 className="h-3 w-3 animate-spin" /> : 'Save'}
                      </button>
                      <button
                        type="button"
                        onClick={() => {
                          setEditingSecretPath(false);
                          setSecretPathPreview(null);
                          setSecretPathPreviewError(null);
                        }}
                        className="text-xs text-[#3a6a8a] hover:text-[#0a2a4a] dark:text-gray-400"
                      >
                        Cancel
                      </button>
                    </div>
                  ) : (
                    <div className="flex items-center gap-1.5">
                      <p className="font-mono text-sm font-semibold text-[#0a2a4a] dark:text-gray-100">
                        {data.cluster.secret_path || '(cluster name)'}
                      </p>
                      <RoleGuard adminOnly>
                        <button
                          type="button"
                          onClick={() => {
                            setSecretPathValue(data.cluster.secret_path || '');
                            setEditingSecretPath(true);
                            setSecretPathResult(null);
                          }}
                          className="text-[#5a8aaa] hover:text-[#0a2a4a] dark:text-gray-400 dark:hover:text-white"
                          aria-label="Edit secret name"
                        >
                          <Pencil className="h-3 w-3" />
                        </button>
                      </RoleGuard>
                    </div>
                  )}
                  {secretPathResult?.pr && (
                    <div className="mt-1">
                      <PRResultBanner
                        result={secretPathResult.pr}
                        mergedMessage="PR merged — secret name updated"
                        openMessage="PR opened — secret name updates once it merges"
                      />
                    </div>
                  )}
                  {secretPathResult?.message && (
                    <p
                      className={
                        secretPathResult.isError
                          ? 'mt-0.5 text-xs text-red-600 dark:text-red-400'
                          : 'mt-0.5 text-xs text-teal-600 dark:text-teal-400'
                      }
                    >
                      {secretPathResult.message}
                    </p>
                  )}
                  {secretPathPreview && (
                    <div className="mt-2">
                      <DryRunPreview result={secretPathPreview} />
                    </div>
                  )}
                  {secretPathPreviewError && (
                    <p className="mt-1 text-sm text-red-600 dark:text-red-400">{secretPathPreviewError}</p>
                  )}
                </div>
              </div>
              )}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

/* ------------------------------------------------------------------ */

interface ComparisonRowProps {
  addon: AddonComparisonStatus;
  clusterName: string;
  argocdBaseURL: string;
  highlighted?: boolean;
  // Pending PRs targeting this addon on the current cluster. Rendered as
  // inline badges (newest-first) on the addon-name cell so operators see
  // "PR open" without leaving the addons sub-page.
  pendingPRs?: TrackedPR[];
  // Called after a successful restart-sync so the parent immediately refetches
  // the cluster status instead of waiting for the next poll cycle.
  onRefresh?: () => void;
  // When true the "Ask AI" button is rendered next to "Restart sync" on
  // sync_failing rows.  False/absent → button is absent.
  aiEnabled?: boolean;
  // V3-AM1: Optional callback to stage a pending-remove. When present + addon
  // is enabled/managed (git_enabled && not untracked/system), a labeled
  // "Remove" control is rendered.
  onStageRemove?: (addonName: string) => void;
}

function ComparisonRow({ addon, clusterName, argocdBaseURL, highlighted, pendingPRs = [], onRefresh, aiEnabled = false, onStageRemove }: ComparisonRowProps) {
  const [restartLoading, setRestartLoading] = useState(false);
  const allIssues = addon.issues;

  const handleRestartSync = async () => {
    setRestartLoading(true);
    try {
      await api.restartAddonSync(clusterName, addon.addon_name);
      showToast(`Sync restarted for ${addon.addon_name} on ${clusterName}.`, 'success');
      // Immediately refetch cluster status so the UI reflects the new sync state
      // without waiting for the next poll cycle.
      onRefresh?.();
    } catch (err) {
      showToast(`Failed to restart sync: ${err instanceof Error ? err.message : String(err)}`, 'error');
    } finally {
      setRestartLoading(false);
    }
  };
  const rowRef = useRef<HTMLTableRowElement>(null);

  // Deep-link effect: when highlighted flips true, scroll into view and
  // briefly pulse the row. Runs once per highlight flip. The `highlighted`
  // flag fades to false after 2s in the parent — we deliberately do NOT
  // apply pointer-events-intercepting styles here so the addon link +
  // ArgoCD icon stay clickable during and after the highlight window.
  useEffect(() => {
    if (!highlighted) return;
    rowRef.current?.scrollIntoView({ behavior: 'smooth', block: 'center' });
  }, [highlighted]);

  // An app is NOT OK if health is non-healthy OR there are issues
  const hasProblems = allIssues.length > 0
    || addon.argocd_health_status === 'Error'
    || addon.argocd_health_status === 'Degraded'
    || addon.status === 'with_issues'
    || addon.status === 'unknown_health'
    || addon.status === 'unknown_state'
    || addon.status === 'sync_failing';

  return (
    <tr
      ref={rowRef}
      className={`hover:bg-[#d6eeff] dark:hover:bg-gray-700 ${
        highlighted ? 'ring-2 ring-inset ring-blue-500 bg-blue-50/60 dark:bg-blue-950/30 transition-colors duration-500' : ''
      }`}
    >
      <td className="px-4 py-3 font-medium text-[#0a2a4a] dark:text-gray-100">
        <div className="flex flex-wrap items-center gap-2">
          {addon.status === 'sharko_system' ? (
            <span className="text-[#0a2a4a] dark:text-gray-100">Connectivity check</span>
          ) : (
            <Link
              to={`/addons/${encodeURIComponent(addon.addon_name)}`}
              className="hover:text-teal-600 hover:underline dark:hover:text-teal-400"
              title={`Open ${addon.addon_name} details`}
            >
              {addon.addon_name}
            </Link>
          )}
          {addon.argocd_application_name && argocdBaseURL && (
            <a
              href={`${argocdBaseURL}/applications/${addon.argocd_application_name}`}
              target="_blank"
              rel="noopener noreferrer"
              onClick={(e) => e.stopPropagation()}
              className="text-[#3a6a8a] hover:text-teal-600 dark:hover:text-teal-400"
              title={`Open ${addon.argocd_application_name} in ArgoCD`}
            >
              <ExternalLink className="h-3.5 w-3.5" />
            </a>
          )}
          {/* Pending-PR badges (one per open PR targeting this addon on
              this cluster). Renders inline next to the addon name so the
              operator can tell "this addon's state is in flight" without
              scrolling to the cluster PRs section. data-testid stays
              stable so per-row tests can locate it. */}
          {pendingPRs.map((pr) => (
            <a
              key={pr.pr_id}
              href={pr.pr_url}
              target="_blank"
              rel="noopener noreferrer"
              onClick={(e) => e.stopPropagation()}
              data-testid="addon-pending-pr-badge"
              title={`Open ${prRef(pr.pr_id, 'the pull request')} — ${pr.pr_title}`}
              className="inline-flex items-center gap-1 rounded-full bg-amber-100 px-2 py-0.5 text-xs font-medium text-amber-800 hover:bg-amber-200 dark:bg-amber-900/30 dark:text-amber-300 dark:hover:bg-amber-900/60"
            >
              <GitPullRequest className="h-3 w-3" />
              {prRef(pr.pr_id, 'PR')}
              {pr.operation && (
                <span className="rounded bg-amber-200/70 px-1 py-px text-xs capitalize text-amber-900 dark:bg-amber-800/50 dark:text-amber-200">
                  {pr.operation.replace(/^addon-/, '')}
                </span>
              )}
              <ExternalLink className="h-3 w-3" />
            </a>
          ))}
        </div>
      </td>
      <td className="px-4 py-3">
        {addon.status ? (
          <StatusBadge status={addon.status} />
        ) : (
          <span className="text-[#3a6a8a] dark:text-gray-500">--</span>
        )}
      </td>
      <td className="px-4 py-3 font-mono text-xs text-[#1a4a6a] dark:text-gray-400">
        {/* W8: Suppress version columns for connectivity-check (they're not applicable) */}
        {addon.status === 'sharko_system' ? '—' : (
          addon.has_version_override
            ? (addon.custom_version ?? addon.environment_version ?? addon.git_version ?? '--')
            : (addon.environment_version ?? addon.git_version ?? '--')
        )}
      </td>
      <td className="px-4 py-3 font-mono text-xs text-[#1a4a6a] dark:text-gray-400">
        {/* W8: Suppress ArgoCD version for connectivity-check */}
        {addon.status === 'sharko_system' ? '—' : (addon.argocd_deployed_version ?? '--')}
      </td>
      <td className="px-4 py-3 text-[#1a4a6a] dark:text-gray-400">
        {addon.argocd_namespace ?? '--'}
      </td>
      {/* W7+W10: Issues column shows real issues or "—", never descriptions or "OK".
          The connectivity-check description moved to the W8 InfoBanner above the table.
          LW-20: When issues exist, show count+severity chip that opens a popover with details. */}
      <td className="px-4 py-3">
        {allIssues.length > 0 ? (
          <Popover>
            <PopoverTrigger asChild>
              <button
                type="button"
                className="inline-flex items-center gap-1.5 rounded-full bg-red-100 px-2.5 py-1 text-xs font-medium text-red-800 hover:bg-red-200 dark:bg-red-900/30 dark:text-red-300 dark:hover:bg-red-900/50"
              >
                <AlertTriangle className="h-3.5 w-3.5" />
                {allIssues.length} {allIssues.length === 1 ? 'error' : 'errors'}
              </button>
            </PopoverTrigger>
            <PopoverContent align="start" className="w-96">
              <div className="space-y-2">
                <h4 className="font-semibold text-sm text-[#0a2a4a] dark:text-gray-100">Issues</h4>
                <ul className="space-y-1.5 text-xs text-[#1a4a6a] dark:text-gray-400">
                  {allIssues.map((issue, i) => (
                    <li key={i} className="flex items-start gap-1.5">
                      <AlertTriangle className="h-3 w-3 shrink-0 mt-0.5 text-red-600 dark:text-red-400" />
                      <span>{issue}</span>
                    </li>
                  ))}
                </ul>
                {addon.argocd_operation_message && (
                  <pre
                    data-testid="full-operation-message"
                    className="mt-2 max-h-48 overflow-y-auto whitespace-pre-wrap break-words rounded-md bg-[#e8f4ff] p-2 font-mono text-xs text-[#0a2a4a] ring-1 ring-[#6aade0] dark:bg-gray-900 dark:text-gray-200 dark:ring-gray-700"
                  >
                    {addon.argocd_operation_message}
                  </pre>
                )}
                {addon.status === 'sync_failing' && (
                  <div className="mt-3 pt-3 border-t border-[#6aade0] dark:border-gray-700 flex flex-wrap gap-2">
                    <RoleGuard roles={['admin', 'operator']}>
                      <button
                        type="button"
                        data-testid="restart-sync-btn"
                        onClick={(e) => { e.stopPropagation(); void handleRestartSync(); }}
                        disabled={restartLoading}
                        className="inline-flex items-center gap-1 rounded-md border border-[#5a9dd0] bg-[#f0f7ff] px-2 py-1 text-xs font-medium text-[#0a3a5a] hover:bg-[#d6eeff] disabled:opacity-50 dark:border-gray-600 dark:bg-gray-700 dark:text-gray-300 dark:hover:bg-gray-600"
                      >
                        {restartLoading
                          ? <Loader2 className="h-3 w-3 animate-spin" />
                          : <RotateCcw className="h-3 w-3" />}
                        Restart sync
                      </button>
                    </RoleGuard>
                    {aiEnabled && (
                      <button
                        type="button"
                        data-testid="ask-ai-btn"
                        onClick={(e) => {
                          e.stopPropagation();
                          const message = `Addon "${addon.addon_name}" on cluster "${clusterName}" is failing to sync in ArgoCD. Here is the error:\n\n${addon.argocd_operation_message ?? '(no operation message available)'}\n\nWhat's wrong and how do I fix it?`;
                          window.dispatchEvent(new CustomEvent('open-assistant', { detail: { message, nonce: crypto.randomUUID() } }));
                        }}
                        className="inline-flex items-center gap-1 rounded-md border border-[#5a9dd0] bg-[#f0f7ff] px-2 py-1 text-xs font-medium text-[#0a3a5a] hover:bg-[#d6eeff] dark:border-gray-600 dark:bg-gray-700 dark:text-gray-300 dark:hover:bg-gray-600"
                      >
                        <Sparkles className="h-3 w-3" />
                        Ask AI
                      </button>
                    )}
                  </div>
                )}
              </div>
            </PopoverContent>
          </Popover>
        ) : hasProblems ? (
          <span className="text-sm text-amber-600 dark:text-amber-400">
            {addon.argocd_health_status || addon.status || 'Unknown'}
          </span>
        ) : (
          /* W10: Replace green "OK" noise with "—" (no issues = nothing to report) */
          <span className="text-sm text-[#3a6a8a] dark:text-gray-500">—</span>
        )}
      </td>
      {/* W10: Remove moved to row-end kebab menu (RowActionsMenu) — destructive
          actions belong in the actions column, not in the Issues column. */}
      <td className="px-4 py-3">
        {onStageRemove && addon.git_enabled && addon.status !== 'untracked_in_argocd' && addon.status !== 'sharko_system' && (
          <RoleGuard roles={OPERATOR_AND_UP}>
            <RowActionsMenu
              actions={[
                {
                  label: 'Remove',
                  onSelect: () => onStageRemove(addon.addon_name),
                  destructive: true,
                },
              ]}
              label={`Actions for ${addon.addon_name}`}
            />
          </RoleGuard>
        )}
      </td>
    </tr>
  );
}

/**
 * PendingAddonRow — an addon with an open enable PR that hasn't merged
 * yet, so it has no comparison row (git doesn't know about it until the
 * PR lands). Same amber/translucent visual language as the catalog's
 * PendingAddonCard and its table-view pending row: a "Pending" badge, no
 * real health/version data (it isn't deployed yet — showing anything
 * there would be a lie), and the whole row opens the PR in a new tab.
 * Disappears on its own once the PR merges and a real comparison row
 * takes its place.
 */
function PendingAddonRow({ addonName, prs }: { addonName: string; prs: TrackedPR[] }) {
  const primary = prs[0];
  const subtitle =
    prs.length > 1
      ? `${prs.length} pull requests open — merge to approve`
      : primary
        ? `${prRef(primary.pr_id, 'Pull request')} open — merge to approve${primary.operation ? ` (${primary.operation.replace(/^addon-/, '')})` : ''}`
        : 'Pull request open — merge to approve';

  return (
    <tr
      data-testid="pending-addon-row"
      onClick={() => {
        if (primary?.pr_url) window.open(primary.pr_url, '_blank', 'noopener,noreferrer');
      }}
      className="cursor-pointer bg-amber-50/50 opacity-60 hover:bg-amber-50/80 hover:opacity-90 dark:bg-amber-950/10 dark:hover:bg-amber-950/20"
    >
      <td className="px-4 py-3 font-medium text-[#0a2a4a] dark:text-gray-100">
        <div className="flex flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2">
            <span>{addonName}</span>
            {prs.map((pr) => (
              <a
                key={pr.pr_id}
                href={pr.pr_url}
                target="_blank"
                rel="noopener noreferrer"
                onClick={(e) => e.stopPropagation()}
                data-testid="addon-pending-pr-badge"
                title={`Open ${prRef(pr.pr_id, 'the pull request')} — ${pr.pr_title}`}
                className="inline-flex items-center gap-1 rounded-full bg-amber-100 px-2 py-0.5 text-xs font-medium text-amber-800 hover:bg-amber-200 dark:bg-amber-900/30 dark:text-amber-300 dark:hover:bg-amber-900/60"
              >
                <GitPullRequest className="h-3 w-3" />
                {prRef(pr.pr_id, 'PR')}
                <ExternalLink className="h-3 w-3" />
              </a>
            ))}
          </div>
          <span className="text-xs font-normal text-[#3a6a8a] dark:text-gray-500">{subtitle}</span>
        </div>
      </td>
      <td className="px-4 py-3">
        <span className="inline-flex items-center rounded-full bg-amber-100 px-2 py-0.5 text-xs font-semibold text-amber-800 ring-1 ring-amber-300 dark:bg-amber-900/30 dark:text-amber-300 dark:ring-amber-700">
          Pending
        </span>
      </td>
      <td className="px-4 py-3 text-xs text-[#3a6a8a] dark:text-gray-500">—</td>
      <td className="px-4 py-3 text-xs text-[#3a6a8a] dark:text-gray-500">—</td>
      <td className="px-4 py-3 text-[#3a6a8a] dark:text-gray-500">—</td>
      <td className="px-4 py-3 text-sm text-[#3a6a8a] dark:text-gray-500">—</td>
      <td className="px-4 py-3" />
    </tr>
  );
}

/* ------------------------------------------------------------------ */

interface ConfigOverridesPanelProps {
  data: ConfigDiffResponse | null;
  loading: boolean;
  error: string | null;
  onRetry: () => void;
}

export function ConfigOverridesPanel({ data, loading, error, onRetry }: ConfigOverridesPanelProps) {
  if (loading) {
    return <LoadingState message="Loading config overrides..." />;
  }

  if (error) {
    return <ErrorState message={error} onRetry={onRetry} />;
  }

  if (!data) return null;

  const overriddenAddons = data.addon_diffs.filter((d) => d.has_overrides);

  if (overriddenAddons.length === 0) {
    return (
      <div className="rounded-xl ring-2 ring-[#6aade0] bg-[#f0f7ff] p-8 text-center shadow-sm dark:ring-gray-700 dark:bg-gray-800">
        <p className="text-[#2a5a7a] dark:text-gray-400">
          This cluster uses all global defaults — no per-cluster overrides found.
        </p>
        <p className="mt-2 text-sm text-[#3a6a8a] dark:text-gray-500" data-testid="config-overrides-edit-hint">
          {CONFIG_OVERRIDES_EDIT_SENTENCE}
        </p>
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <p className="text-sm text-[#3a6a8a] dark:text-gray-500" data-testid="config-overrides-edit-hint">
        {CONFIG_OVERRIDES_EDIT_SENTENCE}
      </p>
      {/* Per-addon diffs — tree view only */}
      {overriddenAddons.map((entry) => (
        <div
          key={entry.addon_name}
          className="rounded-xl ring-2 ring-[#6aade0] bg-[#f0f7ff] shadow-sm dark:ring-gray-700 dark:bg-gray-800"
        >
          <div className="flex items-center gap-2 border-b border-[#6aade0] px-4 py-3 dark:border-gray-700">
            <h3 className="text-sm font-semibold text-[#0a2a4a] dark:text-gray-100">
              {entry.addon_name}
            </h3>
            <span className="inline-flex items-center rounded-full bg-amber-100 px-2 py-0.5 text-xs font-medium text-amber-800 dark:bg-amber-900/30 dark:text-amber-400">
              Custom overrides
            </span>
          </div>
          <div className="grid grid-cols-1 divide-y md:grid-cols-2 md:divide-x md:divide-y-0 divide-[#6aade0] dark:divide-gray-700">
            <div className="p-4">
              <YamlViewer yaml={entry.global_values || ''} title="Global Default" defaultView="tree" />
            </div>
            <div className="p-4">
              <YamlViewer yaml={entry.cluster_values || ''} title="Cluster Override" defaultView="tree" />
            </div>
          </div>
        </div>
      ))}
    </div>
  );
}
export default ClusterDetail
