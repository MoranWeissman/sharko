import type { ReactNode } from 'react';
import { useNavigate } from 'react-router-dom';
import { ArrowUpCircle } from 'lucide-react';
import {
  DistributionPie,
  DISTRIBUTION_PIE_SIZE,
  breakdownSentence,
  type DistributionSlice,
} from '@/components/DistributionPie';
import type { DashboardStats, VersionMatrixResponse } from '@/services/models';
import { isBehindCatalog } from '@/lib/versionDrift';
import { InfoHint } from '@/components/InfoHint';

// --- Fleet Status Strip v2 (dashboard-purpose decision, WQ-1 → WQ-2) ---
//
// Replaces the three stat cards (Total Clusters / Applications / Upgrades)
// that used to sit below Needs Attention. WQ-1 shipped a text-list version
// of this strip; the maintainer rejected it on review — with all 5 cluster
// states non-zero the segment text overflowed, longer state labels didn't
// fit, and naming one outdated addon ("metrics-server and 49 more") told
// you nothing useful. WQ-2's fix: the Clusters and Applications segments
// become a compact donut chart (breakdown on hover/aria, not in text); the
// third segment becomes a bare clickable count that opens the version
// matrix already filtered. It still states facts — no severity logic, no
// settling window. That stays exactly where it lives today (the Needs
// Attention layer). Walk day 5: that third segment's count changed meaning
// from "behind the newest version seen upstream" to "behind this install's
// own catalog version" — see the summarizeBehindCatalog comment below for
// why. S4 (walk day 5 ride-along): the total used to float next to the
// legend as its own bold number + word ("2 clusters"); it's now just
// another row in the SAME legend list (DistributionPie's showTotalRow), a
// neutral gray dot + "total" + the count — one style for every row, no
// special-cased number.

// --- Behind-catalog summary (walk day 5 finding) ---
//
// The dashboard used to count deployments behind the newest version SEEN
// UPSTREAM (`row.newest_available`, the freshness scheduler's opinion).
// The maintainer's verdict: that number is trivia — the admin chose their
// version on purpose and already knows something newer exists somewhere.
// What's actually useful is whether a running application has fallen
// behind the version THIS Sharko install's catalog says it should be on —
// that's a real drift the admin owns and can fix with one click. The wire
// already computes this per cell (`drift_from_catalog`), so the FE just
// counts it instead of re-deriving anything.
export interface BehindCatalogSummary {
  /** Deployments (addon@cluster cells) whose deployed version differs from the addon's catalog version. */
  behindCount: number;
  /** Set when the version matrix has not been read: 'checking' until the first
   * answer, 'failed' when the read did not work. Absent when it was read. In
   * either case the tile must not say "all on version". */
  status?: 'checking' | 'failed';
}

/** What the tile starts as, before the version matrix has answered. */
export const BEHIND_CATALOG_CHECKING: BehindCatalogSummary = { behindCount: 0, status: 'checking' };

/** The tile's words while the version matrix has not been read. */
export const VERSIONS_CHECKING_TEXT = 'checking...';
export const VERSIONS_NOT_CHECKED_TEXT = 'could not check';

export function summarizeBehindCatalog(matrix: VersionMatrixResponse | null): BehindCatalogSummary {
  if (matrix === null) return { behindCount: 0, status: 'failed' };
  let behindCount = 0;
  for (const row of matrix.addons ?? []) {
    for (const cell of Object.values(row.cells || {})) {
      if (isBehindCatalog(cell)) behindCount++;
    }
  }
  return { behindCount };
}

// --- Slice colors — single source of truth for every donut in the strip ---
//
// Validated against the project's data-viz palette validator, light AND
// dark mode, adjacent-pair mode (the semantics that match a ring chart —
// only touching slices need to read apart): lightness band, chroma floor,
// CVD separation, normal-vision separation, and contrast vs the card
// surface. Every entry is an explicit light + dark pair — never left to
// inherit — same discipline as the old toneClass table. "Waiting for first
// addon" isn't literal gray: plain gray fails the chroma floor (reads as
// "no color" rather than "a deliberately calm state"), so it's a muted
// blue-violet instead, tuned to still sit apart from the "connecting" blue.
// Color is never the only signal — the tooltip and aria text below always
// carry the same breakdown in words.
const SLICE_COLORS = {
  connected: 'text-[#16a34a] dark:text-[#16a34a]',
  connecting: 'text-[#3b82f6] dark:text-[#3b82f6]',
  waiting: 'text-[#7a3f9e] dark:text-[#7e4fb0]',
  notConnected: 'text-[#f59e0b] dark:text-[#d97706]',
  disconnected: 'text-[#b91c1c] dark:text-[#b91c1c]',
  unknown: 'text-[#64748b] dark:text-[#94a3b8]',
  healthy: 'text-[#16a34a] dark:text-[#16a34a]',
  notHealthy: 'text-[#b91c1c] dark:text-[#b91c1c]',
} as const;

