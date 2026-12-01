// ConnectionReconciliationView — Story 2+3 of the connection-reconciliation
// epic: the cluster connection page as a GitOps reconciliation view, the way
// an ArgoCD Application detail page reads, for a resource reconciled by
// Sharko.
//
// ONE read: GET /clusters/{name}/connection-reconciliation (plus the
// existing audit fetch for the activity feed). The server owns every verdict
// and every promise — this file renders the server's sentences VERBATIM and
// computes none of its own. In particular:
//   - The synchronization invariant (synced ⇒ verification full) is enforced
//     in the API builder. This page renders the combination it is given.
//   - plan.automatic is the ONLY automatic-fix promise on the page. There is
//     no UI-computed "Sharko will fix this …" promise anywhere, in any
//     wording — the ban is on the browser writing one at all, not on the one
//     phrasing it happened to use first.
//   - Actions render BESIDE the condition or drift group they resolve,
//     driven by plan.action. There is no permanent row of write buttons; a
//     healthy connection shows no repair action at all.
//   - During an in-flight request the INITIATING control says Checking… /
//     Applying… / Repairing… — request-local only, gone on completion, never
//     persisted or inferred anywhere else (product ruling 4).
//
// SECURITY RULES (binding): a sensitive drift entry arrives as path + status
// + sensitive:true and NOTHING else — both sides render the fixed text
// "<redacted>", the same fixed text every time, never a mask whose length
// hints at the value. No secret value, hash, length, fragment or encoding
// exists anywhere in the response, so there is nothing here to leak.

