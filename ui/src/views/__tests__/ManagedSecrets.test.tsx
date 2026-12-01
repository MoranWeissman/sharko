// ManagedSecrets — the page now named "Secret Sync" (/secret-sync, with
// /secrets kept as a redirect alias — gitops-proud P4-I D1), rebuilt to
// look like ArgoCD's own Application list (maintainer's adopted design
// review, "shaped like ArgoCD but painted like the opposite of ArgoCD").
// Pins:
//
//  - S3 honesty lock: every row states, in visible text, what it's
//    compared against ("cluster connection · follows git" /
//    "addon values · follows <the real backend name>") — never
//    tooltip-only, never the generic misleading "the vault".
//  - the default sort is worst-first, never alphabetical.
//  - B1: filter-chip counts follow the search box, not the chip filter
//    itself (selecting a chip must not zero out the other chips' counts).
//  - B2: the footer states an honest count and says when a filter has
//    narrowed the total. (P4-I I2: paging is gone — the footer used to
//    read "Showing X–Y of Z", now it's a plain total; every filtered row
//    renders at once under a scrolling, sticky-header table instead.)
//  - B3: the active chip filter, the search text, and the selected row
//    all live in the URL and survive a reload.
//  - H2: the status word is plain dark ink — colour lives on the status
//    DOT only.
//  - H3: the "not checked yet" mark is a hollow ring, a different SHAPE
//    from the filled "in sync" dot, not just a different colour.
//  - a row click opens the detail panel with the right content; the
//    values-secret Diff makes no network call, ever; a row-menu info hint
//    appears only next to a genuinely disabled action.

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, fireEvent, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation, useSearchParams } from 'react-router-dom'
import { ManagedSecrets, FOREIGN_OWNER_FACT } from '@/views/ManagedSecrets'
import { SecretDetailPage } from '@/views/SecretDetailPage'
import { AuthContext } from '@/hooks/useAuth'
import type { ManagedSecretsResponse } from '@/services/models'

// Refresh/Sync are role-gated (admin/operator only) — provide an admin
// auth context so RoleGuard renders them; every test here cares about
// those controls existing, not about the role gate itself (that's covered
// by RoleGuard's own tests and the server-side authz tests).
const adminAuth = {
  token: 'test-token',
  username: 'admin',
  role: 'admin',
  login: vi.fn(),
  logout: vi.fn(),
  isAuthenticated: true,
  isAdmin: true,
  loading: false,
  error: null,
}

// SSF-9: react-router-dom is used for real here (no useNavigate mock) —
// clicking a row now navigates to a genuine child route
// (/secret-sync/<key>, SecretDetailPage) rather than opening a drawer in
// place, so the test harness needs the actual router to follow it there.
// See renderPage below.

// P1-A A3 pins the exact toast wording, so the toast helper is mocked here
// rather than rendered — the sentence is what matters, not the widget.
const mockShowToast = vi.fn()
import { canonicalReconciliationSync, withCanonicalConnectionRows } from './connectionRowCanonical'
import { CONNECTION_SENTENCES } from '@/generated/connection-sentences'
import { statusLabel } from '@/components/resource/StatusMark'

vi.mock('@/components/ToastNotification', async () => {
  const actual = await vi.importActual('@/components/ToastNotification')
  return { ...actual, showToast: (...args: unknown[]) => mockShowToast(...args) }
})

const mockGetManagedSecrets = vi.fn()
const mockTriggerSecretsReconcile = vi.fn()
const mockCheckAllAddonValuesSecrets = vi.fn()
const mockReconcileCluster = vi.fn()
const mockResyncClusterLabels = vi.fn()
const mockRefreshAddonValuesSecret = vi.fn()
const mockSyncAddonValuesSecret = vi.fn()
const mockGetClusterComparison = vi.fn()
const mockGetConnectionComparison = vi.fn()
// G4 — the detail panel now also reads the LIVE Secret. These two are
// mocked here so opening a panel in this suite makes exactly one such
// call and never a real one; the blanking itself is the server's job and
// is pinned server-side.
const mockGetConnectionSecretResource = vi.fn()
const mockGetAddonValuesSecretResource = vi.fn()
// H4-3: "Sharko's record" reads the existing audit log endpoint, scoped to
// the opened row — mocked here the same way every other API call in this
// suite is, defaulted to an empty list in beforeEach.
const mockFetchAuditLog = vi.fn()
const mockGetConnectionReconciliation = vi.fn()

// Story 2: the connection detail page consumes the reconciliation endpoint.
// Clean by default; tests override per state.
function reconViewFixture(overrides: Record<string, unknown> = {}) {
  return {
    cluster: 'prod-eu',
    management_mode: 'sharko_managed',
    managed_scope: 'full_connection',
    mode_statement: CONNECTION_SENTENCES.modeStatementSharkoManaged,
    definition: {
      file: 'configuration/managed-clusters.yaml',
      branch: 'main',
      desired_revision: 'abcdef1234567890abcdef1234567890abcdef12',
      applied_revision: 'abcdef1234567890abcdef1234567890abcdef12',
      credential_source_type: 'secret-kubeconfig',
    },
    sync: { state: 'synced', verification_scope: 'full', approval_required: false, checked_at: '2026-08-13T12:00:00Z' },
    health: { state: 'connected' },
    conditions: [
      { id: 'git_definition', status: 'ok', detail: CONNECTION_SENTENCES.condGitDefinitionOK },
      { id: 'argocd_connection', status: 'ok', detail: CONNECTION_SENTENCES.condArgoCDConnected },
    ],
    drift: { connection_configuration: [], credential_material: [], addon_labels: [], not_checked: [] },
    plan: { action: 'none', action_scopes: [] },
    values_never_returned: true,
    ...overrides,
  }
}

vi.mock('@/services/api', () => ({
  api: {
    getClusterComparison: (...args: unknown[]) => mockGetClusterComparison(...args),
    getConnectionComparison: (...args: unknown[]) => mockGetConnectionComparison(...args),
    getConnectionReconciliation: async (...args: unknown[]) => {
        // B5: the page renders sync.headline verbatim, so a fixture that
        // predates it gets the string the server would have sent.
        const v = await mockGetConnectionReconciliation(...args)
        return v && v.sync ? { ...v, sync: canonicalReconciliationSync(v.sync, v.management_mode) } : v
      },
  },
  // TakeoverDialog's own imports — inert here.
  takeoverPreflight: vi.fn(),
  takeoverCluster: vi.fn(),
  dropLegacyLabels: vi.fn(),
  getManagedSecrets: async (...args: unknown[]) =>
    // B5: every fixture in this file goes through the canonical mapping, so
    // its connection rows carry what a real server now sends (sync_state,
    // verification_scope, headline, health, ...). A fixture that states any
    // of those itself is left untouched — see connectionRowCanonical.ts.
    withCanonicalConnectionRows(await mockGetManagedSecrets(...args)),
  getConnectionSecretResource: (...args: unknown[]) => mockGetConnectionSecretResource(...args),
  getAddonValuesSecretResource: (...args: unknown[]) => mockGetAddonValuesSecretResource(...args),
  triggerSecretsReconcile: (...args: unknown[]) => mockTriggerSecretsReconcile(...args),
  checkAllAddonValuesSecrets: (...args: unknown[]) => mockCheckAllAddonValuesSecrets(...args),
  reconcileCluster: (...args: unknown[]) => mockReconcileCluster(...args),
  resyncClusterLabels: (...args: unknown[]) => mockResyncClusterLabels(...args),
  refreshAddonValuesSecret: (...args: unknown[]) => mockRefreshAddonValuesSecret(...args),
  syncAddonValuesSecret: (...args: unknown[]) => mockSyncAddonValuesSecret(...args),
  fetchAuditLog: (...args: unknown[]) => mockFetchAuditLog(...args),
}))

// Renders the current URL's path + search string into a testid'd node — B3
// pins need to see the URL actually change, not just the component's own
// state; SSF-9's navigation pins need the PATH too (a row click now
// changes the route, not just the query string). Mounted as a sibling of
// <Routes>, not inside it, so it keeps reporting the current location no
// matter which route (or none at all — e.g. a "View cluster page" link
// this test suite doesn't mount a real page for) is active.
function LocationProbe() {
  const location = useLocation()
  const [searchParams] = useSearchParams()
  return (
    <div data-testid="location-probe" data-pathname={location.pathname}>
      {searchParams.toString()}
    </div>
  )
}

function renderPage(initialEntries: string[] = ['/secret-sync']) {
  return render(
    <AuthContext.Provider value={adminAuth}>
      <MemoryRouter initialEntries={initialEntries}>
        <LocationProbe />
        <Routes>
          <Route path="/secret-sync" element={<ManagedSecrets />} />
          <Route path="/secret-sync/:rowKey" element={<SecretDetailPage />} />
        </Routes>
      </MemoryRouter>
    </AuthContext.Provider>,
  )
}

// prod-eu rows are in_sync, staging-us rows are out_of_sync — the fixture
// this suite uses for both the source-line and worst-first-sort pins.
const baseResponse: ManagedSecretsResponse = {
  cluster_connection_secrets: [
    {
      cluster: 'prod-eu',
      secret_namespace: 'argocd',
      secret_name: 'prod-eu',
      state: 'in_sync',
      source: 'git',
      last_checked: '2026-08-05T00:00:00Z',
      last_repaired: '2026-08-04T23:00:00Z',
      last_repaired_detail: 'secret created',
      puts_back_on_its_own: true,
    },
    {
      cluster: 'staging-us',
      state: 'out_of_sync',
      source: 'git',
      puts_back_on_its_own: false,
      compared_revision: 'abcdef1234567890abcdef1234567890abcdef12',
      compared_path: 'configuration/managed-clusters.yaml',
      applied_revision: '00000000000000000000000000000000000000',
      drift_source: 'git',
    },
  ],
  addon_values_secrets: [
    {
      cluster: 'prod-eu',
      addon: 'datadog',
      secret_name: 'datadog-secrets',
      secret_namespace: 'datadog',
      state: 'in_sync',
      source: 'AWS Secrets Manager',
      last_checked: '2026-08-05T00:00:00Z',
      last_repaired: '2026-08-04T22:00:00Z',
      last_repaired_detail: 'secret created',
      puts_back_on_its_own: true,
    },
    {
      cluster: 'staging-us',
      addon: 'datadog',
      secret_name: 'datadog-secrets',
      secret_namespace: 'datadog',
      state: 'out_of_sync',
      source: 'AWS Secrets Manager',
      last_check_error: "Sharko couldn't fetch this secret's value from the vault.",
      puts_back_on_its_own: true,
    },
  ],
  engines: {
    cluster_connection: { wired: true, enabled: true, interval_seconds: 30, last_run: '2026-08-05T00:00:00Z' },
    addon_values: { wired: true, enabled: true, interval_seconds: 300, last_run: '2026-08-04T23:55:00Z' },
  },
  addon_values_secret_source: 'AWS Secrets Manager',
}