// Row hrefs (S5, scale-walk) — the legend rows click through to a
// pre-filtered view instead of just sitting there as a static breakdown.
// "connecting" and "waiting" have no matching Clusters-page filter, so
// they stay plain, non-interactive rows (DistributionPie only links a row
// when its slice carries an `href`). ?status= values match ClustersOverview's
// existing StatusFilter — do not rename them.
function clusterSlices(c: DashboardStats['clusters']): DistributionSlice[] {
  return [
    { key: 'connected', value: c.connected, label: 'connected', colorClass: SLICE_COLORS.connected, href: '/clusters?status=connected' },
    { key: 'connecting', value: c.pending, label: 'connecting', colorClass: SLICE_COLORS.connecting },
    { key: 'waiting', value: c.untested, label: 'waiting for first addon', colorClass: SLICE_COLORS.waiting },
    { key: 'not-connected', value: c.missing, label: 'not connected', colorClass: SLICE_COLORS.notConnected, href: '/clusters?status=disconnected' },
    { key: 'disconnected', value: c.failed, label: 'disconnected', colorClass: SLICE_COLORS.disconnected, href: '/clusters?status=disconnected' },
    // LO-40: ArgoCD could not be asked, so these Git clusters have no known
    // state. Without this slice the pie and its total read 0.
    { key: 'unknown', value: c.unknown ?? 0, label: 'status unknown', colorClass: SLICE_COLORS.unknown, href: '/clusters' },
  ];
}

// "not healthy" deep-links with ?health=issues (query BEFORE the #hash —
// see Observability.tsx's useSearchParams comment for why the reverse
// order doesn't work) so the Health section pre-filters to problem apps.
function appSlices(total: number, healthy: number): DistributionSlice[] {
  const notHealthy = Math.max(0, total - healthy);
  return [
    { key: 'healthy', value: healthy, label: 'healthy', colorClass: SLICE_COLORS.healthy, href: '/observability#addon-health' },
    { key: 'not-healthy', value: notHealthy, label: 'not healthy', colorClass: SLICE_COLORS.notHealthy, href: '/observability?health=issues#addon-health' },
  ];
}

// Shown instead of the add-on applications pie while ArgoCD cannot be asked:
// the count the server sends then is 0, which is not a fact.
export const ADDON_APPS_UNKNOWN_TEXT = 'status unknown';

// LO-126: Sharko's own connection-check apps are not add-ons. Both the
// Dashboard tile and Observability leave them out of the add-on app count.
export const ADDON_APPS_HINT =
  "Counts the add-on applications on your clusters. Sharko's own connection checks are not counted.";

// --- Pie (maintainer's middle-size lock, #685) ---
//
// Was a hand-tuned 92px pie built directly in this file; now the shared
// `DistributionPie` (also used by Observability's HealthDistributionSection
// / SyncDistributionSection) at the shared 160px middle size. Colors are
// still the exact SLICE_COLORS values shipped in #676 — DistributionPie's
// Cell still takes `fill="currentColor"` plus these light+dark Tailwind
// text-color classes, so nothing about the palette (including the muted
// blue-violet "waiting" state) changes between modes.
const PIE_SIZE = DISTRIBUTION_PIE_SIZE;
const PIE_CONTAINER_HEIGHT = PIE_SIZE + 38;

interface SegmentProps {
  onClick: () => void;
  testId: string;
  ariaLabel: string;
  // Honest-titles fix (walk day 5 finding): the maintainer's verdict on
  // the old strip was "not clear they are for addons at all" — a segment
  // with just a number and a pie doesn't say what it's counting. Every
  // segment now carries a short, plain caption above its content saying
  // what it measures — which ones are about managed CLUSTERS and which
  // are about ADDON applications/versions.
  title: string;
  /** Hover text for the caption: what the segment does and does not count. */
  hint?: string;
  children: ReactNode;
}

// S5 (scale-walk): the clusters and applications segments now nest real
// legend-row <Link>s (DistributionPie's opt-in href), and a <button> may
// not contain other interactive content (invalid HTML, and confusing for
// screen readers) — so Segment is a div with role="button" instead of a
// native button, with the same click + Enter/Space activation. Row links
// stop propagation on their own click (DistributionPie), so they navigate
// on their own without also firing this whole-segment handler.
function Segment({ onClick, testId, ariaLabel, title, hint, children }: SegmentProps) {
  return (
    <div
      role="button"
      tabIndex={0}
      onClick={onClick}
      onKeyDown={(e) => {
        // Only the segment itself activates it. A key pressed on the info
        // button or a legend link inside must do its own thing.
        if (e.target !== e.currentTarget) return
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault()
          onClick()
        }
      }}
      data-testid={testId}
      aria-label={ariaLabel}
      style={{ minHeight: PIE_CONTAINER_HEIGHT }}
      className="flex flex-1 min-w-[300px] cursor-pointer flex-col justify-center gap-1.5 border-b border-border px-5 py-3 text-left transition-colors hover:bg-muted/60 sm:border-b-0 sm:border-r sm:last:border-r-0"
    >
      <span className="flex items-center gap-1.5">
        <span
          data-testid={`${testId}-title`}
          title={hint}
          className="text-xs font-semibold uppercase tracking-wide text-muted-foreground"
        >
          {title}
        </span>
        {hint && <InfoHint text={hint} label="What does this count?" />}
      </span>
      <div className="flex items-center gap-3">{children}</div>
    </div>
  );
}

