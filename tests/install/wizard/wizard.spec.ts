import { test, expect, type Page } from '@playwright/test'
import * as fs from 'node:fs'
import * as path from 'node:path'

// The setup wizard, from the login page to the Dashboard, in a real browser,
// against a real Sharko in a real cluster. Nothing is faked: this file may not
// replace a request or call Sharko's own API (the Go test nofakes_test.go
// fails if it does). It may call Gitea's API, because that is a person doing
// something in Gitea: closing or merging a pull request.
//
// Every sentence the test expects is a literal here with a comment
// `// from: <file> <name>`. wizard_sentences_test.go reads those comments and
// checks that the sentence is in that file word for word.

function env(name: string, fallback?: string): string {
  const v = process.env[name] ?? fallback
  if (v === undefined || v === '') throw new Error(`The environment variable ${name} is not set. wizard.go sets it.`)
  return v
}

const firstPassword = env('WIZARD_FIRST_PASSWORD')
const newPassword = env('WIZARD_NEW_PASSWORD')
const giteaURL = env('WIZARD_GITEA_URL')
const giteaToken = env('WIZARD_GITEA_TOKEN')
const giteaRepo = env('WIZARD_GITEA_REPO') // owner/name
const repoURL = env('WIZARD_REPO_URL') // the address Sharko uses inside the cluster
const argoToken = env('WIZARD_ARGOCD_TOKEN')
const out = env('WIZARD_OUT', 'test-results')

// ---- Gitea: what a person does in Gitea's own pages ----