const blankedResource = {
  kind: 'Secret',
  api_version: 'v1',
  name: 'datadog-secrets',
  namespace: 'datadog',
  secret_type: 'Opaque',
  created_at: '2026-07-01T00:00:00Z',
  labels: [{ key: 'app.kubernetes.io/managed-by', value: 'sharko' }],
  annotations: [],
  data_keys: [
    { key: 'api-key', value: '\u2022\u2022\u2022\u2022\u2022\u2022\u2022\u2022' },
    { key: 'app-key', value: '\u2022\u2022\u2022\u2022\u2022\u2022\u2022\u2022' },
  ],
  read_from: 'cluster "prod-eu", namespace "datadog"',
  values_blanked: true,
}

beforeEach(() => {
  vi.clearAllMocks()
  mockGetConnectionSecretResource.mockResolvedValue({ ...blankedResource, name: 'prod-eu', namespace: 'argocd' })
  mockGetAddonValuesSecretResource.mockResolvedValue(blankedResource)
  mockGetClusterComparison.mockResolvedValue({
    cluster: { name: 'prod-eu', labels: {}, last_reconcile: { time: '2026-08-05T00:00:00Z', outcome: 'succeeded' } },
  })
  mockGetConnectionComparison.mockResolvedValue({
    cluster: 'prod-eu',
    status: 'synced',
    scope: 'full',
    ownership_mode: 'sharko_managed',
    checked_at: '2026-08-13T12:00:00Z',
    branch: 'main',
    compared_path: 'configuration/managed-clusters.yaml',
    compared_commit: 'abcdef1234567890abcdef1234567890abcdef12',
    differences: [],
    not_checked: [],
    checked_field_count: 10,
    repair_available: false,
    repair_scope: 'none',
    values_never_returned: true,
  })
  mockFetchAuditLog.mockResolvedValue({ entries: [] })
  mockGetConnectionReconciliation.mockResolvedValue(reconViewFixture())
  // SSF-9's scroll/group-override restore rides in sessionStorage, which
  // jsdom does NOT reset between tests on its own — without this, a saved
  // key from one test (e.g. group=addon) would silently seed the next
  // test's fresh render of the same query string.
  window.sessionStorage.clear()
})

