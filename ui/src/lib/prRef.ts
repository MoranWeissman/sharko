/**
 * EP3 round S shared contract: the UI never shows "PR #0". A pull request
 * number is shown only when it is a real number above zero. When it is not
 * known, the text says "a pull request" (or whatever the caller passes).
 */
export function hasPRNumber(id: unknown): id is number {
  return typeof id === 'number' && Number.isFinite(id) && id > 0
}

/** "PR #12", or `whenUnknown` when the number is not known. */
export function prRef(id: unknown, whenUnknown = 'a pull request'): string {
  return hasPRNumber(id) ? `PR #${id}` : whenUnknown
}

/** "#12 " in front of a pull request title, or nothing when the number is not known. */
export function prNumberPrefix(id: unknown): string {
  return hasPRNumber(id) ? `#${id} ` : ''
}

/** The plain label for a merged pull request whose finish has not run yet. */
export const PR_FINISHING_LABEL = 'Finishing'

/**
 * True when the server says a merged pull request is still being finished
 * (`status: "finishing"`). `last_status` is read too, in case the server
 * puts it there.
 */
export function isFinishingPR(pr: { status?: string; last_status?: string }): boolean {
  return (pr.status ?? '').toLowerCase() === 'finishing' || (pr.last_status ?? '').toLowerCase() === 'finishing'
}

/**
 * LO-67: the mark on a pull request whose finish gave up: it merged (or
 * closed), the work Sharko does after it kept failing, and Sharko stopped
 * trying. Same meaning as the CLI's `pr list` status text.
 */
export const PR_GAVE_UP_LABEL = 'Not finished'

/** The hover text on the PR_GAVE_UP_LABEL mark. */
export const PR_GAVE_UP_HINT =
  'The work Sharko does after this pull request kept failing, so Sharko stopped trying. Finish it by hand.'

/** True when the server says the work after this pull request was given up. */
export function isGaveUpPR(pr: { finish_gave_up?: boolean }): boolean {
  return pr.finish_gave_up === true
}

/**
 * LO-36: the badge for a take over pull request, which keeps the
 * adopt-cluster code. The page calls this action "Take ownership"
 * everywhere (UI-4).
 */
export const PR_TAKEOVER_LABEL = 'Take ownership of cluster'
