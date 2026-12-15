import { useCallback, useEffect, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { RefreshCw, Sparkles } from 'lucide-react'
import { api, fetchTrackedPRs } from '@/services/api'
import type {
  CatalogCategory,
  CatalogCuratedBy,
  CatalogEntry,
  CatalogFreshnessResponse,
  CatalogSourceRecord,
} from '@/services/models'
import { LoadingState } from '@/components/LoadingState'
import { ErrorState } from '@/components/ErrorState'
import { MarketplaceCard } from '@/components/MarketplaceCard'
import {
  MarketplaceFilters,
  type MarketplaceFiltersValue,
  type ScoreTierFilter,
} from '@/components/MarketplaceFilters'
import { relativeTime } from '@/lib/time'
/**
 * Curated-only filterable grid. Cards navigate to the in-page detail view
 * (?mp_addon=<name>), which the parent MarketplaceTab renders as a full-tab
 * replacement.
 *
 * URL state contract (deep-link safe):
 *   ?mp_q=<text>            search box
 *   ?mp_cat=a,b             category multi-select
 *   ?mp_curated=a,b         curated_by multi-select
 *   ?mp_lic=a,b             license multi-select
 *   ?mp_tier=any|strong|moderate|weak|unknown   OpenSSF tier
 *   ?mp_signed=1            show only cosign-verified entries
 */

const VALID_TIERS: ScoreTierFilter[] = [
  'any',
  'strong',
  'moderate',
  'weak',
  'unknown',
]

const TIER_TO_MIN_SCORE: Record<ScoreTierFilter, number> = {
  any: 0,
  strong: 8,
  moderate: 5,
  weak: 0,
  unknown: 0,
}

function parseList(raw: string | null): string[] {
  if (!raw) return []
  return raw
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)
}

function parseFilters(params: URLSearchParams): MarketplaceFiltersValue {
  const tier = (params.get('mp_tier') ?? 'any') as ScoreTierFilter
  return {
    q: params.get('mp_q') ?? '',
    categories: parseList(params.get('mp_cat')) as CatalogCategory[],
    curatedBy: parseList(params.get('mp_curated')) as CatalogCuratedBy[],
    licenses: parseList(params.get('mp_lic')),
    scoreTier: VALID_TIERS.includes(tier) ? tier : 'any',
    signedOnly: params.get('mp_signed') === '1',
  }
}

function writeFilters(
  current: URLSearchParams,
  next: MarketplaceFiltersValue,
): URLSearchParams {
  const out = new URLSearchParams(current.toString())
  if (next.q) out.set('mp_q', next.q)
  else out.delete('mp_q')
  if (next.categories.length > 0) out.set('mp_cat', next.categories.join(','))
  else out.delete('mp_cat')
  if (next.curatedBy.length > 0) out.set('mp_curated', next.curatedBy.join(','))
  else out.delete('mp_curated')
  if (next.licenses.length > 0) out.set('mp_lic', next.licenses.join(','))
  else out.delete('mp_lic')
  if (next.scoreTier !== 'any') out.set('mp_tier', next.scoreTier)
  else out.delete('mp_tier')
  if (next.signedOnly) out.set('mp_signed', '1')
  else out.delete('mp_signed')
  return out
}

function matchesScoreTier(
  entry: CatalogEntry,
  tier: ScoreTierFilter,
): boolean {
  if (tier === 'any') return true
  const score = entry.security_score
  const isUnknown = score === 'unknown' || score === undefined
  if (tier === 'unknown') return isUnknown
  if (isUnknown) return false
  const numeric = typeof score === 'number' ? score : Number(score)
  if (Number.isNaN(numeric)) return false
  switch (tier) {
    case 'strong':
      return numeric >= TIER_TO_MIN_SCORE.strong
    case 'moderate':
      return numeric >= TIER_TO_MIN_SCORE.moderate && numeric < TIER_TO_MIN_SCORE.strong
    case 'weak':
      return numeric < TIER_TO_MIN_SCORE.moderate
    default:
      return true
  }
}

/** How often the list is read again while signatures are still being checked. */
export const SIGNATURE_RECHECK_MS = 10_000