describe('ManagedSecrets', () => {
  it('states its source in visible text on every row, in the SOURCE column, as "checked against X" — connection rows read git, values rows read the real backend (S3 honesty lock, moved into the column by G1, worded by H3)', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument())

    const connRow1 = screen.getByTestId('secret-row-connection-prod-eu')
    const connRow2 = screen.getByTestId('secret-row-connection-staging-us')
    // design-secret-sync-visual-pass, section 2: the "compared with"
    // relation (SSF-8 item 3, was "checked against") lives once in the
    // sticky column header now — the cell states just the place name, and
    // the full sentence is one hover away (title attribute), never printed
    // inline on every one of 170 rows.
    expect(within(connRow1).getByTestId('cell-source')).toHaveTextContent('git')
    expect(within(connRow1).getByTestId('cell-source')).toHaveAttribute('title', 'Compared with Git.')
    expect(within(connRow2).getByTestId('cell-source')).toHaveTextContent('git')

    const valuesRow1 = screen.getByTestId('secret-row-values-prod-eu-datadog')
    const valuesRow2 = screen.getByTestId('secret-row-values-staging-us-datadog')
    expect(within(valuesRow1).getByTestId('cell-source')).toHaveTextContent('AWS Secrets Manager')
    expect(within(valuesRow1).getByTestId('cell-source')).toHaveAttribute(
      'title',
      'Compared with AWS Secrets Manager — Git only holds a pointer to it.',
    )
    expect(within(valuesRow2).getByTestId('cell-source')).toHaveTextContent('AWS Secrets Manager')

    // Never the generic, misleading "the vault" wording — the server's
    // real backend name is what ships.
    expect(screen.queryByText(/the vault/)).not.toBeInTheDocument()
  })

  // H2 (gitops-proud P4-H): the row is one line now — the old grey KIND
  // subline under the identity is gone, and both kinds print their
  // cluster in its own column instead of connection rows leaving it blank.
  it('renders one line per row: no kind subline, and the cluster column is filled in for both kinds', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument())

    expect(screen.queryByText('cluster connection')).not.toBeInTheDocument()
    expect(screen.queryByText('addon values')).not.toBeInTheDocument()

    const connRow1 = screen.getByTestId('secret-row-connection-prod-eu')
    const valuesRow1 = screen.getByTestId('secret-row-values-prod-eu-datadog')
    // Walk finding #140 split NAME out of the old combined identity cell, so
    // "prod-eu" now legitimately appears twice on the connection row (its
    // secret name AND its cluster) — check each column by its own testid.
    expect(within(connRow1).getByTestId('cell-cluster')).toHaveTextContent('prod-eu')
    expect(within(valuesRow1).getByTestId('cell-cluster')).toHaveTextContent('prod-eu')
  })

  // G1: the backend a row follows is now a PER-ROW fact (row.source), so
  // this fixture sets it on the row. The page-level
  // addon_values_secret_source is set to match only because the "Refresh
  // all" hint still reads it — the row itself no longer does.
  it('falls back to the generic lowercase "secrets store" when the server has no real backend name to give', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      ...baseResponse,
      addon_values_secrets: baseResponse.addon_values_secrets.map((r) => ({ ...r, source: 'secrets store' })),
      addon_values_secret_source: 'secrets store',
    })
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-values-prod-eu-datadog')).toBeInTheDocument())
    expect(
      within(screen.getByTestId('secret-row-values-prod-eu-datadog')).getByTestId('cell-source'),
    ).toHaveTextContent('secrets store')
  })

  // G1 — the ADDON column: values rows show the addon, connection rows show
  // a plain dash (they aren't addon secrets).
  it('shows the addon in its own column — a real addon name on values rows, a plain dash on connection rows', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument())
    expect(within(screen.getByTestId('secret-row-connection-prod-eu')).getByTestId('cell-addon')).toHaveTextContent('—')
    expect(within(screen.getByTestId('secret-row-values-prod-eu-datadog')).getByTestId('cell-addon')).toHaveTextContent('datadog')
  })

  // G1 — ADDON and SOURCE are sortable columns via their header buttons.
  it('sorts by the ADDON and SOURCE columns when their headers are clicked', async () => {
    const user = userEvent.setup()
    mockGetManagedSecrets.mockResolvedValue({
      ...baseResponse,
      cluster_connection_secrets: [],
      addon_values_secrets: [
        { cluster: 'c1', addon: 'zeta', state: 'in_sync', source: 'AWS Secrets Manager' },
        { cluster: 'c2', addon: 'alpha', state: 'in_sync', source: 'Kubernetes Secrets' },
      ],
    })
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-values-c1-zeta')).toBeInTheDocument())

    await user.click(screen.getByTestId('sort-addon'))
    await waitFor(() => {
      const order = screen.getAllByTestId(/^secret-row-/).map((r) => r.getAttribute('data-testid'))
      expect(order).toEqual(['secret-row-values-c2-alpha', 'secret-row-values-c1-zeta'])
    })

    await user.click(screen.getByTestId('sort-source'))
    await waitFor(() => {
      const order = screen.getAllByTestId(/^secret-row-/).map((r) => r.getAttribute('data-testid'))
      // Ascending by row.sourceLabel: "AWS Secrets Manager" (c1) sorts
      // before "Kubernetes Secrets" (c2) — 'A' (65) < 'K' (75) by char
      // code, exactly the same plain string compare compareRows uses.
      expect(order).toEqual(['secret-row-values-c1-zeta', 'secret-row-values-c2-alpha'])
    })
  })

  // ───────────────────────────────────────────────────────────────────────
  // Walk finding #140 — NAMESPACE becomes its own column, and the status
  // words go ArgoCD-professional.
  // ───────────────────────────────────────────────────────────────────────

  // Before this, NAME rendered "namespace/name" in one capped cell, so rows
  // sharing a namespace and differing only in name truncated exactly where
  // they differed. NAME now shows only the name; NAMESPACE is its own cell.
  it('splits NAME and NAMESPACE into their own columns, each carrying its full value on hover', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      ...baseResponse,
      cluster_connection_secrets: [],
      addon_values_secrets: [
        {
          cluster: 'prod-eu',
          addon: 'eso',
          secret_name: 'eso-creds-primary',
          secret_namespace: 'external-secrets',
          state: 'in_sync',
          source: 'AWS Secrets Manager',
        },
        {
          cluster: 'staging-us',
          addon: 'eso',
          secret_name: 'eso-creds-replica',
          secret_namespace: 'external-secrets',
          state: 'in_sync',
          source: 'AWS Secrets Manager',
        },
      ],
    })
    renderPage()

    const row1 = await screen.findByTestId('secret-row-values-prod-eu-eso')
    const row2 = screen.getByTestId('secret-row-values-staging-us-eso')

    // NAME shows only the secret name — two rows that share a namespace and
    // would have truncated identically before still read apart.
    expect(within(row1).getByTestId('cell-name')).toHaveTextContent('eso-creds-primary')
    expect(within(row1).getByTestId('cell-name')).not.toHaveTextContent('external-secrets')
    expect(within(row2).getByTestId('cell-name')).toHaveTextContent('eso-creds-replica')

    // NAMESPACE is its own cell, present on both rows.
    expect(within(row1).getByTestId('cell-namespace')).toHaveTextContent('external-secrets')
    expect(within(row2).getByTestId('cell-namespace')).toHaveTextContent('external-secrets')

    // Full values sit in the title attribute for when either cell truncates
    // at a narrow width.
    expect(within(row1).getByTestId('cell-name')).toHaveAttribute('title', 'eso-creds-primary')
    expect(within(row1).getByTestId('cell-namespace')).toHaveAttribute('title', 'external-secrets')
  })

  // NAMESPACE sorts like every other column.
  it('sorts by the NAMESPACE column when its header is clicked', async () => {
    const user = userEvent.setup()
    mockGetManagedSecrets.mockResolvedValue({
      ...baseResponse,
      cluster_connection_secrets: [],
      addon_values_secrets: [
        { cluster: 'c1', addon: 'a', secret_name: 's1', secret_namespace: 'zeta', state: 'in_sync', source: 'AWS Secrets Manager' },
        { cluster: 'c2', addon: 'b', secret_name: 's2', secret_namespace: 'alpha', state: 'in_sync', source: 'AWS Secrets Manager' },
      ],
    })
    renderPage()

    await screen.findByTestId('secret-row-values-c1-a')

    await user.click(screen.getByTestId('sort-namespace'))
    await waitFor(() => {
      const order = screen.getAllByTestId(/^secret-row-/).map((r) => r.getAttribute('data-testid'))
      expect(order).toEqual(['secret-row-values-c2-b', 'secret-row-values-c1-a'])
    })
  })

  // ArgoCD-professional status words (maintainer-locked): "In sync" →
  // "Synced", "Not on the cluster" → "Missing". Checked on the row chip, the
  // panel's chip, and confirmed gone from the page entirely — plus the
  // panel's plain-English sentence, which does not change.
  it('renders "Synced" and "Missing" everywhere a status word shows, with the old wording gone from the page', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      ...baseResponse,
      cluster_connection_secrets: [],
      addon_values_secrets: [
        {
          cluster: 'prod-eu',
          addon: 'datadog',
          secret_name: 'datadog-secrets',
          secret_namespace: 'datadog',
          state: 'in_sync',
          source: 'AWS Secrets Manager',
        },
        {
          cluster: 'staging-us',
          addon: 'datadog',
          secret_name: 'datadog-secrets',
          secret_namespace: 'datadog',
          state: 'missing',
          source: 'AWS Secrets Manager',
        },
      ],
    })
    renderPage()

    const syncedRow = await screen.findByTestId('secret-row-values-prod-eu-datadog')
    const missingRow = screen.getByTestId('secret-row-values-staging-us-datadog')

    expect(within(syncedRow).getByTestId('status-mark')).toHaveTextContent('Synced')
    expect(within(missingRow).getByTestId('status-mark')).toHaveTextContent('Missing')

    expect(screen.queryByText('In sync')).not.toBeInTheDocument()
    expect(screen.queryByText('Not on the cluster')).not.toBeInTheDocument()

    // SSF-12: the row's own status chip and the panel's ONE health
    // conclusion read the same word, and the plain-English sentence
    // underneath it is exactly what it was before this pass.
    fireEvent.click(missingRow)
    const panel = await screen.findByTestId('secret-detail-panel')
    expect(within(panel).getByTestId('detail-conclusion-label')).toHaveTextContent('Missing')
    expect(within(panel).getByTestId('diff-verdict')).toHaveTextContent('This secret was never created on the cluster — Sync creates it.')
  })

  // G1 — ADDON and SOURCE are matched by the search box.
  it('search matches the ADDON and SOURCE columns, not just cluster/name', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument())
    const search = screen.getByPlaceholderText('Search by cluster, addon, secret name, or namespace...')

    // "datadog" matches the addon on both values rows, no connection rows.
    fireEvent.change(search, { target: { value: 'datadog' } })
    await waitFor(() => expect(screen.getAllByTestId(/^secret-row-/)).toHaveLength(2))
    expect(screen.getByTestId('secret-row-values-prod-eu-datadog')).toBeInTheDocument()
    expect(screen.getByTestId('secret-row-values-staging-us-datadog')).toBeInTheDocument()

    // "AWS Secrets Manager" (the source) matches only the values rows, never the connection rows (source "git").
    fireEvent.change(search, { target: { value: 'aws secrets' } })
    await waitFor(() => expect(screen.getAllByTestId(/^secret-row-/)).toHaveLength(2))
    expect(screen.queryByTestId('secret-row-connection-prod-eu')).not.toBeInTheDocument()
  })

  // G1 — ADDON and SOURCE are filterable via their own selects, now folded
  // into one Filters popover (SSF-3) — same testids, same behaviour, only
  // reachable behind the Filters button now.
  it('filters the table with the Addon and Source selects behind the Filters popover', async () => {
    const user = userEvent.setup()
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument())
    // 4 rows total before any filter.
    expect(screen.getAllByTestId(/^secret-row-/)).toHaveLength(4)

    fireEvent.click(screen.getByTestId('filters-button'))
    await waitFor(() => expect(screen.getByTestId('addon-filter-select')).toBeInTheDocument())

    await user.selectOptions(screen.getByTestId('addon-filter-select'), 'datadog')
    await waitFor(() => expect(screen.getAllByTestId(/^secret-row-/)).toHaveLength(2))
    expect(screen.getByTestId('secret-row-values-prod-eu-datadog')).toBeInTheDocument()
    expect(screen.queryByTestId('secret-row-connection-prod-eu')).not.toBeInTheDocument()

    await user.selectOptions(screen.getByTestId('addon-filter-select'), '')
    await waitFor(() => expect(screen.getAllByTestId(/^secret-row-/)).toHaveLength(4))

    await user.selectOptions(screen.getByTestId('source-filter-select'), 'git')
    await waitFor(() => expect(screen.getAllByTestId(/^secret-row-/)).toHaveLength(2))
    expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument()
    expect(screen.queryByTestId('secret-row-values-prod-eu-datadog')).not.toBeInTheDocument()
  })

  // SSF-3 — the Filters button shows how many of the two selects are set,
  // and Clear filters resets both at once.
  it('shows an active-filter count on the Filters button and clears both filters at once', async () => {
    const user = userEvent.setup()
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument())
    expect(screen.queryByTestId('filters-active-count')).not.toBeInTheDocument()

    fireEvent.click(screen.getByTestId('filters-button'))
    await user.selectOptions(await screen.findByTestId('addon-filter-select'), 'datadog')
    await user.selectOptions(screen.getByTestId('source-filter-select'), 'AWS Secrets Manager')

    await waitFor(() => expect(screen.getByTestId('filters-active-count')).toHaveTextContent('2'))

    fireEvent.click(screen.getByTestId('filters-clear'))
    await waitFor(() => expect(screen.queryByTestId('filters-active-count')).not.toBeInTheDocument())
    expect((screen.getByTestId('addon-filter-select') as HTMLSelectElement).value).toBe('')
    expect((screen.getByTestId('source-filter-select') as HTMLSelectElement).value).toBe('')
    await waitFor(() => expect(screen.getAllByTestId(/^secret-row-/)).toHaveLength(4))
  })

  it('sorts worst-first by default — out-of-sync rows come before in-sync rows, never alphabetically (S3)', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument())

    const rows = screen.getAllByTestId(/^secret-row-/)
    const order = rows.map((r) => r.getAttribute('data-testid'))
    const outOfSyncIdx = order.map((id, i) => (id?.includes('staging-us') ? i : -1)).filter((i) => i >= 0)
    const inSyncIdx = order.map((id, i) => (id?.includes('prod-eu') ? i : -1)).filter((i) => i >= 0)

    // Both out-of-sync rows (staging-us) sort ahead of both in-sync rows
    // (prod-eu) — alphabetically "prod-eu" would come first, so this only
    // passes if the sort is genuinely state-priority-based.
    expect(Math.max(...outOfSyncIdx)).toBeLessThan(Math.min(...inSyncIdx))
  })

  it('filter chips show real per-state counts (plus an All chip) and filter the table when clicked (S4)', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('filter-chip-in_sync')).toBeInTheDocument())

    expect(screen.getByTestId('filter-chip-all')).toHaveTextContent('All4')
    expect(screen.getByTestId('filter-chip-in_sync')).toHaveTextContent(`${statusLabel('in_sync')}2`)
    expect(screen.getByTestId('filter-chip-out_of_sync')).toHaveTextContent(`${statusLabel('out_of_sync')}2`)
    expect(screen.getByTestId('filter-chip-missing')).toHaveTextContent(`${statusLabel('missing')}0`)
    expect(screen.getByTestId('filter-chip-unknown')).toHaveTextContent(`${statusLabel('unknown')}0`)

    // All 4 rows visible before filtering.
    expect(screen.getAllByTestId(/^secret-row-/)).toHaveLength(4)

    fireEvent.click(screen.getByTestId('filter-chip-out_of_sync'))
    await waitFor(() => expect(screen.getAllByTestId(/^secret-row-/)).toHaveLength(2))
    expect(screen.queryByTestId('secret-row-connection-prod-eu')).not.toBeInTheDocument()
    expect(screen.getByTestId('secret-row-connection-staging-us')).toBeInTheDocument()

    // Clicking the same chip again clears the filter back to "All".
    fireEvent.click(screen.getByTestId('filter-chip-out_of_sync'))
    await waitFor(() => expect(screen.getAllByTestId(/^secret-row-/)).toHaveLength(4))
  })

  it('B1: chip counts follow the search box, and selecting a chip never zeroes the OTHER chips (they stay computed off the search, not the chip filter)', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('filter-chip-in_sync')).toBeInTheDocument())

    // Narrow to "prod" — only the two prod-eu (in_sync) rows match.
    const search = screen.getByPlaceholderText('Search by cluster, addon, secret name, or namespace...')
    fireEvent.change(search, { target: { value: 'prod' } })

    await waitFor(() => expect(screen.getByTestId('filter-chip-in_sync')).toHaveTextContent(`${statusLabel('in_sync')}2`))
    expect(screen.getByTestId('filter-chip-out_of_sync')).toHaveTextContent(`${statusLabel('out_of_sync')}0`)
    expect(screen.getByTestId('filter-chip-all')).toHaveTextContent('All2')

    // Now also select the in_sync chip — the OUT OF SYNC chip must still
    // read the same search-scoped count (0), not zero-from-being-unselected
    // and not the pre-search count either. This is the exact bug: counts
    // were memoized on unifiedRows only, never the search text.
    fireEvent.click(screen.getByTestId('filter-chip-in_sync'))
    await waitFor(() => expect(screen.getAllByTestId(/^secret-row-/)).toHaveLength(2))
    expect(screen.getByTestId('filter-chip-out_of_sync')).toHaveTextContent(`${statusLabel('out_of_sync')}0`)
    expect(screen.getByTestId('filter-chip-in_sync')).toHaveTextContent(`${statusLabel('in_sync')}2`)
  })

  it('B2 (carried through I2 paging removal): the footer states an honest total, and says when a filter narrowed it', async () => {
    const manyRows = Array.from({ length: 25 }, (_, i) => ({
      cluster: `cluster-${String(i).padStart(2, '0')}`,
      state: 'in_sync',
      last_checked: '2026-08-05T00:00:00Z',
    }))
    mockGetManagedSecrets.mockResolvedValue({
      cluster_connection_secrets: manyRows,
      addon_values_secrets: [],
      engines: {
        cluster_connection: { wired: true, interval_seconds: 30 },
        addon_values: { wired: false },
      },
      addon_values_secret_source: 'secrets store',
    })
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-cluster-00')).toBeInTheDocument())
    // I2: no paging — every row is on screen at once, so the footer states
    // the real total plainly, never a page range.
    expect(screen.getByTestId('secrets-summary')).toHaveTextContent('25 secrets')

    // Filtering narrows the total — the summary says so explicitly.
    const search = screen.getByPlaceholderText('Search by cluster, addon, secret name, or namespace...')
    fireEvent.change(search, { target: { value: 'cluster-0' } })
    await waitFor(() => expect(screen.getByTestId('secrets-summary')).toHaveTextContent('filtered from 25'))
  })

  it('B3: the active chip filter and the search text are written to the URL and restored from it on load', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('filter-chip-out_of_sync')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('filter-chip-out_of_sync'))
    await waitFor(() => expect(screen.getByTestId('location-probe')).toHaveTextContent('state=out_of_sync'))

    const search = screen.getByPlaceholderText('Search by cluster, addon, secret name, or namespace...')
    fireEvent.change(search, { target: { value: 'staging' } })
    await waitFor(() => expect(screen.getByTestId('location-probe')).toHaveTextContent('q=staging'))

    // A fresh render seeded with that exact URL comes up already filtered —
    // this is the "survives a reload" half of the pin.
    renderPage(['/secret-sync?state=out_of_sync&q=staging'])
    await waitFor(() => expect(screen.getAllByTestId('filter-chip-out_of_sync').length).toBeGreaterThan(0))
    const chips = screen.getAllByTestId('filter-chip-out_of_sync')
    expect(chips[chips.length - 1]).toHaveAttribute('aria-pressed', 'true')
    const searches = screen.getAllByPlaceholderText('Search by cluster, addon, secret name, or namespace...')
    expect(searches[searches.length - 1]).toHaveValue('staging')
  })

  // SSF-9: a row is no longer "selected" via ?row= on this same page —
  // clicking it navigates to its own full page instead. This pin now
  // covers both halves of that: the click actually changes the route, and
  // an old ?row= link (still reachable via App.tsx's /secrets alias, or a
  // stale bookmark) redirects to the same destination.
  it('SSF-9: clicking a row navigates to its own page at /secret-sync/<key>', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    mockGetClusterComparison.mockResolvedValue({ cluster: { name: 'prod-eu', labels: {}, last_reconcile: null } })
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('secret-row-connection-prod-eu'))

    await waitFor(() => expect(screen.getByTestId('location-probe')).toHaveAttribute('data-pathname', '/secret-sync/connection-prod-eu'))
    expect(await screen.findByTestId('secret-detail-panel')).toBeInTheDocument()
  })

  it('SSF-9: an old ?row=<key> link redirects (replace) to the matching detail page', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    mockGetClusterComparison.mockResolvedValue({ cluster: { name: 'prod-eu', labels: {}, last_reconcile: null } })
    renderPage(['/secret-sync?row=connection-prod-eu'])

    await waitFor(() => expect(screen.getByTestId('location-probe')).toHaveAttribute('data-pathname', '/secret-sync/connection-prod-eu'))
    const panel = await screen.findByTestId('secret-detail-panel')
    expect(panel).toBeInTheDocument()
  })

  it('clicking the connection-engine\'s red error names the cluster, carries a time, and filters the table to that cluster on click', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      ...baseResponse,
      engines: {
        ...baseResponse.engines,
        cluster_connection: {
          ...baseResponse.engines.cluster_connection,
          last_error: "Sharko couldn't reach this cluster's Kubernetes API.",
          last_error_cluster: 'staging-us',
          last_error_at: '2026-08-05T00:10:00Z',
        },
      },
    })
    renderPage()

    // H3: the red line is now one short sentence naming the cluster and
    // what clicking it does — the raw server error text moved into the
    // info hint next to it, reachable by click, not printed inline.
    const errorEl = await screen.findByTestId('engine-error-connection')
    expect(errorEl).toHaveTextContent('staging-us')
    expect(errorEl).toHaveTextContent('click to see it')
    expect(errorEl).not.toHaveTextContent("Sharko couldn't reach this cluster's Kubernetes API.")

    fireEvent.click(within(errorEl).getByRole('button', { name: /A check failed on staging-us/ }))
    await waitFor(() => expect(screen.getAllByTestId(/^secret-row-/)).toHaveLength(2))
    expect(screen.getByTestId('secret-row-connection-staging-us')).toBeInTheDocument()
    expect(screen.queryByTestId('secret-row-connection-prod-eu')).not.toBeInTheDocument()

    // The full error text is still there, one click away.
    fireEvent.click(within(errorEl).getByLabelText('What was the error?'))
    await waitFor(() => expect(screen.getByText("Sharko couldn't reach this cluster's Kubernetes API.")).toBeInTheDocument())
  })

  // P1-B B2: the addon-values engine's red line now carries a cluster and a
  // time exactly like the connection one, and clicks the same way —
  // EngineStat is generic over both engines, so this only needed the
  // backend to start sending the fields and the page to pass onErrorClick.
  it("clicking the addon-values engine's red error names the cluster, carries a time, and filters the table to that cluster on click", async () => {
    mockGetManagedSecrets.mockResolvedValue({
      ...baseResponse,
      engines: {
        ...baseResponse.engines,
        addon_values: {
          ...baseResponse.engines.addon_values,
          last_error: "Sharko couldn't connect to one of the clusters. Check that Sharko can reach that cluster, then click Refresh.",
          last_error_cluster: 'staging-us',
          last_error_at: '2026-08-05T00:10:00Z',
        },
      },
    })
    renderPage()

    const errorEl = await screen.findByTestId('engine-error-values')
    expect(errorEl).toHaveTextContent('staging-us')
    expect(errorEl).toHaveTextContent('click to see it')
    expect(errorEl).not.toHaveTextContent("Sharko couldn't connect to one of the clusters.")

    fireEvent.click(within(errorEl).getByRole('button', { name: /A check failed on staging-us/ }))
    await waitFor(() => expect(screen.getAllByTestId(/^secret-row-/)).toHaveLength(2))
    expect(screen.getByTestId('secret-row-values-staging-us-datadog')).toBeInTheDocument()
    expect(screen.queryByTestId('secret-row-values-prod-eu-datadog')).not.toBeInTheDocument()

    // The full error text is still there, one click away.
    fireEvent.click(within(errorEl).getByLabelText('What was the error?'))
    await waitFor(() =>
      expect(
        screen.getByText("Sharko couldn't connect to one of the clusters. Check that Sharko can reach that cluster, then click Refresh."),
      ).toBeInTheDocument(),
    )
  })

  // P1-B B1: a connection row whose last check FAILED is not the same
  // thing as a row that was never checked at all — but both are honestly
  // "Sharko doesn't know", so both render the same not-checked/unknown
  // family mark. The failure sentence is what tells them apart, in the
  // panel, exactly where a values row's check-failure sentence already
  // shows.
  it("a connection row whose last check failed renders the unknown-family mark (not out-of-sync) and shows the check-failure sentence in the panel", async () => {
    mockGetManagedSecrets.mockResolvedValue({
      ...baseResponse,
      cluster_connection_secrets: [
        ...baseResponse.cluster_connection_secrets,
        {
          cluster: 'spoke-asia',
          secret_namespace: 'argocd',
          secret_name: 'spoke-asia',
          state: 'unknown',
          source: 'git',
          last_checked: '2026-08-05T00:05:00Z',
          last_check_error: 'Sharko could not read Git, so this check did not finish. Check that Sharko can reach your Git host, then click Refresh.',
        },
      ],
    })
    renderPage()

    const row = await screen.findByTestId('secret-row-connection-spoke-asia')
    const dot = within(row).getByTestId('status-dot')
    // Hollow/still — the same mark a genuinely never-checked row gets,
    // never the filled amber out_of_sync dot.
    expect(dot).toHaveAttribute('data-hollow', 'true')
    expect(dot).toHaveAttribute('data-status', 'unknown')
    expect(within(row).getByTestId('status-mark')).not.toHaveTextContent(/out of sync/i)

    // Story 2: the panel is the reconciliation view — the failed check
    // arrives as the server's own unknown-state reason, verbatim.
    mockGetConnectionReconciliation.mockResolvedValue(
      reconViewFixture({
        cluster: 'spoke-asia',
        sync: {
          state: 'unknown',
          verification_scope: 'none',
          approval_required: false,
          reason: 'Sharko could not read Git, so this check did not finish. Check that Sharko can reach your Git host, then click Refresh.',
          checked_at: '2026-08-05T00:05:00Z',
        },
      }),
    )
    fireEvent.click(row)
    const panel = await screen.findByTestId('secret-detail-panel')
    expect(await within(panel).findByTestId('recon-sync-headline')).toHaveTextContent(CONNECTION_SENTENCES.headlineUnknownCheckFailed)
    expect(within(panel).getByTestId('recon-sync-reason')).toHaveTextContent(
      'Sharko could not read Git, so this check did not finish. Check that Sharko can reach your Git host, then click Refresh.',
    )
  })

  // P2-D D3: a connection row whose self-managed secret keeps getting
  // reverted shows a quiet warning in the panel, once the streak reaches 3.
  it('P2-D: a connection row with fight_count >= 3 shows the quiet fight warning in the panel', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      ...baseResponse,
      cluster_connection_secrets: [
        ...baseResponse.cluster_connection_secrets,
        {
          cluster: 'byo-cluster',
          secret_namespace: 'argocd',
          secret_name: 'byo-cluster',
          state: 'in_sync',
          source: 'git',
          last_checked: '2026-08-05T00:05:00Z',
          fight_count: 4,
        },
      ],
    })
    renderPage()

    const row = await screen.findByTestId('secret-row-connection-byo-cluster')
    fireEvent.click(row)
    const panel = await screen.findByTestId('secret-detail-panel')
    expect(within(panel).getByTestId('fight-warning')).toHaveTextContent(
      'Something keeps changing this secret back — Sharko has re-applied it 4 times in a row.',
    )
  })

  // P2-D D3: a values row with a fight_count below 3 (or a connection row
  // below 3) must stay quiet — the warning is only for a real, sustained
  // pattern, never a single blip.
  it('P2-D: a connection row with fight_count below 3 shows no fight warning', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      ...baseResponse,
      cluster_connection_secrets: [
        ...baseResponse.cluster_connection_secrets,
        {
          cluster: 'byo-cluster',
          secret_namespace: 'argocd',
          secret_name: 'byo-cluster',
          state: 'in_sync',
          source: 'git',
          last_checked: '2026-08-05T00:05:00Z',
          fight_count: 2,
        },
      ],
    })
    renderPage()

    const row = await screen.findByTestId('secret-row-connection-byo-cluster')
    fireEvent.click(row)
    const panel = await screen.findByTestId('secret-detail-panel')
    expect(within(panel).queryByTestId('fight-warning')).not.toBeInTheDocument()
  })

  // P2-D D3: the values-side counterpart — a secret whose last 3 checks
  // failed in a row shows its own quiet warning.
  it('P2-D: a values row with consecutive_failures >= 3 shows the quiet consecutive-failures warning in the panel', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      ...baseResponse,
      addon_values_secrets: [
        ...baseResponse.addon_values_secrets,
        {
          cluster: 'staging-us',
          addon: 'grafana',
          secret_name: 'grafana-secret',
          secret_namespace: 'monitoring',
          state: 'unknown',
          source: 'AWS Secrets Manager',
          last_checked: '2026-08-05T00:05:00Z',
          last_check_error: "Sharko couldn't connect to one of the clusters.",
          consecutive_failures: 3,
        },
      ],
    })
    renderPage()

    const row = await screen.findByTestId('secret-row-values-staging-us-grafana')
    fireEvent.click(row)
    const panel = await screen.findByTestId('secret-detail-panel')
    expect(within(panel).getByTestId('consecutive-failures-warning')).toHaveTextContent(
      'The last 3 checks of this secret failed in a row.',
    )
  })

  it('H2: the status word is plain dark ink for every state — colour lives on the status dot only', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getAllByTestId('status-mark').length).toBeGreaterThan(0))
    for (const mark of screen.getAllByTestId('status-mark')) {
      // The word's own className never carries a status colour (green/
      // amber/red) — those live on the nested <StatusDot> only.
      expect(mark.className).not.toMatch(/text-(green|amber|red)-\d/)
    }
  })

  it('H3: the "not checked yet" mark is a hollow ring — a different SHAPE from the filled in-sync dot, not just a different colour', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      cluster_connection_secrets: [
        { cluster: 'prod-eu', state: 'in_sync' },
        { cluster: 'staging-us', state: 'unknown' },
      ],
      addon_values_secrets: [],
      engines: { cluster_connection: { wired: true, interval_seconds: 30 }, addon_values: { wired: false } },
      addon_values_secret_source: 'secrets store',
    })
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument())
    // Scoped to each ROW's own dot — the filter chips above also render
    // StatusDot for their own glyphs, which isn't what this pin is about.
    const inSyncDot = within(screen.getByTestId('secret-row-connection-prod-eu')).getByTestId('status-dot')
    const unknownDot = within(screen.getByTestId('secret-row-connection-staging-us')).getByTestId('status-dot')
    expect(inSyncDot).toHaveAttribute('data-hollow', 'false')
    expect(unknownDot).toHaveAttribute('data-hollow', 'true')
  })

  // Story 2 (connection-reconciliation epic): a connection row's page is
  // the reconciliation view — identity and purpose stay; the verdict, the
  // drift groups and every sentence come from the reconciliation endpoint.
  it('clicking a connection-secret row opens the reconciliation view with identity, purpose, and the drift it reports', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    mockGetConnectionReconciliation.mockResolvedValue(
      reconViewFixture({
        cluster: 'staging-us',
        sync: {
          state: 'out_of_sync',
          verification_scope: 'full',
          approval_required: false,
          reason: CONNECTION_SENTENCES.reasonOutOfSyncLabelsOnly,
          checked_at: '2026-08-13T12:00:00Z',
        },
        drift: {
          connection_configuration: [],
          credential_material: [],
          addon_labels: [{ path: 'metadata.labels[addons.sharko.dev/datadog]', status: 'missing', expected: 'enabled' }],
          not_checked: [],
        },
        plan: { action: 'sync_addon_labels', action_scopes: ['metadata.labels'] },
      }),
    )
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-staging-us')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('secret-row-connection-staging-us'))

    const panel = await screen.findByTestId('secret-detail-panel')
    expect(within(panel).getByText(/Connects/)).toBeInTheDocument()
    expect(await within(panel).findByTestId('recon-sync-headline')).toHaveTextContent(CONNECTION_SENTENCES.headlineOutOfSync)
    const labels = within(panel).getByTestId('recon-drift-labels')
    // Human label first, raw path secondary — both name the drifted key.
    expect(within(labels).getAllByText(/datadog/).length).toBeGreaterThanOrEqual(1)
  })

  // Story 2: the identity block states the desired git file and revision —
  // 7-char short SHA visible, the full commit one hover away, same rule the
  // old provenance line pinned.
  it('the connection page states which git file and revision define it, short SHA with the full commit on hover', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    mockGetConnectionReconciliation.mockResolvedValue(reconViewFixture({ cluster: 'staging-us' }))
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-staging-us')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('secret-row-connection-staging-us'))

    const panel = await screen.findByTestId('secret-detail-panel')
    const identity = await within(panel).findByTestId('recon-identity')
    expect(identity.textContent).toContain('configuration/managed-clusters.yaml')
    const shortSha = within(identity).getByTestId('recon-desired-revision')
    expect(shortSha).toHaveTextContent('abcdef1')
    expect(shortSha.title).toBe('Full commit: abcdef1234567890abcdef1234567890abcdef12')
  })

  // Story 2: a broken CONNECTION row carries no UI-computed drift blame or
  // self-heal promise anymore — the server's plan.automatic sentence is the
  // one allowed automatic promise, rendered verbatim.
  it('a broken connection row shows the server plan sentence verbatim, never the old UI-computed promises', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    mockGetConnectionReconciliation.mockResolvedValue(
      reconViewFixture({
        cluster: 'staging-us',
        sync: {
          state: 'out_of_sync',
          verification_scope: 'full',
          approval_required: false,
          reason: CONNECTION_SENTENCES.reasonOutOfSyncLabelsOnly,
          checked_at: '2026-08-13T12:00:00Z',
        },
        drift: {
          connection_configuration: [],
          credential_material: [],
          addon_labels: [{ path: 'metadata.labels[datadog]', status: 'missing', expected: 'enabled' }],
          not_checked: [],
        },
        // TEMPORARY — hand-copied from api.planAutomaticLabelSync, awaiting
        // the generated import. The value that used to sit here was written
        // in this file and no server has ever sent it.
        plan: { action: 'none', action_scopes: [], automatic: CONNECTION_SENTENCES.planAutomaticLabelSync },
      }),
    )
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-staging-us')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('secret-row-connection-staging-us'))

    const panel = await screen.findByTestId('secret-detail-panel')
    // Full-string equality, not toHaveTextContent's substring match: a
    // shortened or extended sentence must fail here, not slip through.
    expect((await within(panel).findByTestId('recon-plan-automatic')).textContent).toBe(
      CONNECTION_SENTENCES.planAutomaticLabelSync,
    )
    // The old UI-computed sentences are gone.
    expect(within(panel).queryByTestId('detail-drift-source')).not.toBeInTheDocument()
    // The browser's own promise element is gone for good — it was removed,
    // not reworded, so this stays as the guard against it reappearing.
    expect(within(panel).queryByTestId('detail-self-heals')).not.toBeInTheDocument()
    // This row self-heals, so it is not waiting on the reader either.
    expect(within(panel).queryByTestId('detail-awaiting-sync')).not.toBeInTheDocument()
    // The fragment, so a future rewording of the browser's self-heal sentence
    // cannot slip past a guard pinned to text nobody renders anymore.
    expect(panel.textContent ?? '').not.toContain('Sharko will fix this')
    expect(panel.textContent ?? '').not.toContain('on the next pass')
    expect(panel.textContent ?? '').not.toContain('Waiting for Sync addon labels.')
  })

  // P2-C3: the in-sync row (prod-eu) must show neither the drift sentence
  // nor the self-heal promise — the old condition never covered a healthy
  // row, and restoring the sentences into the conclusion didn't change
  // that condition.
  it('an in-sync connection row shows no self-heal promise and no drift blame', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('secret-row-connection-prod-eu'))

    const panel = await screen.findByTestId('secret-detail-panel')
    expect(within(panel).queryByTestId('detail-self-heals')).not.toBeInTheDocument()
    // A healthy row is neither self-healing anything nor waiting on the
    // reader — the whole line stays off, under either id.
    expect(within(panel).queryByTestId('detail-awaiting-sync')).not.toBeInTheDocument()
    expect(within(panel).queryByTestId('detail-drift-source')).not.toBeInTheDocument()
  })

  // The removal covers 'missing' (either row kind), not just out-of-sync
  // connection rows — pinned here with the values-secret fixture used
  // elsewhere in this file (spoke-asia, state: 'missing'). A values row is
  // also the case that proved the old sentence could not simply be reworded
  // to name Git: a values secret is rebuilt from the configured secrets
  // store, not from Git at all.
  it('shows NO self-heal promise for a missing addon-values row, and no drift sentence (values rows never carry drift_source)', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      cluster_connection_secrets: [],
      addon_values_secrets: [
        {
          cluster: 'spoke-asia',
          addon: 'datadog',
          secret_name: 'datadog-secrets',
          secret_namespace: 'datadog',
          state: 'missing',
          source: 'AWS Secrets Manager',
          puts_back_on_its_own: true,
        },
      ],
      engines: {
        cluster_connection: { wired: true, enabled: true, interval_seconds: 30 },
        addon_values: { wired: true, enabled: true, interval_seconds: 300 },
      },
      addon_values_secret_source: 'AWS Secrets Manager',
    })
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-values-spoke-asia-datadog')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('secret-row-values-spoke-asia-datadog'))

    const panel = await screen.findByTestId('secret-detail-panel')
    const conclusion = within(panel).getByTestId('detail-health-conclusion')
    // Positive first: the panel still tells the reader what is wrong. The
    // conclusion word and the verdict sentence are what carry that now.
    expect(within(conclusion).getByTestId('detail-conclusion-label').textContent).toBeTruthy()
    expect(within(conclusion).getByTestId('diff-verdict').textContent).toBeTruthy()
    // The browser's self-heal promise is GONE, not reworded. This page
    // receives no plan sentence from the server for a fleet row, so any
    // sentence here about what Sharko will do on its own was written by the
    // browser. Asserted on the element AND by fragment, because the element
    // could come back under a new id and the words could come back under a
    // new element.
    expect(within(panel).queryByTestId('detail-self-heals')).not.toBeInTheDocument()
    expect(panel.textContent ?? '').not.toContain('Sharko will fix this')
    expect(panel.textContent ?? '').not.toContain('nobody has to ask for it')
    expect(panel.textContent ?? '').not.toContain('on its own')
    // The old machinery wording, banned: "pass" is Sharko's internals.
    expect(panel.textContent ?? '').not.toContain('on the next pass')
    // A self-healing row is not waiting on the reader either, so the
    // remaining half of that line stays off too.
    expect(within(panel).queryByTestId('detail-awaiting-sync')).not.toBeInTheDocument()
    expect(within(panel).queryByTestId('detail-drift-source')).not.toBeInTheDocument()
  })

  // LO-127: the row field is puts_back_on_its_own (it was self_heals, which
  // read like the self-heal setting). The page reads the new name both ways.
  it('a row the server says is NOT put back on its own waits for the reader (LO-127)', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      cluster_connection_secrets: [],
      addon_values_secrets: [
        {
          cluster: 'spoke-asia',
          addon: 'datadog',
          secret_name: 'datadog-secrets',
          secret_namespace: 'datadog',
          state: 'missing',
          source: 'AWS Secrets Manager',
          puts_back_on_its_own: false,
        },
      ],
      engines: {
        cluster_connection: { wired: true, enabled: true, interval_seconds: 30 },
        addon_values: { wired: true, enabled: false, interval_seconds: 300 },
      },
      addon_values_secret_source: 'AWS Secrets Manager',
    })
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-values-spoke-asia-datadog')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('secret-row-values-spoke-asia-datadog'))

    const panel = await screen.findByTestId('secret-detail-panel')
    expect(within(panel).getByTestId('detail-awaiting-sync').textContent).toBe('Waiting for Sync.')
  })

  it('a values-secret row never fires the label-drift comparison — its verdict comes from the row state alone', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-values-staging-us-datadog')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('secret-row-values-staging-us-datadog'))

    const panel = await screen.findByTestId('secret-detail-panel')
    expect(within(panel).getByText(/Carries values for addon/)).toBeInTheDocument()
    // SSF-12: the ONE health conclusion states the source once, inside the
    // verdict sentence itself — never "Git" for a values row.
    expect(within(panel).getByTestId('diff-verdict')).toHaveTextContent('The cluster copy does not match AWS Secrets Manager.')
    expect(within(panel).getByTestId('detail-repair-note')).toHaveTextContent(
      'Sync will update the cluster copy to match AWS Secrets Manager.',
    )

    // S8: the mapped canned sentence shows, plainly labeled as a failed
    // check — never implying the state itself is the report of drift.
    expect(within(panel).getByTestId('last-check-error')).toHaveTextContent(
      "The last check failed: Sharko couldn't fetch this secret's value from the vault.",
    )

    // Never a label-drift fetch for a values row — that comparison is a
    // connection-secret thing and a values secret's content must never
    // reach the browser.
    expect(mockGetClusterComparison).not.toHaveBeenCalled()
  })

  // A different (in-sync) values row shows the matching verdict, still
  // with no label-drift call. SSF-8: a values row's match sentence names
  // its real source, never "Git" — that word is reserved for connection
  // rows, which really are checked against git. SSF-9: each row is its own
  // page now, so this is its own direct-load test rather than a second
  // click inside the same still-open panel.
  it('an in-sync values row\'s verdict names its real source, never "Git", and never fires the label-drift comparison', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage(['/secret-sync/values-prod-eu-datadog'])

    const panel = await screen.findByTestId('secret-detail-panel')
    await waitFor(() =>
      expect(within(panel).getByTestId('diff-verdict')).toHaveTextContent('The cluster copy matches AWS Secrets Manager. No action is needed.'),
    )
    expect(mockGetClusterComparison).not.toHaveBeenCalled()
  })

  it('shows an info hint next to the action ONLY when it is genuinely disabled, with the correct accessible label (S7.1)', async () => {
    const user = userEvent.setup()
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument())

    // prod-eu is in_sync — the action is disabled and carries a hint.
    // HL-1: on a connection row the action reads "Sync addon labels"
    // (renamed by the Round 3 ruling, 2026-08-16).
    await user.click(screen.getByRole('button', { name: 'Actions for prod-eu' }))
    const syncItemDisabled = await screen.findByRole('menuitem', { name: /Sync addon labels/ })
    expect(within(syncItemDisabled).getByLabelText('Why is Sync addon labels unavailable?')).toBeInTheDocument()
    // Check now is always enabled here — it must carry NO hint at all.
    const refreshItem = screen.getByRole('menuitem', { name: /Check now/ })
    expect(within(refreshItem).queryByLabelText(/Why is Check now unavailable\?/)).not.toBeInTheDocument()
    await user.keyboard('{Escape}')

    // staging-us is out_of_sync — the action is enabled and must carry NO hint.
    await user.click(screen.getByRole('button', { name: 'Actions for staging-us' }))
    const syncItemEnabled = await screen.findByRole('menuitem', { name: /Sync addon labels/ })
    expect(within(syncItemEnabled).queryByLabelText(/Why is Sync addon labels unavailable\?/)).not.toBeInTheDocument()
  })

  // ───────────────────────────────────────────────────────────────────────
  // P1-A — a secret Sharko did not create
  // ───────────────────────────────────────────────────────────────────────

  it('renders a foreign row with its own status mark and word', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      ...baseResponse,
      addon_values_secrets: [
        {
          cluster: 'prod-eu',
          addon: 'eso',
          secret_name: 'eso-creds',
          secret_namespace: 'external-secrets',
          state: 'foreign',
          source: 'AWS Secrets Manager',
          last_checked: '2026-08-05T00:00:00Z',
        },
      ],
    })
    renderPage()

    const row = await screen.findByTestId('secret-row-values-prod-eu-eso')
    // SSF-8 word pass: "Foreign" → "Managed elsewhere".
    expect(within(row).getByText('Managed elsewhere')).toBeInTheDocument()
    const dot = within(row).getAllByTestId('status-dot')[0]
    expect(dot).toHaveAttribute('data-status', 'foreign')
    // Neither red nor amber — foreign is a boundary, not damage.
    expect(dot.className).not.toMatch(/red|amber/)
  })

  it('disables Sync on a foreign row with the exact sentence', async () => {
    const user = userEvent.setup()
    mockGetManagedSecrets.mockResolvedValue({
      ...baseResponse,
      cluster_connection_secrets: [],
      addon_values_secrets: [
        {
          cluster: 'prod-eu',
          addon: 'eso',
          secret_name: 'eso-creds',
          secret_namespace: 'external-secrets',
          state: 'foreign',
          source: 'AWS Secrets Manager',
        },
      ],
    })
    renderPage()

    await screen.findByTestId('secret-row-values-prod-eu-eso')
    await user.click(screen.getByRole('button', { name: 'Actions for prod-eu / eso' }))
    const syncItem = await screen.findByRole('menuitem', { name: /Sync/ })
    expect(syncItem).toHaveAttribute('aria-disabled', 'true')
    await user.click(within(syncItem).getByLabelText('Why is Sync unavailable?'))
    await waitFor(() =>
      // Imported, not re-typed — the words themselves are pinned in
      // ui/src/__tests__/browserAuthoredPromises.test.ts.
      expect(screen.getByText(FOREIGN_OWNER_FACT)).toBeInTheDocument(),
    )
  })

  // P1-B symmetry fix: a values row whose last check FAILED now renders
  // "unknown" (never out_of_sync — see the Go-side
  // TestAddonValuesSecretRowState_ErrorOutcomeIsUnknownNotOutOfSync). This
  // pins the UI-side consequence the coordinator asked to verify: Sync
  // must stay disabled for it, exactly like any other unknown row — a
  // failed check must never leave Sync looking like a safe action to take.
  it('disables Sync on a values row whose last check failed (state unknown) with the "click Check now first" reason', async () => {
    const user = userEvent.setup()
    mockGetManagedSecrets.mockResolvedValue({
      ...baseResponse,
      cluster_connection_secrets: [],
      addon_values_secrets: [
        {
          cluster: 'prod-eu',
          addon: 'eso',
          secret_name: 'eso-creds',
          secret_namespace: 'external-secrets',
          state: 'unknown',
          source: 'AWS Secrets Manager',
          last_check_error: "Sharko couldn't connect to this cluster.",
        },
      ],
    })
    renderPage()

    const row = await screen.findByTestId('secret-row-values-prod-eu-eso')
    const dot = within(row).getByTestId('status-dot')
    expect(dot).toHaveAttribute('data-hollow', 'true')
    expect(dot).toHaveAttribute('data-status', 'unknown')

    await user.click(screen.getByRole('button', { name: 'Actions for prod-eu / eso' }))
    const syncItem = await screen.findByRole('menuitem', { name: /Sync/ })
    expect(syncItem).toHaveAttribute('aria-disabled', 'true')
    await user.click(within(syncItem).getByLabelText('Why is Sync unavailable?'))
    await waitFor(() => expect(screen.getByText('Click Check now first to check this secret.')).toBeInTheDocument())
    await user.keyboard('{Escape}')

    // And the panel shows the failure sentence, same as the connection-row
    // symmetry test above.
    fireEvent.click(row)
    const panel = await screen.findByTestId('secret-detail-panel')
    expect(within(panel).getByTestId('last-check-error')).toHaveTextContent(
      "The last check failed: Sharko couldn't connect to this cluster.",
    )
  })

  // G3 (gitops-proud P4-G): the rank table got more honest — missing
  // outranks out_of_sync now (nothing exists to Sync onto, a harder stop
  // than a wrong value Sync can overwrite), and foreign keeps its seat
  // right after the two real comparisons.
  it('sorts missing first, then out-of-sync, then foreign, then never-checked (G3 worst-first)', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      ...baseResponse,
      cluster_connection_secrets: [],
      addon_values_secrets: [
        { cluster: 'c-unknown', addon: 'a', state: 'unknown', source: 'AWS Secrets Manager' },
        { cluster: 'c-foreign', addon: 'a', state: 'foreign', source: 'AWS Secrets Manager' },
        { cluster: 'c-missing', addon: 'a', state: 'missing', source: 'AWS Secrets Manager' },
        { cluster: 'c-drift', addon: 'a', state: 'out_of_sync', source: 'AWS Secrets Manager' },
      ],
    })
    renderPage()

    await screen.findByTestId('secret-row-values-c-drift-a')
    const order = screen.getAllByTestId(/^secret-row-/).map((r) => r.getAttribute('data-testid'))
    expect(order).toEqual([
      'secret-row-values-c-missing-a',
      'secret-row-values-c-drift-a',
      'secret-row-values-c-foreign-a',
      'secret-row-values-c-unknown-a',
    ])
  })

  // G3: both rows are the exact same "unknown" state word — the ONLY
  // difference between them is whether the last check actually failed
  // (last_check_error set) — and a failed check sorts ahead of a row
  // that's simply never been looked at.
  it('sorts a check-failed row ahead of a genuinely never-checked row — both "unknown" (G3)', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      ...baseResponse,
      cluster_connection_secrets: [],
      addon_values_secrets: [
        { cluster: 'c-not-checked', addon: 'a', state: 'unknown', source: 'AWS Secrets Manager' },
        {
          cluster: 'c-check-failed',
          addon: 'a',
          state: 'unknown',
          source: 'AWS Secrets Manager',
          last_check_error: "Sharko couldn't connect to this cluster.",
        },
      ],
    })
    renderPage()

    await screen.findByTestId('secret-row-values-c-not-checked-a')
    const order = screen.getAllByTestId(/^secret-row-/).map((r) => r.getAttribute('data-testid'))
    expect(order).toEqual(['secret-row-values-c-check-failed-a', 'secret-row-values-c-not-checked-a'])
  })

  // P1-A A3 — a connection row's Check now checks every cluster, and the
  // toast says so instead of implying one cluster was singled out.
  it("a connection row's Check now names the real blast radius in its toast", async () => {
    const user = userEvent.setup()
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    mockReconcileCluster.mockResolvedValue({ status: 'accepted', message: 'checking' })
    renderPage()

    await screen.findByTestId('secret-row-connection-staging-us')
    await user.click(screen.getByRole('button', { name: 'Actions for staging-us' }))
    await user.click(await screen.findByRole('menuitem', { name: /Check now/ }))

    await waitFor(() => expect(mockReconcileCluster).toHaveBeenCalledWith('staging-us'))
    await waitFor(() =>
      expect(mockShowToast).toHaveBeenCalledWith("Checking every cluster's connection secret now, staging-us included.", 'success'),
    )
  })

  it('search narrows the table across both secret kinds', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument())
    const search = screen.getByPlaceholderText('Search by cluster, addon, secret name, or namespace...')
    fireEvent.change(search, { target: { value: 'staging' } })

    await waitFor(() => expect(screen.getAllByTestId(/^secret-row-/)).toHaveLength(2))
    expect(screen.queryByTestId('secret-row-connection-prod-eu')).not.toBeInTheDocument()
    expect(screen.getByTestId('secret-row-connection-staging-us')).toBeInTheDocument()
    expect(screen.getByTestId('secret-row-values-staging-us-datadog')).toBeInTheDocument()
  })

  it('I2: a long combined list has no pagination controls — every row renders at once under a scrolling, sticky-header table', async () => {
    const manyRows = Array.from({ length: 25 }, (_, i) => ({
      cluster: `cluster-${String(i).padStart(2, '0')}`,
      state: 'in_sync',
      last_checked: '2026-08-05T00:00:00Z',
    }))
    mockGetManagedSecrets.mockResolvedValue({
      cluster_connection_secrets: manyRows,
      addon_values_secrets: [],
      engines: {
        cluster_connection: { wired: true, interval_seconds: 30 },
        addon_values: { wired: false },
      },
      addon_values_secret_source: 'secrets store',
    })
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-cluster-00')).toBeInTheDocument())
    // Every one of the 25 rows is in the DOM at once — no page 2 to click
    // Next into.
    expect(screen.getByTestId('secret-row-connection-cluster-24')).toBeInTheDocument()
    expect(screen.getAllByTestId(/^secret-row-/)).toHaveLength(25)

    // No page-size selector, no Prev/Next, no page-number buttons — the
    // shared PaginationControls/PageSizeSelector widgets are gone from
    // this page (they stay in use elsewhere — AddonCatalog, Clusters,
    // Observability, PullRequestsPanel).
    expect(screen.queryByText('Rows per page:')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Next' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Prev' })).not.toBeInTheDocument()

    // The table lives inside a scrolling frame with a sticky header, not a
    // plain overflow-hidden box.
    const header = screen.getByText('Status').closest('thead')
    expect(header).toHaveClass('sticky')
    // The scroll frame is an ANCESTOR div of the table (possibly not the
    // nearest one — the shared Table component wraps its own <table> in a
    // horizontal-scroll div first), so search up by class rather than
    // assuming a fixed nesting depth.
    const scrollFrame = header?.closest('div.overflow-y-auto')
    expect(scrollFrame).not.toBeNull()
  })

  it('the detail page has a link to the cluster/addon page that navigates there', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('secret-row-connection-prod-eu'))

    const link = await screen.findByTestId('detail-view-page-link')
    fireEvent.click(link)
    await waitFor(() => expect(screen.getByTestId('location-probe')).toHaveAttribute('data-pathname', '/clusters/prod-eu'))
  })

  it('a values row\'s "View addon page" link navigates to the addon page', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    // SSF-9: each row now has its own page — this checks a values row's
    // link straight from its own URL rather than clicking through the list
    // (the list is a different route from the detail page now).
    renderPage(['/secret-sync/values-prod-eu-datadog'])

    const link = await screen.findByTestId('detail-view-page-link')
    fireEvent.click(link)
    await waitFor(() => expect(screen.getByTestId('location-probe')).toHaveAttribute('data-pathname', '/addons/datadog'))
  })

  it('reports an engine as not running, rather than fabricating cadence info, when it is not wired', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      cluster_connection_secrets: [],
      addon_values_secrets: [],
      engines: {
        cluster_connection: { wired: false },
        addon_values: { wired: false },
      },
      addon_values_secret_source: 'secrets store',
    })
    renderPage()

    await waitFor(() => expect(screen.getAllByText('Not running on this server.')).toHaveLength(2))
  })

  // W3-6b (product owner's exact contract): a wired engine that has never
  // completed a run says "Not run yet" — never the old em-dash sentence
  // ("Sharko last ran a check —."), never a fabricated time.
  it('says "Not run yet" for a wired engine with no completed run', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      cluster_connection_secrets: [],
      addon_values_secrets: [],
      engines: {
        cluster_connection: { wired: true, enabled: true, interval_seconds: 30 },
        addon_values: { wired: true, enabled: true, interval_seconds: 300 },
      },
      addon_values_secret_source: 'secrets store',
    })
    renderPage()

    await waitFor(() => expect(screen.getAllByText('Not run yet')).toHaveLength(2))
    expect(screen.queryByText(/Sharko last ran a check/)).not.toBeInTheDocument()
  })

  // W3-6b — the flip side of the same contract: once a run has completed,
  // the strip shows the real sentence with the real time, never "Not run
  // yet".
  it('shows "Sharko last ran a check" once a run has completed, not "Not run yet"', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      cluster_connection_secrets: [],
      addon_values_secrets: [],
      engines: {
        cluster_connection: { wired: true, enabled: true, interval_seconds: 30, last_run: '2026-08-05T00:00:00Z' },
        addon_values: { wired: true, enabled: true, interval_seconds: 300, last_run: '2026-08-04T23:55:00Z' },
      },
      addon_values_secret_source: 'secrets store',
    })
    renderPage()

    await waitFor(() => expect(screen.getAllByText(/Sharko last ran a check/)).toHaveLength(2))
    expect(screen.queryByText('Not run yet')).not.toBeInTheDocument()
  })

  // I3 (gitops-proud P4-I, D2) — the values engine's off switch. `enabled`
  // false is a DIFFERENT state from `wired` false ("not running on this
  // server at all") — an admin turned a real, running engine off, and the
  // strip says so plainly, in the engine's own words, not a generic
  // "not running" line that would suggest something is broken.
  it('says the addon values engine is switched off when an admin has turned it off — and leaves the connection engine alone', async () => {
    mockGetManagedSecrets.mockResolvedValue({
      cluster_connection_secrets: [],
      addon_values_secrets: [],
      engines: {
        cluster_connection: { wired: true, enabled: true, interval_seconds: 30, last_run: '2026-08-05T00:00:00Z' },
        addon_values: { wired: true, enabled: false, interval_seconds: 300, last_run: '2026-08-04T23:00:00Z' },
      },
      addon_values_secret_source: 'secrets store',
    })
    renderPage()

    await waitFor(() => expect(screen.getByTestId('engine-off-values')).toHaveTextContent('Addon values engine is switched off. Check now and Sync still work row by row.'))
    // The connection engine has no off switch — it still reports its
    // ordinary cadence sentence, never the off sentence.
    expect(screen.queryByTestId('engine-off-connection')).not.toBeInTheDocument()
    expect(screen.getByText(/Sharko last ran a check/)).toBeInTheDocument()
  })

  // P1-A A3 — "Check all now" (renamed from "Refresh all" in the H3 word
  // pass) checks both engines and writes to neither. The second assertion
  // is the one that matters: triggerSecretsReconcile runs the pass that
  // CREATES and ROTATES secrets, so a read-only check must never reach it.
  it('Check all now checks both engines and never fires the values write pass', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    mockCheckAllAddonValuesSecrets.mockResolvedValue({ status: 'ok' })
    mockReconcileCluster.mockResolvedValue({ status: 'ok', message: 'triggered' })
    renderPage()

    await waitFor(() => expect(screen.getByTestId('refresh-all')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('refresh-all'))

    await waitFor(() => expect(mockCheckAllAddonValuesSecrets).toHaveBeenCalled())
    expect(mockTriggerSecretsReconcile).not.toHaveBeenCalled()
    // Any real cluster name works — the endpoint checks every cluster
    // regardless of which cluster name is in the path.
    expect(mockReconcileCluster).toHaveBeenCalledWith('prod-eu')
  })

  // ep3 fix 7 — the toast says exactly what the button did. The one
  // connection check covers every cluster, so the sentence may say "every
  // cluster connection"; with no connection rows it must not say that.
  it('Check all now says what it started: connections and addon values', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    mockCheckAllAddonValuesSecrets.mockResolvedValue({ status: 'ok' })
    mockReconcileCluster.mockResolvedValue({ status: 'ok', message: 'triggered' })
    mockShowToast.mockClear()
    renderPage()
    await waitFor(() => expect(screen.getByTestId('refresh-all')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('refresh-all'))
    await waitFor(() =>
      expect(mockShowToast).toHaveBeenCalledWith(
        'Checking every cluster connection and every addon value now. Nothing is written.',
        'success',
      ),
    )
  })

  it('Check all now with no connection rows only claims the addon values', async () => {
    mockGetManagedSecrets.mockResolvedValue({ ...baseResponse, cluster_connection_secrets: [] })
    mockCheckAllAddonValuesSecrets.mockResolvedValue({ status: 'ok' })
    mockReconcileCluster.mockClear()
    mockShowToast.mockClear()
    renderPage()
    await waitFor(() => expect(screen.getByTestId('refresh-all')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('refresh-all'))
    await waitFor(() =>
      expect(mockShowToast).toHaveBeenCalledWith(
        'Checking every addon value now. There are no cluster connections to check. Nothing is written.',
        'success',
      ),
    )
    expect(mockReconcileCluster).not.toHaveBeenCalled()
  })

  it('Check all now names the part that could not start', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    mockCheckAllAddonValuesSecrets.mockResolvedValue({ status: 'ok' })
    mockReconcileCluster.mockRejectedValue(new Error('boom'))
    mockShowToast.mockClear()
    renderPage()
    await waitFor(() => expect(screen.getByTestId('refresh-all')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('refresh-all'))
    await waitFor(() =>
      expect(mockShowToast).toHaveBeenCalledWith(
        'Could not start the check for cluster connections. The check for addon values did start.',
        'error',
      ),
    )
    expect(mockShowToast).not.toHaveBeenCalledWith(expect.stringContaining('every cluster connection'), 'success')
    expect(mockShowToast).not.toHaveBeenCalledWith('Could not start the check for cluster connections.', 'error')
  })

  it('Check all now says the other half started when only the addon values half failed (ep3 review G6)', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    mockCheckAllAddonValuesSecrets.mockRejectedValue(new Error('boom'))
    mockReconcileCluster.mockResolvedValue({})
    mockShowToast.mockClear()
    renderPage()
    await waitFor(() => expect(screen.getByTestId('refresh-all')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('refresh-all'))
    await waitFor(() =>
      expect(mockShowToast).toHaveBeenCalledWith(
        'Could not start the check for addon values. The check for cluster connections did start.',
        'error',
      ),
    )
  })

  it('Check all now keeps the plain sentence when both halves failed (ep3 review G6)', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    mockCheckAllAddonValuesSecrets.mockRejectedValue(new Error('boom'))
    mockReconcileCluster.mockRejectedValue(new Error('boom'))
    mockShowToast.mockClear()
    renderPage()
    await waitFor(() => expect(screen.getByTestId('refresh-all')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('refresh-all'))
    await waitFor(() =>
      expect(mockShowToast).toHaveBeenCalledWith(
        'Could not start the check for cluster connections and addon values.',
        'error',
      ),
    )
  })

  // P1-A A3 — the help text has to describe what the button actually does.
  it('Check all now says plainly that it only checks', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('refresh-all')).toBeInTheDocument())
    fireEvent.click(screen.getByLabelText('What does Check all now do?'))

    // LO-54: the old text said it checks "every secret against its source",
    // but the cluster logins are read by their own schedule, not by this button.
    await waitFor(() =>
      expect(
        screen.getByText(
          "Asks Sharko to check every connection secret's labels against Git and every addon value against your secrets store. Checking only: nothing is written. Sharko reads the cluster logins on its own schedule, about every 15 minutes. Each connection page shows when it last did.",
        ),
      ).toBeInTheDocument(),
    )
    expect(screen.queryByText(/check every secret against its source/)).not.toBeInTheDocument()
  })

  // G4: dark-mode "selected" stopped borrowing StatusMark's teal (which
  // reads as "in sync" next to a row that genuinely is) — it's the house
  // navy in both themes now, same as the pagination controls.
  it('never uses the status-teal colour for a selected state, even in dark mode (G4)', async () => {
    const user = userEvent.setup()
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('group-by-addon')).toBeInTheDocument())
    expect(screen.getByTestId('group-by-none').className).not.toMatch(/teal/)

    await user.click(screen.getByTestId('group-by-addon'))
    expect(screen.getByTestId('group-by-addon').className).not.toMatch(/teal/)

    await user.click(screen.getByTestId('filter-chip-in_sync'))
    expect(screen.getByTestId('filter-chip-in_sync').className).not.toMatch(/teal/)
  })

  // H3 (gitops-proud P4-H): the cadence sentence used to live ONLY in a
  // hover `title` attribute — unreachable by touch or keyboard. It's a
  // visible InfoHint now, next to "Sharko last ran a check…".
  it('the cadence sentence is a visible InfoHint, reachable by click — not hover-only', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument())
    const hint = screen.getByLabelText('How often does Sharko check cluster connections?')
    fireEvent.click(hint)
    await waitFor(() =>
      expect(screen.getByText('Sharko re-checks it every 30 seconds, and right after each merge.')).toBeInTheDocument(),
    )
  })

  // H3: the Sync confirm box used to read like two log-line clauses
  // stitched together. It now opens with the one fact that matters most —
  // this writes, right now, on the real cluster, and there's no PR to
  // review first.
  it('the Sync confirm box writes now, names the real cluster, and says there is no pull request', async () => {
    const user = userEvent.setup()
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-staging-us')).toBeInTheDocument())
    await user.click(screen.getByRole('button', { name: 'Actions for staging-us' }))
    // HL-1: on a connection row the action reads "Sync addon labels"
    // (renamed by the Round 3 ruling, 2026-08-16).
    await user.click(await screen.findByRole('menuitem', { name: /Sync addon labels/ }))

    await waitFor(() =>
      expect(
        screen.getByText(
          'This writes to cluster "staging-us" now. No pull request. It puts back the addon labels Git defines, and nothing else. The self-heal setting doesn\'t change.',
        ),
      ).toBeInTheDocument(),
    )
    // The wording this replaced said the same write in different words from
    // the cluster detail page's own confirm box. Banned on this surface.
    expect(screen.queryByText(/copies git's addon labels onto the cluster's ArgoCD secret/)).not.toBeInTheDocument()
  })

  // LO L1: the server answers 200 for a sync that worked, was skipped or
  // failed. This page showed every one as a green success toast, so a sync
  // that wrote nothing looked like it worked. Green only when it worked.
  for (const c of [
    { outcome: 'skipped', want: 'info' },
    { outcome: 'failed', want: 'error' },
    { outcome: 'succeeded', want: 'success' },
  ] as const) {
    it(`a ${c.outcome} Sync addon labels shows the server's message as ${c.want}`, async () => {
      const user = userEvent.setup()
      const message = `cluster "staging-us" sync answer for ${c.outcome}`
      mockResyncClusterLabels.mockResolvedValue({
        status: 'resynced', cluster: 'staging-us', outcome: c.outcome, message,
        label_diff: { added: [], removed: [], changed: [], unchanged: [] },
      })
      mockGetManagedSecrets.mockResolvedValue(baseResponse)
      renderPage()

      await waitFor(() => expect(screen.getByTestId('secret-row-connection-staging-us')).toBeInTheDocument())
      await user.click(screen.getByRole('button', { name: 'Actions for staging-us' }))
      await user.click(await screen.findByRole('menuitem', { name: /Sync addon labels/ }))
      const dialog = await screen.findByRole('dialog')
      await user.click(within(dialog).getByRole('button', { name: /^Sync addon labels$/ }))

      await waitFor(() => expect(mockShowToast).toHaveBeenCalledWith(message, c.want))
      if (c.outcome !== 'succeeded') {
        expect(mockShowToast).not.toHaveBeenCalledWith(message, 'success')
      }
    })
  }

  // SSF-14 item 6 + S4-5: For connection rows, "Recent activity" is back
  // (the newest 5 audit entries, fetched on mount) with a "View full audit
  // log" link. The "View related events" link is also present.
  it('the connection page shows the honest activity feed with its "View audit log" link, scoped to this cluster', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    mockGetConnectionReconciliation.mockResolvedValue(reconViewFixture({ cluster: 'staging-us' }))
    mockFetchAuditLog.mockResolvedValue({
      entries: [
        {
          timestamp: new Date().toISOString(),
          level: 'info',
          event: 'cluster_connection_repair',
          user: 'admin',
          action: 'update',
          resource: 'cluster:staging-us',
          detail: 'Repaired cluster connection',
          result: 'success',
        },
      ],
    })
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-staging-us')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('secret-row-connection-staging-us'))

    const panel = await screen.findByTestId('secret-detail-panel')
    // Story 3 (ruling 6): the feed carries the honest label and human
    // titles; the audit fetch is scoped to this cluster.
    expect(await within(panel).findByTestId('recon-activity-label')).toHaveTextContent('Recent activity since Sharko started')
    // limit: the ring-sized budget — the server's 50-entry default would let
    // routine reads drown the lifecycle events (composed-review blocker 2).
    await waitFor(() => expect(mockFetchAuditLog).toHaveBeenCalledWith({ cluster: 'staging-us', limit: 1000 }))
    expect(await within(panel).findByText('Connection repaired')).toBeInTheDocument()
    const fullLogLink = within(panel).getByTestId('recon-view-audit-log')
    expect(fullLogLink).toHaveTextContent('View audit log')
    expect(fullLogLink).toHaveAttribute('href', '/audit?cluster=staging-us')
  })
})