import { useContext, useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import {
  AlertTriangle,
  CheckCircle,
  ChevronDown,
  ChevronRight,
  Loader2,
  Lock,
  OctagonX,
  RefreshCw,
  RotateCcw,
  Wrench,
} from 'lucide-react'
import { api, fetchAuditLog, ApiError } from '@/services/api'
import type { AuditEntry, ConnectionReconciliation } from '@/services/models'
import { CREDS_SOURCE_EKS_TOKEN } from '@/services/models'
import { CONNECTION_SENTENCES } from '@/generated/connection-sentences'
import { CONNECTION_HEALTH_WORDS, connectionHealthWord } from './connectionHealthWords'
import { AuthContext } from '@/hooks/useAuth'
import { ConfirmationModal } from '@/components/ConfirmationModal'
import { showToast } from '@/components/ToastNotification'
import { TimeChip } from '@/components/resource/TimeChip'
import { TakeoverDialog } from '@/components/TakeoverDialog'
import { ArgoCDTokenRefusedNote } from '@/components/ArgoCDTokenRefusedNote'
import {
  ACTIVITY_EMPTY_SENTENCE,
  ACTIVITY_FETCH_LIMIT,
  mapActivityEntries,
  NO_CHANGES_MADE,
  RECENT_ACTIVITY_LABEL,
  type ActivityFeedItem,
} from './connectionActivity'

// ─────────────────────────────────────────────────────────────────────────────
// There are no headline or qualifier constants in this file (story P5).
//
// Twelve HEADLINE_* and three QUALIFIER_* constants used to sit here, each
// one a hand-typed copy of a sentence the server authors. No shipped code
// path read a single one of them: the server sends sync.headline and
// sync.qualifier and this page renders those verbatim, so the constants
// existed only for the test file to import as its expected values. That is a
// copy of server wording living in shipped browser code — it drifts silently
// the moment the Go sentence is reworded, and nothing goes red.
//
// They are DELETED rather than replaced with generated imports. Shipped code
// that renders what it received needs no copy of the words at all, and a
// generated import here would still put 15 server sentences in the shipped
// bundle for no rendering purpose. The test now reads the same values out of
// ui/src/generated/connection-sentences.ts, which cmd/gen-connection-sentences
// writes from the Go catalog and CI's "Connection Sentences Up To Date" job
// keeps honest.
//
// The sync headline names its scope (product correction 4): bare "Synced"
// never renders for any connection whose full owned scope was not verified.
// That rule is enforced server-side, in the canonical core.
// ─────────────────────────────────────────────────────────────────────────────

/**
 * The health words, and the lookup that reads them.
 *
 * ONE TABLE FOR BOTH SURFACES, and it is not this file's. This page and the
 * fleet list each used to hold their own copy of the same four words and
 * their own copy of the same lookup, held together by a comment in each file
 * saying they agreed. Nothing enforced it, and the tests pinned the two
 * tables separately — so an edit to either one alone would have left the
 * same connection reading one word in the list and another on this page,
 * with everything green. The table moved to ./connectionHealthWords, which
 * is now the only place either word is written down.
 *
 * The names stay: this page has said HEALTH_WORDS / healthWordFor since B13
 * and its tests import them by those names, so the re-export keeps the
 * page's own vocabulary while removing the second copy.
 */
export const HEALTH_WORDS = CONNECTION_HEALTH_WORDS
export const healthWordFor = connectionHealthWord

/** The calm access sentence a viewer sees — the reconciliation read needs operator access. */
export const RECONCILIATION_NEEDS_OPERATOR = 'Reading this connection needs operator access.'

/** The fixed redaction text for sensitive drift, both sides, every time. */
const REDACTED_TEXT = '<redacted>'

/**
 * What stays untouched whenever anything on this page writes — a scope
 * statement, not a promise of any automatic fix.
 *
 * BROWSER-AUTHORED, and that is a known gap, not a design choice. Every other
 * sentence in the plan section comes down from the server; this one is
 * composed here, so it is the browser stating a promise about Sharko's write
 * behaviour. It renders only where the server's own plan says a write is
 * coming (see planDescribesAWrite in the view) so it can never be a claim
 * with nothing behind it, but the real fix is a `plan.preserved` string on
 * connectionReconciliationPlan, written next to the plan's other fixed
 * sentences in internal/api/connection_reconciliation.go.
 */
export const PLAN_UNTOUCHED_SENTENCE = 'Foreign labels, other annotations and other data keys are never touched.'

/**
 * B7: the three labels the plan's sentences render under. They are HEADINGS
 * over the server's own text — the browser never rewrites, merges or
 * paraphrases what the server returned, it only says which of the three
 * kinds each returned sentence is.
 */
export const PLAN_LABEL_AUTOMATIC = 'Automatic'
export const PLAN_LABEL_REQUIRES_APPROVAL = 'Requires approval'
export const PLAN_LABEL_PRESERVED = 'Preserved'

/** The documented migration path for a legacy inline credential (Story 4 publishes the page at this stable path). */
export const MIGRATE_CREDENTIALS_DOC_PATH = '/operator/migrate-inline-credentials/'
// The site serves under /en/latest/ (readthedocs language/version prefix) —
// the unprefixed form of a published page hard-404s. Same prefix every other
// UI doc link uses (AuditViewer, ClusterIdentityPanel,
// PerClusterAddonOverridesEditor).
export const MIGRATE_CREDENTIALS_DOC_URL = `https://sharko.readthedocs.io/en/latest${MIGRATE_CREDENTIALS_DOC_PATH}`
export const MIGRATE_CREDENTIALS_LINK_LABEL = 'How to move this credential to a supported provider'

/**
 * (B13 item 6) The one name for "run the check for this connection now",
 * used by the page's own check button and by the button offered when the
 * endpoint refused. The refusal button used to read "Try again", which is a
 * different name for the identical action.
 */
export const CHECK_NOW_LABEL = 'Check now'

/** Existing action names — unchanged by this redesign. */
export const ACTION_REPAIR_CONNECTION = 'Repair connection'
export const ACTION_REFRESH_EKS_CONNECTION = 'Refresh EKS connection'
export const ACTION_SYNC_ADDON_LABELS = 'Sync addon labels'
export const ACTION_TAKE_OWNERSHIP = 'Take ownership'

// Human labels for the condition ids (ruling 5's fixed vocabulary). Only ids
// present in the server's conditions[] array ever render — no invented steps.
const CONDITION_LABELS: Record<string, string> = {
  git_definition: 'Git definition',
  credential_reference: 'Credential reference',
  ownership: 'Ownership',
  live_secret: 'Live Secret',
  comparison: 'Comparison',
  argocd_connection: 'ArgoCD connection',
  approval: 'Approval',
}

/**
 * Which management modes the server can ONLY reach by really classifying this
 * connection, and which ones it also hands out as a default when it could not.
 *
 * This is the whole basis of the F7 exception below, so it is written down as
 * typed state and not guessed from the names. Read off the server at the
 * commit this page is built against (internal/api/connection_reconciliation.go
 * managementModeFor, internal/connectioncompare/mode.go Classify):
 *
 *  - foreign_owned — only ever returned from Classify's first rule, which
 *    fires on the live Secret's ownership label naming another tool. No
 *    fallback and no not-checked path can produce it: knowing somebody else
 *    owns the Secret requires having read it.
 *  - self_managed — only ever returned from Classify's self-managed or adopted
 *    rules, off the git record's connectionManagedBy or the live Secret's
 *    adopted marker. Never a fallback value either.
 *  - legacy_inline and sharko_managed — returned by real classification AND by
 *    managementModeFor's fallback, which runs when a check failed before any
 *    classification happened and picks legacy_inline from the recorded
 *    credential source, sharko_managed otherwise. On a failed check either of
 *    them may be nothing more than that default.
 *
 * A Record over the union rather than a list: adding a fifth management mode
 * to the wire type is then a compile error here, not a silent false.
 */
const MODE_IS_CLASSIFIED: Record<ConnectionReconciliation['management_mode'], boolean> = {
  foreign_owned: true,
  self_managed: true,
  legacy_inline: false,
  sharko_managed: false,
}

/**
 * The mark in front of the "N checks passed" line. A green tick says the page
 * is fine. When the main check did not finish, that line also says so, so the
 * mark is amber: a green tick next to "the check did not finish" contradicts
 * itself (LO-63).
 */
function RoutineChecksIcon({ checkFailed }: { checkFailed: boolean }) {
  if (checkFailed) {
    return (
      <AlertTriangle
        className="h-4 w-4 text-amber-600 dark:text-amber-400"
        aria-hidden="true"
        data-testid="recon-routine-icon-unfinished"
      />
    )
  }
  return (
    <CheckCircle
      className="h-4 w-4 text-green-600 dark:text-green-500"
      aria-hidden="true"
      data-testid="recon-routine-icon-ok"
    />
  )
}

/**
 * The one line the folded routine successes render as.
 *
 * ONE FUNCTION FOR TWO PLACES. The collapsed button and the expanded button
 * used to carry the same expression twice, and it was a counting template with
 * a hard-coded plural noun — so the ordinary foreign-owned state, which has
 * exactly one routine condition since the ownership row was dropped, rendered
 * "All 1 checks passed." on a page a person actually walks through.
 *
 * The plural sentences are byte-for-byte what they were; only the
 * one-condition case is new.
 *
 * ZERO, TOO. `routineChecksSummary(0, true)` returned "All 0 checks passed."
 * — a claim that checks ran and passed, on a page where nothing ran. It is
 * the exact sibling of the "All 1 checks passed." defect above, left behind
 * because both render sites happen to sit behind `routineConditions.length >
 * 0` today. That guard is one edit away from not being there, which is the
 * same distance the plural noun was. A function that can only be called
 * correctly is not fixed; this one is total.
 */
export function routineChecksSummary(count: number, allConditionsOK: boolean, checkFinished = true): string {
  if (count <= 0) return 'No routine checks.'
  // The main check did not finish (for example Sharko could not read the
  // login it keeps in the secrets store). "All 6 checks passed" would then
  // be false on the same screen as the sentence saying it did not finish,
  // so the sentence says what is true: the small ones passed, the check did
  // not finish. The second sentence is the server's own (generated).
  if (!checkFinished) {
    const passed = count === 1 ? '1 other check passed.' : `${count} other checks passed.`
    return `${passed} ${CONNECTION_SENTENCES.condCheckDidNotFinish}`
  }
  if (count === 1) return '1 check passed.'
  return allConditionsOK ? `All ${count} checks passed.` : `${count} checks passed.`
}

// ─────────────────────────────────────────────────────────────────────────────
// Display mapping. There is NO headline or qualifier mapping here anymore.
//
// B5, the product owner's ruling: "The fleet and detail page must derive
// their state from the same canonical reconciliation semantics. Do not
// maintain a second legacy vocabulary or duplicate status derivation in the
// browser."
//
// reconSyncHeadline and reconSyncQualifier used to live right here and
// compute the page's leading words from sync.state, management_mode and the
// conditions array. They are DELETED. The same words are now produced once,
// server-side (internal/api/connection_canonical.go), and arrive as
// sync.headline and sync.qualifier — which the fleet row renders too, so the
// two surfaces cannot phrase one connection differently. This page renders
// them verbatim.
//
// The HEADLINE_* / QUALIFIER_* constants that survived that deletion as the
// tests' expected values are gone too (story P5) — see the note at the top
// of this file. The expectations now come from the generated contract, so
// nothing in this file holds a copy of a server sentence.
// ─────────────────────────────────────────────────────────────────────────────

/**
 * Which condition an offered action renders beside (the section it
 * resolves). null → the action renders in the plan section instead.
 * sync_addon_labels is special-cased: it resolves the addon-assignments
 * drift group and renders there.
 */
export function actionTargetConditionId(view: ConnectionReconciliation): string | null {
  const has = (id: string) => view.conditions.some((c) => c.id === id)
  switch (view.plan.action) {
    case 'repair_connection':
      if (has('approval')) return 'approval'
      if (has('comparison')) return 'comparison'
      if (has('credential_reference')) return 'credential_reference'
      return null
    case 'take_over':
      return has('ownership') ? 'ownership' : null
    case 'migrate_credentials':
      return has('credential_reference') ? 'credential_reference' : null
    default:
      return null
  }
}

/** Human label first, raw path secondary — the drift tables lead with this. */
export function humanFieldLabel(path: string): string {
  switch (path) {
    case 'data.server':
      return 'API server address'
    case 'data.name':
      return 'Connection name'
    case 'data.config':
      return 'Credential material'
    case 'metadata.name':
      return 'Secret name'
    case 'metadata.namespace':
      return 'Namespace'
    case 'type':
      return 'Secret type'
  }
  const label = path.match(/^metadata\.labels\[(.+)\]$/)
  if (label) return `Label "${label[1]}"`
  const ann = path.match(/^metadata\.annotations\[(.+)\]$/)
  if (ann) return `Annotation "${ann[1]}"`
  return path
}

function shortSha(sha?: string): string {
  return sha ? sha.slice(0, 7) : ''
}

// ─────────────────────────────────────────────────────────────────────────────
// Small building blocks
// ─────────────────────────────────────────────────────────────────────────────

function ActionButton({
  onClick,
  label,
  loading,
  loadingLabel,
  icon: Icon,
  testId,
  strong,
}: {
  onClick: () => void
  label: string
  loading?: boolean
  /** Ruling 4: the request-local word the control itself shows while its request is in flight. */
  loadingLabel?: string
  icon: typeof RefreshCw
  testId: string
  strong?: boolean
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={loading}
      data-testid={testId}
      className={`inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-sm font-medium disabled:cursor-not-allowed disabled:opacity-70 ${
        strong
          ? 'border-transparent bg-teal-600 text-white hover:bg-teal-700 dark:bg-teal-700 dark:hover:bg-teal-600'
          : 'border-[#6aade0] bg-white text-[#0a3a5a] hover:bg-[#e0f0ff] dark:border-gray-600 dark:bg-gray-700 dark:text-gray-300 dark:hover:bg-gray-600'
      }`}
    >
      {loading ? <Loader2 className="h-3.5 w-3.5 animate-spin" aria-hidden="true" /> : <Icon className="h-3.5 w-3.5" aria-hidden="true" />}
      {loading && loadingLabel ? loadingLabel : label}
    </button>
  )
}

/**
 * B6: the approval condition is a POLICY GATE, not a failed health check —
 * nothing is broken, Sharko is simply waiting for a person to approve. It
 * gets the lock, in the amber "waiting on you" family, and never a red
 * failure icon. Every other condition keeps the three-way mapping.
 */
function conditionIcon(id: string, status: string) {
  if (id === 'approval') return <Lock className="h-4 w-4 shrink-0 text-amber-600 dark:text-amber-500" aria-hidden="true" />
  if (status === 'ok') return <CheckCircle className="h-4 w-4 shrink-0 text-green-600 dark:text-green-500" aria-hidden="true" />
  if (status === 'blocked') return <OctagonX className="h-4 w-4 shrink-0 text-red-600 dark:text-red-500" aria-hidden="true" />
  return <AlertTriangle className="h-4 w-4 shrink-0 text-amber-600 dark:text-amber-500" aria-hidden="true" />
}

/**
 * B6: one condition card. Attention, blocked and approval conditions render
 * through this, expanded; routine successes never do — they fold into the
 * one compact summary line instead.
 */
function ConditionCard({ cond, action }: { cond: { id: string; status: string; detail: string }; action?: ReactNode }) {
  return (
    <div
      data-testid={`recon-condition-${cond.id}`}
      data-condition-status={cond.status}
      className={`flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-card p-2.5 ${
        cond.status === 'ok' ? '' : 'ring-1 ring-amber-300 dark:ring-amber-700'
      }`}
    >
      <div className="flex min-w-0 items-start gap-2">
        {conditionIcon(cond.id, cond.status)}
        <div className="min-w-0">
          <span className="text-sm font-medium text-[#0a2a4a] dark:text-gray-200">
            {CONDITION_LABELS[cond.id] ?? cond.id.replace(/_/g, ' ')}
          </span>
          <p className="text-sm text-[#2a5a7a] dark:text-gray-400">{cond.detail}</p>
        </div>
      </div>
      {action}
    </div>
  )
}

function DriftTable({
  entries,
  sensitive,
  testId,
}: {
  entries: { path: string; status: string; expected?: string; live?: string }[]
  /** Sensitive rows have no expected/live in the response — both sides render the fixed REDACTED_TEXT. */
  sensitive?: boolean
  testId: string
}) {
  return (
    <table className="w-full text-left text-sm" data-testid={testId}>
      <thead>
        <tr className="text-[11px] uppercase tracking-wide text-[#5a8aaa] dark:text-gray-500">
          <th className="py-1 pr-3 font-medium">Field</th>
          <th className="py-1 pr-3 font-medium">Expected</th>
          <th className="py-1 pr-3 font-medium">Live</th>
          <th className="py-1 font-medium">Status</th>
        </tr>
      </thead>
      <tbody className="divide-y divide-border">
        {entries.map((entry, idx) => (
          <tr key={`${entry.path}-${idx}`}>
            <td className="py-1.5 pr-3">
              <div className="text-[#0a2a4a] dark:text-gray-200">{humanFieldLabel(entry.path)}</div>
              <div className="break-all font-mono text-[11px] text-[#5a8aaa] dark:text-gray-500">{entry.path}</div>
            </td>
            <td className="py-1.5 pr-3 font-mono text-xs text-[#0a2a4a] dark:text-gray-200">
              {sensitive ? REDACTED_TEXT : (entry.expected ?? '—')}
            </td>
            <td className="py-1.5 pr-3 font-mono text-xs text-[#0a2a4a] dark:text-gray-200">
              {sensitive ? REDACTED_TEXT : (entry.live ?? '—')}
            </td>
            <td className="py-1.5 text-xs font-medium text-amber-700 dark:text-amber-400">{entry.status}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

// ─────────────────────────────────────────────────────────────────────────────
// The view
// ─────────────────────────────────────────────────────────────────────────────

/** LO-53: how often the open connection page reads itself again. */
export const RECON_AUTO_REFRESH_MS = 60_000

export function ConnectionReconciliationView({
  cluster,
  onRequestSync,
  onChanged,
  technicalEvidenceExtra,
}: {
  cluster: string
  /** Opens the parent's existing "Sync addon labels" confirm flow. */
  onRequestSync: () => void
  /** Parent refresh after any write (repair, takeover). */
  onChanged: () => void
  /** The redacted-YAML section, rendered by the parent (it owns the live read) — shown inside collapsed Technical evidence only. */
  technicalEvidenceExtra?: ReactNode
}) {
  const auth = useContext(AuthContext)
  const isAdmin = auth?.isAdmin === true
  // The reconciliation read is operator-or-higher on the server; a viewer
  // gets the calm access sentence and no request is fired at all.
  const canRead = auth?.role === 'admin' || auth?.role === 'operator'

  const [view, setView] = useState<ConnectionReconciliation | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [attempt, setAttempt] = useState(0)

  const [activity, setActivity] = useState<ActivityFeedItem[]>([])

  const [conditionsExpanded, setConditionsExpanded] = useState(false)
  const [evidenceOpen, setEvidenceOpen] = useState(false)

  const [showRepairConfirm, setShowRepairConfirm] = useState(false)
  const [repairInProgress, setRepairInProgress] = useState(false)
  const [takeoverOpen, setTakeoverOpen] = useState(false)
  // takeoverChanged is set when the take over call came back. The page is
  // reloaded only when the window closes, so the user gets to read the
  // answer first (EP3 dry run round R: a take over now waits for its pull
  // request, and reloading straight away hid the "waiting for merge" view).
  const takeoverChanged = useRef(false)

  useEffect(() => {
    if (!canRead) return
    let cancelled = false
    setLoading(true)
    setError(null)
    api
      .getConnectionReconciliation(cluster)
      .then((result) => {
        if (!cancelled) setView(result)
      })
      .catch((err) => {
        if (!cancelled) setError(err instanceof Error ? err.message : 'The check failed.')
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [cluster, attempt, canRead])

  useEffect(() => {
    if (!canRead) return
    let cancelled = false
    // The ring-sized budget, not the server's 50-entry default — routine
    // reads must never drown the lifecycle events out of the response (see
    // ACTIVITY_FETCH_LIMIT).
    fetchAuditLog({ cluster, limit: ACTIVITY_FETCH_LIMIT })
      .then((result) => {
        if (!cancelled) setActivity(mapActivityEntries((result.entries ?? []) as AuditEntry[]))
      })
      .catch((err) => {
        // The feed is supplemental — a failed audit read never breaks the page.
        console.warn('Failed to fetch recent activity:', err)
      })
    return () => {
      cancelled = true
    }
    // view: the check writes its own activity line while it runs, so the
    // list is read again once the answer is in. Reading it only when the
    // check started could miss that line until the page was reopened.
  }, [cluster, attempt, canRead, view])

  const recheck = () => setAttempt((a) => a + 1)

  // LO-53: the page used to read once and never again, so a login that
  // stopped working changed nothing on screen until someone pressed Check.
  // Read again every minute while the page is open and in view.
  useEffect(() => {
    if (!canRead) return
    const id = setInterval(() => {
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return
      setAttempt((a) => a + 1)
    }, RECON_AUTO_REFRESH_MS)
    return () => clearInterval(id)
  }, [canRead])

  const handleRepairConfirm = async () => {
    if (!isAdmin || !view || !view.plan.reviewed_commit) return
    setShowRepairConfirm(false)
    setRepairInProgress(true)
    try {
      // The repair echoes plan.reviewed_commit — the commit the check on
      // screen was pinned to (the existing R3-4 rule), exactly as the old
      // flow sent compared_commit.
      const result = await api.repairConnection(cluster, view.plan.reviewed_commit)
      showToast(result.message, 'success')
      recheck()
      onChanged()
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        // The branch moved, or git cannot say which commit it is on. The
        // server's sentence is deliberate — show it unchanged, and never
        // auto-retry: the person decides when to check again.
        showToast(err.message, 'info')
      } else {
        showToast(err instanceof Error ? err.message : 'The repair failed.', 'error')
      }
    } finally {
      setRepairInProgress(false)
    }
  }

  if (!canRead) {
    return (
      <p className="text-sm text-[#2a5a7a] dark:text-gray-400" data-testid="recon-needs-operator">
        {RECONCILIATION_NEEDS_OPERATOR}
      </p>
    )
  }

  const checkLabel = view?.sync.checked_at ? 'Check again' : CHECK_NOW_LABEL
  const checkButton = (
    <ActionButton onClick={recheck} loading={loading} loadingLabel="Checking…" icon={RefreshCw} label={checkLabel} testId="recon-check" />
  )

  if (loading && !view) {
    return (
      <div className="space-y-2" data-testid="recon-loading">
        <p className="text-sm text-[#2a5a7a] dark:text-gray-400">Checking the connection…</p>
      </div>
    )
  }

  if (error && !view) {
    return (
      <div className="space-y-2" data-testid="recon-error">
        <p className="text-sm text-red-700 dark:text-red-400">{error}</p>
        {/* B13 item 6: "Check now" — the same name the row menu and the
            page's own check button use. This button does exactly what they
            do; a second name for one action is a second thing to learn. */}
        <ActionButton onClick={recheck} loading={loading} loadingLabel="Checking…" icon={RefreshCw} label={CHECK_NOW_LABEL} testId="recon-retry" />
      </div>
    )
  }

  if (!view) return null

  // B5: rendered VERBATIM. Both strings are produced by the one server-side
  // derivation the fleet row reads too — the browser selects nothing.
  //
  // THE ONE EXCEPTION, and it is a guard, not a derivation. A connection may
  // not be called synced unless every field inside the scope Sharko owns was
  // actually compared. The fleet row has refused a synced word at a
  // non-full verification scope since B13 (rowStatus in ManagedSecrets.tsx),
  // and this page did not — so one response could put "Connection synced" on
  // this page while the same connection's row in the list read "Not checked
  // yet". Two surfaces disagreeing about one connection is the defect this
  // whole round has been removing, and having the guard on only one of them
  // is what produced the disagreement.
  //
  // The server enforces the invariant in its canonical core and now warns
  // when it fires, so this should never run. It is here for the same reason
  // the fleet's copy is: an enforcement point is one edit away from being
  // forgotten, and the cost of being wrong is telling somebody their
  // connection is fine when nothing looked at it.
  //
  // It can only ever DOWNGRADE. It never invents a better state than the
  // server sent, and the word it falls back to is the SERVER's own
  // not-checked headline from the generated contract — not a sentence
  // written here.
  const syncedWordUnsupported = view.sync.state === 'synced' && view.sync.verification_scope !== 'full'
  const headline = syncedWordUnsupported ? CONNECTION_SENTENCES.headlineNotCheckedYet : view.sync.headline
  const qualifier = view.sync.qualifier
  const checkFailed = view.sync.state === 'unknown' && view.sync.verification_scope === 'none' && Boolean(view.sync.checked_at)
  // F7 suppresses the mode statement on a failed check, because a mode the
  // server DEFAULTED to before it classified anything is cosmetic. That is
  // right for the modes it can default to, and wrong for the two it cannot —
  // see MODE_IS_CLASSIFIED. On a foreign-owned connection whose credentials
  // backend could not be read, the blanket suppression left the reader with a
  // "Take ownership" button and no sentence anywhere saying why.
  //
  // Decided on typed state — the management mode — never by comparing this
  // sentence against another one.
  const modeStatementSuppressed = checkFailed && !MODE_IS_CLASSIFIED[view.management_mode]
  const isEKS = view.definition.credential_source_type === CREDS_SOURCE_EKS_TOKEN
  const repairLabel = isEKS ? ACTION_REFRESH_EKS_CONNECTION : ACTION_REPAIR_CONNECTION

  const repairOffered = view.plan.action === 'repair_connection' && isAdmin && Boolean(view.plan.reviewed_commit)
  const targetConditionId = actionTargetConditionId(view)

  // The one contextual action button, built once so every placement renders
  // the same control.
  const actionButtonFor = (action: string): ReactNode => {
    switch (action) {
      case 'repair_connection':
        return repairOffered ? (
          <ActionButton
            onClick={() => setShowRepairConfirm(true)}
            loading={repairInProgress}
            loadingLabel="Repairing…"
            icon={Wrench}
            label={repairLabel}
            testId="recon-action-repair"
            strong={view.sync.state === 'out_of_sync'}
          />
        ) : null
      case 'sync_addon_labels':
        return (
          <ActionButton onClick={onRequestSync} icon={RotateCcw} label={ACTION_SYNC_ADDON_LABELS} testId="recon-action-sync" strong />
        )
      case 'take_over':
        // The takeover endpoint is admin-only (authz cluster.takeover:
        // RoleAdmin) — same rule as repair: an operator must not see a
        // button that could only ever come back 403. Absent, never greyed
        // out.
        return isAdmin ? (
          <ActionButton onClick={() => setTakeoverOpen(true)} icon={Wrench} label={ACTION_TAKE_OWNERSHIP} testId="recon-action-takeover" />
        ) : null
      case 'migrate_credentials':
        return (
          <a
            href={MIGRATE_CREDENTIALS_DOC_URL}
            target="_blank"
            rel="noreferrer"
            data-testid="recon-action-migrate"
            className="inline-block text-sm font-medium text-teal-700 hover:underline dark:text-teal-400"
          >
            {MIGRATE_CREDENTIALS_LINK_LABEL}
          </a>
        )
      default:
        return null
    }
  }

  // Where the offered action renders: beside its condition when that
  // condition exists; the addon-labels drift group for the label sync; the
  // plan section as the fallback home. Repair withheld (non-admin) renders
  // nowhere — absent, never greyed out.
  const syncActionInDrift = view.plan.action === 'sync_addon_labels' && view.drift.addon_labels.length > 0
  const actionInPlanSection =
    view.plan.action !== 'none' &&
    !syncActionInDrift &&
    (targetConditionId === null || !view.conditions.some((c) => c.id === targetConditionId))

  // ── B6: the condition hierarchy ────────────────────────────────────────
  //
  // The captured screens showed four routine successes — Git definition,
  // credential reference, ownership, live Secret — each taking a full-width
  // card, so the operator scrolled past all of them to reach the actual
  // differences. That is the text wall the product owner rejected.
  //
  // The split: a condition renders as its own expanded card when it needs
  // attention (warning, blocked, or the approval gate), OR when it is the
  // one condition the offered action hangs off — a repair button must not
  // disappear into a collapsed summary just because the condition it
  // resolves happens to read "ok". Everything else folds into one line.
  const attentionConditions = view.conditions.filter((c) => c.status !== 'ok' || c.id === targetConditionId)
  const routineConditions = view.conditions.filter((c) => c.status === 'ok' && c.id !== targetConditionId)
  const allConditionsOK = view.conditions.every((c) => c.status === 'ok')

  const hasDrift =
    view.drift.connection_configuration.length > 0 ||
    view.drift.credential_material.length > 0 ||
    view.drift.addon_labels.length > 0 ||
    view.drift.not_checked.length > 0

  const hasPlanContent =
    Boolean(view.plan.automatic) || Boolean(view.plan.requires_approval) || actionInPlanSection

  // B7's own rule, applied to the one line on this page that breaks it:
  // "Do not rewrite the server's promises in the browser; only provide
  // visual structure around the returned fields."
  //
  // PLAN_UNTOUCHED_SENTENCE is composed HERE, not returned by the server, so
  // showing it unconditionally is the browser authoring a promise. Worse, it
  // is a promise about what a WRITE leaves alone — and it rendered on rows
  // where Sharko writes nothing at all. On a clean legacy-inline connection
  // the plan block renders (for the migration link) with no automatic
  // sentence and no action scopes, and the page still said "Foreign labels,
  // other annotations and other data keys are never touched." about a
  // connection Sharko will never touch in the first place. Not merely a rule
  // violation: a claim with nothing behind it.
  //
  // Until the server returns the sentence itself, the line renders ONLY when
  // the server's own plan says Sharko will write something — either it
  // promised an automatic write (plan.automatic), or the offered action
  // names the scopes it changes (plan.action_scopes). Both are server facts.
  // A plan with neither describes no write, so there is no scope to bound
  // and nothing to preserve, and the line stays off.
  const planDescribesAWrite = Boolean(view.plan.automatic) || view.plan.action_scopes.length > 0

  const healthWord = healthWordFor(view.health.state)

  const desiredSha = view.definition.desired_revision
  const appliedSha = view.definition.applied_revision

  return (
    <div className="space-y-4" data-testid="recon-view">
      {/* ── 1. Resource identity: the desired git definition ─────────────── */}
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 space-y-0.5 text-sm text-[#2a5a7a] dark:text-gray-300" data-testid="recon-identity">
          {view.definition.file && (
            <div>
              Defined in <span className="font-mono text-[13px]">{view.definition.file}</span>
              {view.definition.branch && (
                <>
                  {' '}
                  on <span className="font-mono text-[13px]">{view.definition.branch}</span>
                </>
              )}
            </div>
          )}
          <div>
            Desired revision:{' '}
            {desiredSha ? (
              <span className="font-mono text-[13px]" title={`Full commit: ${desiredSha}`} data-testid="recon-desired-revision">
                {shortSha(desiredSha)}
              </span>
            ) : (
              <span data-testid="recon-desired-revision">unknown</span>
            )}
            {' · '}Applied revision:{' '}
            {appliedSha ? (
              <span className="font-mono text-[13px]" title={`Full commit: ${appliedSha}`} data-testid="recon-applied-revision">
                {shortSha(appliedSha)}
              </span>
            ) : (
              <span data-testid="recon-applied-revision">not recorded</span>
            )}
          </div>
        </div>
        <div className="flex items-center gap-2">{checkButton}</div>
      </div>

      {/* A re-check that failed leaves the last good result on screen —
          with the failure said plainly, never silently. */}
      {error && (
        <p className="text-sm text-red-700 dark:text-red-400" data-testid="recon-refresh-error">
          {error}
        </p>
      )}

      {/* The page's model sentence — once, small. Not rendered when the check
          itself failed AND the mode is one the server can default to (review
          finding F7): a mode derived before classification is cosmetic, not
          authoritative. A mode it can only reach by classifying is stated
          whatever happened to the check. */}
      {!modeStatementSuppressed && (
        <p className="text-xs text-[#3a6a8a] dark:text-gray-500" data-testid="recon-mode-statement">
          {view.mode_statement}
        </p>
      )}

      {/* ── 2. Reconciliation summary ────────────────────────────────────── */}
      <div className="space-y-1.5 rounded-lg ring-2 ring-[#6aade0] bg-[#f0f7ff] p-4 dark:ring-gray-700 dark:bg-gray-800" role="status" data-testid="recon-summary">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <span className="text-xl font-semibold text-[#0a2a4a] dark:text-gray-100" data-testid="recon-sync-headline">
            {headline}
          </span>
          <span className="text-sm text-[#2a5a7a] dark:text-gray-400" data-testid="recon-health">
            ArgoCD connection: <span className="font-medium">{healthWord}</span>
          </span>
        </div>
        {/* LO-58: "Not checked" above has this one reason while ArgoCD
            refuses Sharko's token, said the same way as on every page. */}
        <ArgoCDTokenRefusedNote />
        {qualifier && (
          <p className="text-sm text-[#2a5a7a] dark:text-gray-400" data-testid="recon-sync-qualifier">
            {qualifier}
          </p>
        )}
        {(view.sync.reason || checkFailed) && (
          <p className="text-sm text-[#2a5a7a] dark:text-gray-300" data-testid="recon-sync-reason">
            {view.sync.reason || CONNECTION_SENTENCES.condCheckDidNotFinish}
          </p>
        )}
        {view.health.state === 'unavailable' && view.health.message && (
          <p className="text-sm text-red-700 dark:text-red-400" data-testid="recon-health-message">
            {view.health.message}
          </p>
        )}
        {/* ArgoCD's connection still works, but Sharko could not get a new
            sign-in token, so it will stop when the current one runs out.
            Amber, not red: nothing has failed yet. */}
        {view.health.state === 'connected' && view.health.warning && (
          <p className="text-sm text-amber-700 dark:text-amber-400" data-testid="recon-health-warning">
            {view.health.warning}
          </p>
        )}
        <p className="text-[13px] text-[#5a8aaa] dark:text-gray-500" data-testid="recon-timestamps">
          {view.sync.checked_at ? (
            <>
              Checked <TimeChip iso={view.sync.checked_at} />
            </>
          ) : (
            <>Not checked yet</>
          )}
          {view.sync.last_successful_application && (
            <>
              {' · '}Last successful application <TimeChip iso={view.sync.last_successful_application} />
            </>
          )}
        </p>
      </div>

      {/* ── 3. Conditions (B6) — what needs attention first, expanded; the
             routine successes folded into one line the reader can open ── */}
      <div className="space-y-2" data-testid="recon-conditions">
        {attentionConditions.map((cond) => (
          <ConditionCard
            key={cond.id}
            cond={cond}
            action={cond.id === targetConditionId ? actionButtonFor(view.plan.action) : undefined}
          />
        ))}
        {routineConditions.length > 0 &&
          (conditionsExpanded ? (
            <>
              <button
                type="button"
                onClick={() => setConditionsExpanded(false)}
                aria-expanded={true}
                data-testid="recon-conditions-collapse"
                className="inline-flex items-center gap-1.5 text-sm text-[#2a5a7a] hover:underline dark:text-gray-400"
              >
                <RoutineChecksIcon checkFailed={checkFailed} />
                {routineChecksSummary(routineConditions.length, allConditionsOK, !checkFailed)}
                <ChevronDown className="h-3.5 w-3.5" aria-hidden="true" />
              </button>
              {routineConditions.map((cond) => (
                <ConditionCard key={cond.id} cond={cond} />
              ))}
            </>
          ) : (
            <button
              type="button"
              onClick={() => setConditionsExpanded(true)}
              aria-expanded={false}
              data-testid="recon-conditions-compact"
              className="inline-flex items-center gap-1.5 text-sm text-[#2a5a7a] hover:underline dark:text-gray-400"
            >
              <RoutineChecksIcon checkFailed={checkFailed} />
              {routineChecksSummary(routineConditions.length, allConditionsOK, !checkFailed)}
              <ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />
            </button>
          ))}
      </div>

      {/* ── 4. Drift, grouped by managed domain ──────────────────────────── */}
      {hasDrift && (
        <div className="space-y-3" data-testid="recon-drift">
          {view.drift.connection_configuration.length > 0 && (
            <div className="rounded-md border border-border bg-card p-3">
              <h3 className="mb-2 text-sm font-semibold text-[#0a2a4a] dark:text-gray-100">Connection configuration</h3>
              <DriftTable entries={view.drift.connection_configuration} testId="recon-drift-config" />
            </div>
          )}
          {view.drift.credential_material.length > 0 && (
            <div className="rounded-md border border-border bg-card p-3">
              <h3 className="mb-2 text-sm font-semibold text-[#0a2a4a] dark:text-gray-100">Credential material</h3>
              <DriftTable entries={view.drift.credential_material} sensitive testId="recon-drift-credential" />
            </div>
          )}
          {view.drift.addon_labels.length > 0 && (
            <div className="rounded-md border border-border bg-card p-3">
              <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
                <h3 className="text-sm font-semibold text-[#0a2a4a] dark:text-gray-100">Addon assignments</h3>
                {syncActionInDrift && actionButtonFor('sync_addon_labels')}
              </div>
              <DriftTable entries={view.drift.addon_labels} testId="recon-drift-labels" />
            </div>
          )}
          {view.drift.not_checked.length > 0 && (
            <div className="rounded-md border border-border bg-card p-3">
              <h3 className="mb-2 text-sm font-semibold text-[#0a2a4a] dark:text-gray-100">Not checked</h3>
              <table className="w-full text-left text-sm" data-testid="recon-drift-notchecked">
                <thead>
                  <tr className="text-[11px] uppercase tracking-wide text-[#5a8aaa] dark:text-gray-500">
                    <th className="py-1 pr-3 font-medium">Field</th>
                    <th className="py-1 font-medium">Reason</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {view.drift.not_checked.map((nc, idx) => (
                    <tr key={`${nc.path}-${idx}`}>
                      <td className="py-1.5 pr-3">
                        <div className="text-[#0a2a4a] dark:text-gray-200">{humanFieldLabel(nc.path)}</div>
                        <div className="break-all font-mono text-[11px] text-[#5a8aaa] dark:text-gray-500">{nc.path}</div>
                      </td>
                      <td className="py-1.5 text-xs text-[#2a5a7a] dark:text-gray-400">{nc.reason}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}

      {/* ── 5. Reconciliation plan (B7) — the server's sentences, verbatim,
             under labels that let a reader scan instead of read a block.
             The browser adds the STRUCTURE and nothing else: it never
             rewrites, merges or paraphrases a returned sentence. ──────── */}
      {hasPlanContent && (
        <div className="space-y-2 rounded-md border border-border bg-card p-3" data-testid="recon-plan">
          <h3 className="text-sm font-semibold text-[#0a2a4a] dark:text-gray-100">What happens next</h3>
          <dl className="space-y-2">
            {view.plan.automatic && (
              <div className="flex flex-col gap-0.5 sm:flex-row sm:gap-3">
                <dt className="shrink-0 text-xs font-semibold uppercase tracking-wide text-[#5a8aaa] sm:w-40 dark:text-gray-500" data-testid="recon-plan-automatic-label">
                  {PLAN_LABEL_AUTOMATIC}
                </dt>
                <dd className="text-sm text-[#2a5a7a] dark:text-gray-300" data-testid="recon-plan-automatic">
                  {view.plan.automatic}
                </dd>
              </div>
            )}
            {view.plan.requires_approval && (
              <div className="flex flex-col gap-0.5 sm:flex-row sm:gap-3">
                <dt className="shrink-0 text-xs font-semibold uppercase tracking-wide text-[#5a8aaa] sm:w-40 dark:text-gray-500" data-testid="recon-plan-approval-label">
                  {PLAN_LABEL_REQUIRES_APPROVAL}
                </dt>
                <dd className="text-sm text-[#2a5a7a] dark:text-gray-300" data-testid="recon-plan-approval">
                  {view.plan.requires_approval}
                </dd>
              </div>
            )}
            {planDescribesAWrite && (
              <div className="flex flex-col gap-0.5 sm:flex-row sm:gap-3">
                <dt className="shrink-0 text-xs font-semibold uppercase tracking-wide text-[#5a8aaa] sm:w-40 dark:text-gray-500" data-testid="recon-plan-preserved-label">
                  {PLAN_LABEL_PRESERVED}
                </dt>
                <dd className="text-sm text-[#2a5a7a] dark:text-gray-300" data-testid="recon-plan-untouched">
                  {PLAN_UNTOUCHED_SENTENCE}
                </dd>
              </div>
            )}
          </dl>
          {actionInPlanSection && <div data-testid="recon-plan-action">{actionButtonFor(view.plan.action)}</div>}
        </div>
      )}

      {/* ── 7. Technical evidence — collapsed by default ─────────────────── */}
      <div data-testid="recon-technical-evidence">
        <button
          type="button"
          onClick={() => setEvidenceOpen((open) => !open)}
          aria-expanded={evidenceOpen}
          data-testid="recon-technical-evidence-toggle"
          className="inline-flex items-center gap-1.5 text-sm font-medium text-teal-700 hover:underline dark:text-teal-400"
        >
          {evidenceOpen ? <ChevronDown className="h-3.5 w-3.5" aria-hidden="true" /> : <ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />}
          Technical evidence
        </button>
        {evidenceOpen && (
          <div className="mt-2 space-y-3" data-testid="recon-technical-evidence-body">
            <div className="space-y-0.5 text-xs text-[#3a6a8a] dark:text-gray-500">
              {view.definition.file && (
                <div>
                  File: <span className="font-mono">{view.definition.file}</span>
                </div>
              )}
              {view.definition.branch && (
                <div>
                  Branch: <span className="font-mono">{view.definition.branch}</span>
                </div>
              )}
              {desiredSha && (
                <div>
                  Desired revision: <span className="font-mono break-all">{desiredSha}</span>
                </div>
              )}
              {appliedSha && (
                <div>
                  Applied revision: <span className="font-mono break-all">{appliedSha}</span>
                </div>
              )}
              {view.definition.credential_source_type && (
                <div>
                  Credential source type: <span className="font-mono">{view.definition.credential_source_type}</span>
                </div>
              )}
              <div>
                Managed scope: <span className="font-mono">{view.managed_scope}</span> · Verification scope:{' '}
                <span className="font-mono">{view.sync.verification_scope}</span>
              </div>
            </div>
            {technicalEvidenceExtra}
          </div>
        )}
      </div>

      {/* ── Recent activity (Story 3, ruling 6) — lifecycle transitions the
          in-memory ring still holds; never presented as durable history. ── */}
      <div data-testid="recon-activity">
        <h3 className="mb-2 text-sm font-semibold text-[#0a2a4a] dark:text-gray-100" data-testid="recon-activity-label">
          {RECENT_ACTIVITY_LABEL}
        </h3>
        {activity.length === 0 ? (
          <p className="text-sm text-[#5a8aaa] dark:text-gray-500" data-testid="recon-activity-empty">
            {ACTIVITY_EMPTY_SENTENCE}
          </p>
        ) : (
          <div className="space-y-2">
            {activity.map((item, idx) => (
              <div key={idx} className="rounded-md border border-border bg-card p-2 text-xs" data-testid={`recon-activity-entry-${idx}`}>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="font-medium text-[#0a2a4a] dark:text-gray-200">{item.title}</span>
                  <span className="text-[#5a8aaa] dark:text-gray-500">
                    <TimeChip iso={item.timestamp} />
                  </span>
                </div>
                {/* Ruling (f): all three parts now come from the ENTRY. The
                    title is chosen by the event NAME (failure paths have
                    their own names, so a past-tense title can never sit
                    beside a failure outcome), the outcome is the recorded
                    one, and "No changes made" renders only when the entry
                    itself says changes: 'none' — a read-only check renders
                    nothing there rather than claiming it made no changes. */}
                <p className="mt-1 text-[#2a5a7a] dark:text-gray-400">
                  {item.actor}
                  {item.door && <> · via {item.door}</>}
                  {item.outcome && <> · {item.outcome}</>}
                  {item.noChangesMade && <> · {NO_CHANGES_MADE}</>}
                </p>
              </div>
            ))}
          </div>
        )}
        <Link
          to={`/audit?cluster=${encodeURIComponent(cluster)}`}
          data-testid="recon-view-audit-log"
          className="mt-2 inline-block text-sm text-teal-700 hover:underline dark:text-teal-400"
        >
          View audit log
        </Link>
      </div>

      {/* The repair confirm — the existing guarded flow: reviewed commit
          echoed back, desired revision and exact non-sensitive scopes shown
          (ruling 3). */}
      <ConfirmationModal
        open={showRepairConfirm}
        onClose={() => setShowRepairConfirm(false)}
        onConfirm={handleRepairConfirm}
        title={isEKS ? `Refresh EKS connection for "${cluster}"?` : `Repair connection for "${cluster}"?`}
        description={
          (isEKS
            ? 'This refreshes the short-lived sign-in token for this EKS connection and applies the reviewed Git definition to the live connection Secret.'
            : "This applies the reviewed Git definition to the live connection Secret, using this cluster's configured credentials source.") +
          ` Desired revision: ${shortSha(view.definition.desired_revision) || shortSha(view.plan.reviewed_commit)}.` +
          (view.plan.action_scopes.length > 0 ? ` It changes: ${view.plan.action_scopes.join(', ')}.` : '') +
          ` ${PLAN_UNTOUCHED_SENTENCE}`
        }
        confirmText={isEKS ? 'Refresh connection' : 'Repair connection'}
        loading={repairInProgress}
      />

      {/* The existing takeover entry point, mounted only for the one state
          that offers it (foreign ownership) — and only for the admin who can
          actually use it. */}
      {isAdmin && view.plan.action === 'take_over' && (
        <TakeoverDialog
          clusterName={cluster}
          open={takeoverOpen}
          onClose={() => {
            setTakeoverOpen(false)
            if (takeoverChanged.current) {
              takeoverChanged.current = false
              recheck()
              onChanged()
            }
          }}
          onDone={() => {
            takeoverChanged.current = true
          }}
        />
      )}
    </div>
  )
}

export default ConnectionReconciliationView