export function MarketplaceBrowseTab() {
  const [searchParams, setSearchParams] = useSearchParams()

  const [entries, setEntries] = useState<CatalogEntry[] | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  // True while the server is still checking signatures after startup. While
  // it is, the list is read again every SIGNATURE_RECHECK_MS so the "Signed
  // only" count fills in without a page reload.
  const [signaturesChecking, setSignaturesChecking] = useState(false)
  const [recheckRound, setRecheckRound] = useState(0)

  // The user's installed catalog so each card can show an "in your catalog"
  // badge + flip its click affordance to "View in your catalog" →
  // AddonDetail. Failure is non-fatal — cards fall back to the default
  // "Configure" behaviour.
  const [installedNames, setInstalledNames] = useState<Set<string>>(new Set())

  // Per-source metadata (last_fetched / status) for the SourceBadge tooltip.
  // One fetch at the tab level — cards look up their record by URL.
  // Non-fatal on failure; tiles still render their badge, just without a
  // last-fetched line.
  const [sources, setSources] = useState<CatalogSourceRecord[]>([])

  const filters = useMemo(() => parseFilters(searchParams), [searchParams])
  const setFilters = useCallback(
    (next: MarketplaceFiltersValue) => {
      setSearchParams(writeFilters(searchParams, next), { replace: true })
    },
    [searchParams, setSearchParams],
  )

  useEffect(() => {
    let cancelled = false
    setLoading(true)
    setError(null)
    api
      .listCuratedCatalog()
      .then((resp) => {
        if (!cancelled) {
          setEntries(resp.addons)
          setSignaturesChecking(resp.signatures_checking === true)
        }
      })
      .catch((e: unknown) => {
        if (!cancelled) {
          setError(e instanceof Error ? e.message : 'Failed to load catalog')
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [])

  // While signatures are still being checked, read the list again now and
  // then. A failed read just waits for the next round.
  useEffect(() => {
    if (!signaturesChecking) return
    let cancelled = false
    const timer = setTimeout(() => {
      api
        .listCuratedCatalog()
        .then((resp) => {
          if (cancelled) return
          setEntries(resp.addons)
          setSignaturesChecking(resp.signatures_checking === true)
        })
        .catch(() => {})
        .finally(() => {
          if (!cancelled) setRecheckRound((n) => n + 1)
        })
    }, SIGNATURE_RECHECK_MS)
    return () => {
      cancelled = true
      clearTimeout(timer)
    }
  }, [signaturesChecking, recheckRound])

  // Pull the user's installed-addon list once on mount. Lower-cased compare
  // to match catalog-name conventions (same approach as the duplicate
  // guard on the add-addon path).
  useEffect(() => {
    let cancelled = false
    api
      .getAddonCatalog()
      .then((resp) => {
        if (cancelled) return
        const names = new Set(
          resp.addons.map((a) => a.addon_name.trim().toLowerCase()),
        )
        setInstalledNames(names)
      })
      .catch(() => {
        // Non-fatal — cards just won't show the "in your catalog" badge.
        if (!cancelled) setInstalledNames(new Set())
      })
    return () => {
      cancelled = true
    }
  }, [])

  // v4 walk-findings W2, item 5 — addon names with an open catalog-add PR,
  // so tiles can show "Pending" instead of offering a duplicate add.
  const [pendingNames, setPendingNames] = useState<Set<string>>(new Set())
  useEffect(() => {
    let cancelled = false
    fetchTrackedPRs({ status: 'open', operation: 'catalog-add,catalog-add-enable' })
      .then((resp) => {
        if (cancelled) return
        const names = new Set(
          (resp.prs ?? [])
            .map((pr) => pr.addon?.trim().toLowerCase())
            .filter((n): n is string => !!n),
        )
        setPendingNames(names)
      })
      .catch(() => {
        // Non-fatal — cards just won't show the "Pending" badge.
        if (!cancelled) setPendingNames(new Set())
      })
    return () => {
      cancelled = true
    }
  }, [])

  // Pull the configured catalog sources once so every tile can look up its
  // matching record by URL. Non-fatal — tiles still render. Defensive —
  // older test fixtures may not mock listCatalogSources.
  useEffect(() => {
    if (typeof api.listCatalogSources !== 'function') return
    let cancelled = false
    api
      .listCatalogSources()
      .then((resp) => {
        if (!cancelled) setSources(resp ?? [])
      })
      .catch(() => {
        if (!cancelled) setSources([])
      })
    return () => {
      cancelled = true
    }
  }, [])

  // v4 wave 1 Story 3.4 — catalog-wide "last checked" line. Non-fatal on
  // failure (older backends without the endpoint, or a server that hasn't
  // wired the freshness scheduler) — the grid renders regardless; the
  // caller just never sees the "Last checked" line.
  const [freshness, setFreshness] = useState<CatalogFreshnessResponse | null>(
    null,
  )
  const [refreshingFreshness, setRefreshingFreshness] = useState(false)

  const loadFreshness = useCallback(() => {
    if (typeof api.getCatalogFreshness !== 'function') return
    api
      .getCatalogFreshness()
      .then((resp) => setFreshness(resp))
      .catch(() => setFreshness(null))
  }, [])

  useEffect(() => {
    loadFreshness()
  }, [loadFreshness])

  const handleRefreshFreshness = useCallback(async () => {
    if (typeof api.refreshCatalogFreshness !== 'function') return
    setRefreshingFreshness(true)
    try {
      await api.refreshCatalogFreshness()
      // The refresh runs in the background on the server (non-blocking, a
      // full pass over the catalog can take a while) — a short delay before
      // re-polling gives the earliest addons in the pass a chance to land
      // before we ask again. The timestamp will keep catching up on any
      // later mount/navigation regardless.
      setTimeout(loadFreshness, 1500)
    } finally {
      setRefreshingFreshness(false)
    }
  }, [loadFreshness])

  const sourceByURL = useMemo(
    () => Object.fromEntries(sources.map((s) => [s.url, s])),
    [sources],
  )

  // useMemo, not a plain `?? []` — that literal creates a new array
  // reference every render whenever entries is null, which would make
  // availableLicenses below recompute on every render even though nothing
  // actually changed.
  const allEntries = useMemo(() => entries ?? [], [entries])
  const availableLicenses = useMemo(() => {
    const set = new Set<string>()
    for (const e of allEntries) set.add(e.license)
    return Array.from(set).sort((a, b) => a.localeCompare(b))
  }, [allEntries])

  const filtered = useMemo(() => {
    if (!entries) return []
    const q = filters.q.trim().toLowerCase()
    return entries.filter((e) => {
      if (e.deprecated && !q) return false
      if (filters.categories.length > 0 && !filters.categories.includes(e.category)) {
        return false
      }
      if (filters.curatedBy.length > 0) {
        for (const c of filters.curatedBy) {
          if (!e.curated_by.includes(c)) return false
        }
      }
      if (filters.licenses.length > 0 && !filters.licenses.includes(e.license)) {
        return false
      }
      if (!matchesScoreTier(e, filters.scoreTier)) return false
      // "Signed only" pseudo-filter: keep only entries the backend has
      // marked verified=true (cosign-keyless signature accepted by the
      // configured trust policy). API responses that omit `verified` are
      // treated as unsigned.
      if (filters.signedOnly && e.verified !== true) return false
      if (q) {
        const hay = [
          e.name,
          e.description,
          ...(e.maintainers ?? []),
          e.chart,
        ]
          .join(' ')
          .toLowerCase()
        if (!hay.includes(q)) return false
      }
      return true
    })
  }, [entries, filters])

  if (loading) {
    return <LoadingState message="Loading curated marketplace…" />
  }
  if (error) {
    return <ErrorState message={error} />
  }
  if (!entries || entries.length === 0) {
    return (
      <div className="rounded-lg border border-teal-200 bg-teal-50 p-6 text-center text-sm text-teal-700 dark:border-teal-700 dark:bg-teal-900/30 dark:text-teal-400">
        The curated catalog is empty.
      </div>
    )
  }

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-[18rem_1fr]">
      <MarketplaceFilters
        value={filters}
        onChange={setFilters}
        availableLicenses={availableLicenses}
        catalogEntries={allEntries}
        signaturesChecking={signaturesChecking}
      />

      <section aria-label="Marketplace results" className="flex min-w-0 flex-col gap-3">
        <header className="flex items-center justify-between gap-2">
          <p className="text-sm text-[#2a5a7a] dark:text-gray-400">
            <Sparkles className="mr-1 inline h-4 w-4 text-teal-600" aria-hidden="true" />
            Showing <strong className="text-[#0a2a4a] dark:text-gray-100">{filtered.length}</strong>{' '}
            of {entries.length} curated addons
          </p>

          {/* v4 wave 1 Story 3.4 — catalog-wide "last checked". Silently
              omitted when the backend hasn't wired the freshness scheduler
              (freshness === null or enabled === false), matching the
              non-fatal pattern the sources fetch above already uses. */}
          {freshness?.enabled && (
            <p
              className="flex shrink-0 items-center gap-2 text-xs text-[#5a8aaa] dark:text-gray-500"
              title={
                freshness.last_run
                  ? new Date(freshness.last_run).toLocaleString()
                  : undefined
              }
            >
              <span>
                {freshness.last_run
                  ? `Last checked: ${relativeTime(freshness.last_run)}`
                  : 'Last checked: not yet'}
              </span>
              <button
                type="button"
                onClick={() => void handleRefreshFreshness()}
                disabled={refreshingFreshness}
                className="flex items-center gap-1 rounded border border-[#c0ddf0] px-1.5 py-0.5 text-[#3a6a8a] transition-colors hover:bg-[#eaf4ff] disabled:opacity-50 dark:border-gray-700 dark:text-gray-400 dark:hover:bg-gray-800"
              >
                <RefreshCw
                  className={`h-3 w-3 ${refreshingFreshness ? 'animate-spin' : ''}`}
                  aria-hidden="true"
                />
                Refresh
              </button>
            </p>
          )}
        </header>

        {filtered.length === 0 ? (
          <div
            role="status"
            className="rounded-lg border border-teal-200 bg-teal-50 p-6 text-center text-sm text-teal-700 dark:border-teal-700 dark:bg-teal-900/30 dark:text-teal-400"
          >
            No addons match the current filters. Try clearing one or two filters
            from the sidebar.
          </div>
        ) : (
          <ul
            role="list"
            className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-3"
          >
            {filtered.map((entry) => (
              <li key={entry.name} className="flex">
                <MarketplaceCard
                  entry={entry}
                  inCatalog={installedNames.has(entry.name.trim().toLowerCase())}
                  pending={pendingNames.has(entry.name.trim().toLowerCase())}
                  sourceRecord={sourceByURL[entry.source ?? 'embedded']}
                />
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  )
}

export default MarketplaceBrowseTab