// ─────────────────────────────────────────────────────────────────────────────
// SSF-10 — balanced table columns. NAME used to be the only header with no
// width class (it absorbed every pixel of remaining table width); every
// column now carries a percentage width instead, so the whole table grows
// together at wide viewports rather than one column ballooning.
// ─────────────────────────────────────────────────────────────────────────────

describe('SSF-10 — the table columns are balanced, not absorb-all-width', () => {
  it('every column carries a percentage width, and NAME keeps a bounded ~25-30% share instead of absorbing the rest', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage()

    await waitFor(() => expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument())

    const nameHeader = screen.getByTestId('sort-name').closest('th')
    const namespaceHeader = screen.getByTestId('sort-namespace').closest('th')
    const statusHeader = screen.getByTestId('sort-state').closest('th')
    const addonHeader = screen.getByTestId('sort-addon').closest('th')
    const clusterHeader = screen.getByTestId('sort-cluster').closest('th')
    const sourceHeader = screen.getByTestId('sort-source').closest('th')

    // NAME carries an explicit bounded width now — the SSF-10 bug was
    // exactly its absence (no width class at all, so table-fixed handed it
    // every pixel the other, pixel-pinned columns didn't claim).
    expect(nameHeader?.className).toMatch(/w-\[2[5-9]%\]|w-\[30%\]/)
    // Every other column is a percentage too, not a fixed pixel width, so
    // they all grow together as the table widens past its min-width.
    for (const header of [namespaceHeader, statusHeader, addonHeader, clusterHeader, sourceHeader]) {
      expect(header?.className).toMatch(/w-\[\d+%\]/)
      expect(header?.className).not.toMatch(/w-\[\d+px\]/)
    }

    // The table still stays wide/full-width with horizontal scroll only
    // below its existing min-width, and row height is unchanged.
    expect(screen.getByRole('table')).toHaveClass('min-w-[1000px]')
  })
})