async function gitea(method: string, p: string, body?: unknown): Promise<any> {
  const res = await fetch(`${giteaURL}/api/v1/repos/${giteaRepo}${p}`, {
    method,
    headers: { Authorization: `token ${giteaToken}`, 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  const text = await res.text()
  if (!res.ok && res.status !== 404) throw new Error(`Gitea ${method} ${p} answered ${res.status}: ${text.slice(0, 300)}`)
  return { status: res.status, json: text ? JSON.parse(text) : null }
}

async function openPRs(): Promise<any[]> {
  const r = await gitea('GET', '/pulls?state=open&limit=50')
  return r.json ?? []
}

async function waitFor<T>(what: string, ms: number, fn: () => Promise<T | undefined>): Promise<T> {
  const until = Date.now() + ms
  let last = ''
  while (Date.now() < until) {
    try {
      const v = await fn()
      if (v !== undefined) return v
    } catch (e) {
      last = String(e)
    }
    await new Promise((r) => setTimeout(r, 2000))
  }
  throw new Error(`${what}: not true after ${ms / 1000} s. ${last}`)
}

async function shot(page: Page, name: string) {
  await page.screenshot({ path: path.join(out, 'screenshots', `${name}.png`) })
}

test('the setup wizard, from the login page to the Dashboard', async ({ page }) => {
  fs.mkdirSync(path.join(out, 'screenshots'), { recursive: true })
  page.setDefaultTimeout(30_000)
  const label = page.getByTestId('wizard-step-label')

  await test.step('W1 log in with the first password and pick a new one', async () => {
    await page.goto('/')
    await page.getByLabel('Username').fill('admin')
    await page.getByLabel('Password', { exact: true }).fill(firstPassword)
    await page.getByRole('button', { name: 'Sign In' }).click()
    await expect(page.getByRole('heading', { name: 'Pick a new password' })).toBeVisible()
    // The sentence for a password that is too short.
    await page.getByLabel('Password you logged in with').fill(firstPassword)
    await page.getByLabel('New password', { exact: true }).fill('short')
    await page.getByLabel('New password again').fill('short')
    await page.getByRole('button', { name: 'Save new password' }).click()
    await expect(page.getByText('The new password needs at least 12 characters.')).toBeVisible() // from: ui/src/views/ChangePasswordScreen.tsx The new password needs at least 12 characters.
    await page.getByLabel('New password', { exact: true }).fill(newPassword)
    await page.getByLabel('New password again').fill(newPassword)
    await page.getByRole('button', { name: 'Save new password' }).click()
    await shot(page, 'w1-after-new-password')
  })

  await test.step('W2 step 1: Welcome', async () => {
    await expect(label).toHaveText('Step 1 of 5 — Welcome') // from: ui/src/components/FirstRunWizard.tsx Step ${step} of ${stepLabels.length} — ${stepLabels[step - 1]}
    await page.getByRole('button', { name: 'Get Started' }).click()
    await shot(page, 'w2-welcome')
  })

  await test.step('W3 step 2: Git', async () => {
    await expect(label).toHaveText('Step 2 of 5 — Git')
    await page.getByPlaceholder('https://github.com/your-org/your-repo').fill(repoURL)
    await page.getByLabel('Git provider').selectOption({ label: 'Gitea' })
    await page.getByPlaceholder('Personal access token (PAT)').fill(giteaToken)
    // Next stays off until the connection test is green.
    await expect(page.getByRole('button', { name: 'Next' })).toBeDisabled()
    await page.getByRole('button', { name: 'Test Connection' }).click()
    await expect(page.getByText('Connected')).toBeVisible()
    await expect(page.getByRole('button', { name: 'Next' })).toBeEnabled()
    await shot(page, 'w3-git-connected')
    await page.getByRole('button', { name: 'Next' }).click()
  })

  await test.step('W4 step 3: ArgoCD', async () => {
    await expect(label).toHaveText('Step 3 of 5 — ArgoCD')
    // Sharko fills in the ArgoCD address it found in the cluster.
    const urlBox = page.getByPlaceholder('Auto-discovered from cluster')
    await expect(urlBox).toHaveValue(/argocd-server\..+\.svc/)
    await page.getByPlaceholder('ArgoCD API token').fill(argoToken) // from: ui/src/components/FirstRunWizard.tsx WIZARD_TOKEN_PLACEHOLDER = 'ArgoCD API token'
    // The namespace box stays empty on purpose: Sharko uses the server's setting.
    await expect(page.getByPlaceholder('argocd', { exact: true })).toHaveValue('')
    await page.getByRole('button', { name: /Secrets Provider/ }).click()
    // The label of this box is not tied to it (next-version-list.md), so find it by what it offers.
    await page.locator('select:has(option:text-is("Kubernetes Secrets"))').selectOption({ label: 'Kubernetes Secrets' })
    await page.getByRole('button', { name: 'Test Connection' }).click()
    await expect(page.getByText('Connected')).toBeVisible()
    await shot(page, 'w4-argocd-connected')
    await page.getByRole('button', { name: 'Save & Continue' }).click()
    await expect(label).toHaveText('Step 4 of 5 — Repository')
  })

  await test.step('W5 reload on step 4: the wizard resumes', async () => {
    await page.reload()
    await expect(label).toHaveText('Resuming setup — Repository') // from: ui/src/components/FirstRunWizard.tsx Resuming setup — ${stepLabels[step - 1]}
    await expect(page.getByRole('button', { name: 'Set Up & Auto-Merge' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Set Up (Manual PR Review)' })).toBeVisible()
    const body = (await page.locator('body').innerText()).toLowerCase()
    expect(body).not.toContain('tls')
    expect(body).not.toContain('certificate')
    expect(body).not.toContain('internal server error')
    await shot(page, 'w5-resumed')
  })

  await test.step('W6 set up with a manual pull request, then close it in Gitea', async () => {
    await page.getByRole('button', { name: 'Set Up (Manual PR Review)' }).click()
    await expect(page.getByText('Waiting for PR to be merged…')).toBeVisible({ timeout: 60_000 }) // from: ui/src/components/FirstRunWizard.tsx Waiting for PR to be merged…
    await expect(page.getByRole('link', { name: /Review and merge the PR/ })).toBeVisible({ timeout: 60_000 })
    const pr = await waitFor('one open pull request in Gitea', 60_000, async () => {
      const prs = await openPRs()
      return prs.length === 1 ? prs[0] : undefined
    })
    await shot(page, 'w6-waiting')
    await gitea('PATCH', `/pulls/${pr.number}`, { state: 'closed' })
    await expect(
      page.getByText('The setup pull request was closed without being merged, so nothing was set up. Press Retry to open a new one.').first(), // from: internal/api/init.go SetupPRClosedSentence
    ).toBeVisible({ timeout: 30_000 })
    await expect(page.getByRole('button', { name: 'Retry' })).toBeVisible()
    // The branch of the closed pull request is gone.
    await waitFor('the closed pull request branch is deleted', 30_000, async () => {
      const r = await gitea('GET', `/branches/${encodeURIComponent(pr.head.ref)}`)
      return r.status === 404 ? true : undefined
    })
    await shot(page, 'w6-closed')
  })

  await test.step('W7 retry, then set up with auto-merge', async () => {
    await page.getByRole('button', { name: 'Retry' }).click()
    await page.getByRole('button', { name: 'Set Up & Auto-Merge' }).click()
    await expect(page.getByText('Repository set up successfully.')).toBeVisible({ timeout: 4 * 60_000 }) // from: ui/src/components/FirstRunWizard.tsx Repository set up successfully.
    await shot(page, 'w7-set-up')
    await page.getByRole('button', { name: 'Continue' }).click()
    // The page was reloaded in W5, so the label keeps the resumed form for step 5 too (FirstRunWizard.tsx: initialStep === 4).
    await expect(label).toHaveText('Resuming setup — Catalog')
  })

  await test.step('W8 step 5: catalog, one pull request for everything picked', async () => {
    // Nothing is picked before the person picks.
    await expect(page.getByRole('button', { name: /^Add\s+addons? to catalog$/ })).toBeDisabled()
    const before = (await openPRs()).length
    await page.getByRole('checkbox', { name: /^metrics-server/ }).check()
    await page.getByRole('checkbox', { name: /^kube-state-metrics/ }).check()
    await page.getByRole('button', { name: 'Add 2 addons to catalog' }).click() // from: ui/src/components/FirstRunWizard.tsx Add {selected.size > 0 ? selected.size : ''} addon{selected.size === 1 ? '' : 's'} to catalog
    const pr = await waitFor('exactly one new open pull request', 90_000, async () => {
      const prs = await openPRs()
      return prs.length === before + 1 ? prs[prs.length - 1] : undefined
    })
    await shot(page, 'w8-catalog-pr')
    // Gitea answers 405 "Please try again later" while it still works out whether the pull request can merge.
    await waitFor('Gitea merges the catalog pull request', 60_000, async () => {
      await gitea('POST', `/pulls/${pr.number}/merge`, { Do: 'merge' })
      return true
    })
    await page.getByRole('button', { name: 'Go to Dashboard' }).click()
  })

  await test.step('W9 the Dashboard and Settings', async () => {
    await expect(page).toHaveURL(/\/dashboard/)
    await expect(page.getByRole('heading', { name: 'Managed clusters' })).toBeVisible({ timeout: 60_000 })
    await page.goto('/settings')
    await page.getByRole('button', { name: 'Secrets Provider' }).click()
    await expect(page.getByText('Kubernetes Secrets').first()).toBeVisible()
    await page.getByRole('button', { name: 'GitOps' }).click()
    const toggle = page.getByLabel('Auto-merge PRs')
    if (!(await toggle.isChecked())) await toggle.check({ force: true })
    await page.getByRole('button', { name: 'Save GitOps Settings' }).click()
    await expect(page.getByText('Saved')).toBeVisible()
    await shot(page, 'w9-settings')
  })
})