// Behind-catalog segment — a number, not a chart (walk finding: naming one
// outdated addon told you nothing useful; the fix is a bare count that
// opens the already-filtered matrix, not a longer sentence). Short form
// here; the full sentence is the title attribute (hover) so the segment
// stays a one-line read.
function BehindCatalogSegmentContent({
  behindCatalog,
  notLoadedCount,
}: {
  behindCatalog: BehindCatalogSummary;
  notLoadedCount: number;
}) {
  const { behindCount, status } = behindCatalog;
  if (status) {
    // The version matrix has not been read, so "all on version" would be a
    // guess. Say so instead. A count of apps that could not load their
    // version, if we have one, is still true and goes first.
    const text = status === 'checking' ? VERSIONS_CHECKING_TEXT : VERSIONS_NOT_CHECKED_TEXT;
    return (
      <span
        className="text-base font-medium text-muted-foreground"
        data-testid="fleet-strip-versions-unchecked"
      >
        {notLoadedCount > 0 ? `${notLoadedCount} could not load, ` : ''}
        {text}
      </span>
    );
  }
  if (notLoadedCount > 0) {
    // LO-39: ArgoCD cannot load the version Git asks for, so "all on
    // version" would be false.
    const behindPart = behindCount > 0 ? `${behindCount} behind, ` : '';
    return (
      <span
        className="text-base font-semibold text-amber-700 dark:text-amber-400"
        title={`${notLoadedCount} application${notLoadedCount === 1 ? '' : 's'} could not load the version Git asks for.`}
        data-testid="fleet-strip-not-loaded"
      >
        {behindPart}
        {notLoadedCount} could not load
      </span>
    );
  }
  if (behindCount === 0) {
    return (
      <span
        className="text-base font-medium text-muted-foreground"
        title="All applications are on their addon's version."
      >
        all on version
      </span>
    );
  }
  return (
    <span
      className="text-base font-semibold text-amber-700 dark:text-amber-400"
      title={`${behindCount} application${behindCount === 1 ? '' : 's'} behind their addon's version.`}
    >
      {behindCount} behind
    </span>
  );
}

export interface FleetStatusStripProps {
  clusters: DashboardStats['clusters'];
  appsTotal: number;
  appsHealthy: number;
  behindCatalog: BehindCatalogSummary;
  /** Apps whose asked-for version ArgoCD could not load (LO-39). */
  versionNotLoadedCount?: number;
  /** True while ArgoCD cannot be asked: the app numbers are then not facts. */
  appsStatusUnknown?: boolean;
}

export function FleetStatusStrip({ clusters, appsTotal, appsHealthy, behindCatalog, versionNotLoadedCount = 0, appsStatusUnknown = false }: FleetStatusStripProps) {
  const navigate = useNavigate();
  const clusterData = clusterSlices(clusters);
  const appData = appSlices(appsTotal, appsHealthy);

  return (
    <div
      role="group"
      aria-label="Managed clusters status"
      className="flex flex-wrap overflow-hidden rounded-xl border border-border bg-card shadow-sm"
    >
      <Segment
        onClick={() => navigate('/clusters')}
        testId="fleet-strip-clusters"
        title="Managed clusters"
        ariaLabel={breakdownSentence('Clusters', clusters.total, clusterData)}
      >
        <DistributionPie
          slices={clusterData}
          ariaPrefix="Clusters"
          size={PIE_SIZE}
          showTotalRow
          totalHref="/clusters"
          testId="fleet-strip-pie"
          legendTestId="fleet-strip-legend"
        />
      </Segment>
      <Segment
        onClick={() => navigate('/observability#addon-health')}
        testId="fleet-strip-applications"
        title="Addon applications"
        hint={ADDON_APPS_HINT}
        ariaLabel={appsStatusUnknown ? `Applications: ${ADDON_APPS_UNKNOWN_TEXT}` : breakdownSentence('Applications', appsTotal, appData)}
      >
        {appsStatusUnknown ? (
          <span
            className="text-base font-medium text-muted-foreground"
            data-testid="fleet-strip-applications-unknown"
          >
            {ADDON_APPS_UNKNOWN_TEXT}
          </span>
        ) : (
          <DistributionPie
            slices={appData}
            ariaPrefix="Applications"
            size={PIE_SIZE}
            showTotalRow
            totalHref="/observability#addon-health"
            testId="fleet-strip-pie"
            legendTestId="fleet-strip-legend"
          />
        )}
      </Segment>
      <Segment
        onClick={() => navigate('/version-matrix?view=matrix&filter=behind-catalog')}
        testId="fleet-strip-upgrades"
        title="Addon versions"
        ariaLabel="Addon versions behind the catalog"
      >
        <span className="text-muted-foreground [&_svg]:h-4 [&_svg]:w-4">
          <ArrowUpCircle />
        </span>
        <BehindCatalogSegmentContent behindCatalog={behindCatalog} notLoadedCount={versionNotLoadedCount} />
      </Segment>
    </div>
  );
}
