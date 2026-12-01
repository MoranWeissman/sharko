/**
 * gitHostLabel — the user-facing name of the Git host behind a connection,
 * from the connection's `git_provider` value. Returns null when the host is
 * unknown (no connection loaded yet, or a provider Sharko does not name), so
 * callers fall back to neutral wording instead of guessing "GitHub".
 *
 * v4.0.4 U2: "View PR #N on GitHub" and "Set up your personal GitHub PAT"
 * showed on a Gitea connection. Every piece of text that names the Git host
 * goes through here.
 */
export function gitHostLabel(provider: string | null | undefined): string | null {
  switch ((provider ?? '').toLowerCase()) {
    case 'github':
      return 'GitHub'
    case 'gitea':
      return 'Gitea'
    case 'azuredevops':
      return 'Azure DevOps'
    default:
      return null
  }
}

/**
 * The words that name the personal token, by Git host. v4.0.4 U2: the
 * attribution banner said "GitHub PAT" on a Gitea connection. Neutral
 * ("personal Git token") when the host is unknown.
 */
export function personalTokenName(hostLabel: string | null): string {
  return hostLabel ? `personal ${hostLabel} token` : 'personal Git token'
}

/**
 * The Git provider the user picks next to the repository address. '' means
 * "work it out from the address" (github.com, GitHub Enterprise, Azure
 * DevOps). The first-run wizard and Settings, Connection both use this, so
 * the two fields can never offer different choices (LO-128: Settings had no
 * field at all, so a Gitea address could not be saved there).
 */
export type GitProviderChoice = '' | 'github' | 'gitea'

/** The choices, in order, with the words the field shows. */
export const GIT_PROVIDER_CHOICES: ReadonlyArray<{ value: GitProviderChoice; label: string }> = [
  { value: '', label: 'Work it out from the address' },
  { value: 'github', label: 'GitHub (including GitHub Enterprise)' },
  { value: 'gitea', label: 'Gitea' },
]

/** The help line under the Git provider field. Pinned word for word. */
export const GIT_PROVIDER_HELP =
  'GitHub, GitHub Enterprise and Azure DevOps are picked from the address. For Gitea or a server you run yourself, choose the provider here.'

/**
 * The field's value for a saved connection: its own provider when the field
 * offers it, else "work it out from the address". A saved GitHub choice is
 * kept, because a GitHub Enterprise address cannot be worked out from the
 * address alone.
 */
export function savedGitProviderChoice(provider: string | null | undefined): GitProviderChoice {
  return provider === 'gitea' || provider === 'github' ? provider : ''
}

/**
 * Inspect a git repo URL and return the canonical Sharko provider name
 * the backend expects (`'github'` / `'azuredevops'`), or `undefined` when
 * the host is unsupported or the URL is not parseable.
 *
 * Returning `undefined` (instead of throwing) lets a payload builder omit
 * the field via `JSON.stringify` — the backend then derives it server-side
 * or returns a clear unsupported-host error.
 *
 * Recognized hosts (mirror of backend deriveProviderFromURL whitelist):
 *   - github.com, *.github.com
 *   - dev.azure.com, *.visualstudio.com
 *
 * Gitea is never worked out from the address: its owner/repo addresses look
 * the same as GitHub's. The user picks it.
 */
export function detectGitProvider(repoURL: string): 'github' | 'azuredevops' | undefined {
  try {
    const host = new URL(repoURL).hostname.toLowerCase()
    if (host === 'github.com' || host.endsWith('.github.com')) return 'github'
    if (host === 'dev.azure.com' || host.endsWith('.visualstudio.com')) return 'azuredevops'
    return undefined
  } catch {
    return undefined
  }
}