// ─────────────────────────────────────────────────────────────────────────────
// SSF-9 — scroll position and expanded groups aren't URL-backed, so they
// ride in sessionStorage instead, keyed by the list's own query string —
// saved right before navigating to a row's page, restored on return.
// ─────────────────────────────────────────────────────────────────────────────

describe('SSF-9 — scroll position and expanded groups survive a return trip', () => {
  it('restores an explicit group override and the scroll position after navigating to a row and back', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage(['/secret-sync?group=addon'])
    await waitFor(() => expect(screen.getByTestId('secret-row-connection-staging-us')).toBeInTheDocument())

    // staging-us's connection secret is out_of_sync, so the connections
    // group auto-opens by default (G4) — collapse it explicitly, an
    // override that should survive the round trip.
    const connGroup = screen.getByTestId('secret-group-__connections__')
    expect(connGroup).toHaveAttribute('aria-expanded', 'true')
    fireEvent.click(connGroup)
    expect(connGroup).toHaveAttribute('aria-expanded', 'false')

    // Scroll the table's own frame, then click a row — openRowDetail saves
    // both this scroll position and the group override, keyed by the
    // current (group=addon) query string, right before navigating away.
    const scrollFrame = screen.getByText('Status').closest('div.overflow-y-auto') as HTMLElement
    scrollFrame.scrollTop = 240
    fireEvent.click(screen.getByTestId('secret-row-values-prod-eu-datadog'))
    await screen.findByTestId('secret-detail-panel')

    // A fresh render with the SAME query string (the return trip) reads
    // both back.
    renderPage(['/secret-sync?group=addon'])
    await waitFor(() => expect(screen.getByTestId('secret-group-__connections__')).toHaveAttribute('aria-expanded', 'false'))
    const restoredFrame = screen.getByText('Status').closest('div.overflow-y-auto') as HTMLElement
    await waitFor(() => expect(restoredFrame.scrollTop).toBe(240))
  })

  it('does not restore scroll/groups when the query string is different — the key is the exact list view, not global state', async () => {
    mockGetManagedSecrets.mockResolvedValue(baseResponse)
    renderPage(['/secret-sync?group=addon'])
    await waitFor(() => expect(screen.getByTestId('secret-row-connection-staging-us')).toBeInTheDocument())

    const scrollFrame = screen.getByText('Status').closest('div.overflow-y-auto') as HTMLElement
    scrollFrame.scrollTop = 240
    fireEvent.click(screen.getByTestId('secret-row-values-prod-eu-datadog'))
    await screen.findByTestId('secret-detail-panel')

    // A different query string (no grouping) is a different view — it
    // must not inherit the grouped view's saved scroll.
    renderPage(['/secret-sync'])
    await waitFor(() => expect(screen.getByTestId('secret-row-connection-prod-eu')).toBeInTheDocument())
    const freshFrame = screen.getByText('Status').closest('div.overflow-y-auto') as HTMLElement
    expect(freshFrame.scrollTop).toBe(0)
  })
})
