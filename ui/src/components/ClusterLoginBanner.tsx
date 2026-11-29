import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { AlertTriangle, ArrowRight, X } from 'lucide-react'
import { api } from '@/services/api'
import { NOTIFICATION_CODES } from '@/generated/notification-codes'
import {
  BELL_POLL_MS,
  BELL_POLL_PROBLEM_OPEN_MS,
  CLUSTER_CONNECTIONS_ACTION_LABEL,
  routeForNotification,
} from '@/components/NotificationBell'

/**
 * Top bar shown while Sharko cannot read the login for one or more clusters
 * from the secrets store (LO-66). Before this, only the bell said so. The bar
 * is driven by the notification's stable `code`, never by its title text, and
 * it goes away by itself when the server stops sending the note.
 */

/** Heading when more than one cluster is affected. Pinned by exact text. */
export function manyClustersHeading(count: number): string {
  return `Sharko cannot read the login for ${count} clusters.`
}

interface LoginNote {
  id: string
  title: string
  description: string
}

export function ClusterLoginBanner() {
  const [notes, setNotes] = useState<LoginNote[]>([])
  const [dismissedKey, setDismissedKey] = useState('')

  const load = useCallback(() => {
    api
      .getNotifications()
      .then((data) => {
        const found = (data.notifications ?? []).filter(
          (n) => n.code === NOTIFICATION_CODES.clusterCredentialCheckFailed,
        )
        setNotes(found.map((n) => ({ id: n.id, title: n.title, description: n.description })))
      })
      .catch(() => {
        // The server did not answer: keep what we have.
      })
  }, [])

  const open = notes.length > 0
  useEffect(() => {
    load()
    const t = setInterval(load, open ? BELL_POLL_PROBLEM_OPEN_MS : BELL_POLL_MS)
    return () => clearInterval(t)
  }, [load, open])

  if (!open) return null
  // A closed bar comes back when a different set of clusters is affected.
  const key = notes
    .map((n) => n.id)
    .sort()
    .join('|')
  if (dismissedKey === key) return null

  const route = routeForNotification({ code: NOTIFICATION_CODES.clusterCredentialCheckFailed })

  return (
    <div
      role="alert"
      data-testid="cluster-login-banner"
      className="flex items-start gap-2 border-b border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-900 dark:border-amber-700 dark:bg-amber-950/40 dark:text-amber-200"
    >
      <AlertTriangle className="mt-0.5 h-4 w-4 flex-shrink-0" aria-hidden="true" />
      <div className="flex-1">
        {notes.length === 1 ? (
          <>
            <p className="font-medium" data-testid="cluster-login-banner-heading">{notes[0].title}</p>
            <p className="mt-1">{notes[0].description}</p>
          </>
        ) : (
          <>
            <p className="font-medium" data-testid="cluster-login-banner-heading">{manyClustersHeading(notes.length)}</p>
            <ul className="mt-1 list-disc pl-5">
              {notes.map((n) => (
                <li key={n.id}>{n.title}</li>
              ))}
            </ul>
          </>
        )}
        <Link
          to={route.to}
          className="mt-2 inline-flex items-center gap-1 rounded-md border border-amber-400 bg-amber-100 px-3 py-1 text-xs font-medium hover:bg-amber-200 dark:border-amber-700 dark:bg-amber-900 dark:hover:bg-amber-800"
        >
          {CLUSTER_CONNECTIONS_ACTION_LABEL}
          <ArrowRight className="h-3 w-3" />
        </Link>
      </div>
      <button
        type="button"
        onClick={() => setDismissedKey(key)}
        className="ml-2 flex-shrink-0 rounded-md p-1 text-amber-700 hover:bg-amber-100 hover:text-amber-900 dark:text-amber-300 dark:hover:bg-amber-900 dark:hover:text-amber-100"
        aria-label="Dismiss"
      >
        <X className="h-4 w-4" />
      </button>
    </div>
  )
}
