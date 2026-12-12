import { useState, useEffect, useCallback } from 'react'
import { useNavigate } from 'react-router-dom'
import { Bell } from 'lucide-react'
import { api } from '@/services/api'
import { useAuth } from '@/hooks/useAuth'
import { NOTIFICATION_CODES } from '@/generated/notification-codes'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'

interface Notification {
  id: string
  code?: string
  type: 'upgrade' | 'security' | 'drift' | 'connection'
  title: string
  description: string
  timestamp: string
  read: boolean
}

// Where a connection-health alert (NotificationType `connection`, written by
// the Story 1 backend poller) takes the user when clicked: Settings →
// Connection, where the Git + ArgoCD connections are edited/tested. The
// section param is verified against Settings.tsx (default + valid key).
const CONNECTION_SETTINGS_ROUTE = '/settings?section=connections'

// LO-56: the note about a cluster's login belongs on the Cluster connections
// list, not in Settings: Settings has nothing about a cluster's login.
const CLUSTER_CONNECTIONS_ROUTE = '/secrets/connections'
export const SETTINGS_CONNECTION_ACTION_LABEL = 'Open Settings → Connection'
export const CLUSTER_CONNECTIONS_ACTION_LABEL = 'Open Cluster connections'

// A failed connection check for one cluster opens the cluster list, where the
// failed cluster shows its reason.
const CLUSTERS_ROUTE = '/clusters'
export const CLUSTERS_ACTION_LABEL = 'Open Clusters'

export function routeForNotification(n: { code?: string }): { to: string; label: string } {
  if (n.code === NOTIFICATION_CODES.clusterCredentialCheckFailed) {
    return { to: CLUSTER_CONNECTIONS_ROUTE, label: CLUSTER_CONNECTIONS_ACTION_LABEL }
  }
  if (n.code === NOTIFICATION_CODES.clusterConnectionFailed) {
    return { to: CLUSTERS_ROUTE, label: CLUSTERS_ACTION_LABEL }
  }
  return { to: CONNECTION_SETTINGS_ROUTE, label: SETTINGS_CONNECTION_ACTION_LABEL }
}

// LO-55: how often the bell asks the server. It used to be once a minute, so
// the bell could be a minute behind in both directions. While a connection
// problem is open it asks faster, so the note goes away soon after the fix.
export const BELL_POLL_MS = 30_000
export const BELL_POLL_PROBLEM_OPEN_MS = 10_000

export function NotificationBell() {
  // V2-cleanup-61.4 (G2): this used to be a hand-rolled `absolute` div with
  // a manual `mousedown` outside-click listener — no Escape handling, no
  // focus trap, no ARIA. Swapped for the shadcn/Radix Popover primitive
  // (already used elsewhere, e.g. ClusterStatusSummary): Escape closes it,
  // outside click closes it, and focus returns to the bell on close, all
  // for free from Radix.
  const [open, setOpen] = useState(false)
  const [notifications, setNotifications] = useState<Notification[]>([])
  // "Now" for the timeAgo() labels below, held in state instead of read
  // via Date.now() during render (React disallows impure calls in render).
  // Ticks on the same 60s cadence as the notification poll, which is
  // frequent enough for "Xm/Xh/Xd ago" text.
  const [now, setNow] = useState(() => Date.now())
  const navigate = useNavigate()
  // Marking alerts as read changes shared state, and the server only allows
  // it for operators and admins (it checks the same rule as "run a sync").
  // A viewer can read the alerts but not clear them, so for a viewer we do
  // not try, instead of showing a clear that fails.
  const { role } = useAuth()
  const canClear = role === 'admin' || role === 'operator'

  // Fetch notifications from API
  const fetchNotifications = useCallback(() => {
    api.getNotifications()
      .then(data => {
        setNotifications((data.notifications ?? []) as Notification[])
      })
      .catch(() => {
        // API not available — keep whatever we have
      })
  }, [])

  const problemOpen = notifications.some(n => n.type === 'connection')

  useEffect(() => {
    fetchNotifications()
    const interval = setInterval(
      fetchNotifications,
      problemOpen ? BELL_POLL_PROBLEM_OPEN_MS : BELL_POLL_MS,
    )
    return () => clearInterval(interval)
  }, [fetchNotifications, problemOpen])

  useEffect(() => {
    const interval = setInterval(() => setNow(Date.now()), 60000) // keep timeAgo() fresh
    return () => clearInterval(interval)
  }, [])

  const unreadCount = notifications.filter(n => !n.read).length

  // S4 (maintainer's live finding): opening the bell IS reading it — the
  // red counter and the unread styling clear the moment the popover opens,
  // no extra "Mark all as read" click needed. Fires once per open, only
  // when there's something unread to clear.
  const handleOpenChange = (nextOpen: boolean) => {
    setOpen(nextOpen)
    if (nextOpen && unreadCount > 0 && canClear) {
      const wasUnread = new Set(notifications.filter(n => !n.read).map(n => n.id))
      setNotifications(prev => prev.map(n => ({ ...n, read: true })))
      api.markAllNotificationsRead().catch(() => {
        // The server did not take it, so put the unread marks back. The
        // counter must not say "all read" when the server still says unread.
        // Only the read flags go back: the list may have been refreshed
        // while the call was running, and newer alerts must stay.
        setNotifications(prev => prev.map(n => (wasUnread.has(n.id) ? { ...n, read: false } : n)))
      })
    }
  }

  const timeAgo = (ts: string) => {
    const secs = Math.floor((now - new Date(ts).getTime()) / 1000)
    if (secs < 3600) return `${Math.floor(secs / 60)}m ago`
    if (secs < 86400) return `${Math.floor(secs / 3600)}h ago`
    return `${Math.floor(secs / 86400)}d ago`
  }

  const typeIcon = (type: string) => {
    switch (type) {
      case 'security': return '🔒'
      case 'upgrade': return '⬆️'
      case 'drift': return '⚠️'
      case 'connection': return '🔌'
      default: return 'ℹ️'
    }
  }

  // Only connection alerts do anything when clicked: they open Settings →
  // Connections so the user can fix the Git or ArgoCD link. Opening the bell
  // already marks everything read; if that did not reach the server the row
  // is still unread here, so the click marks this one row read.
  const handleItemClick = (n: Notification) => {
    if (n.type !== 'connection') return
    if (!n.read && canClear) {
      setNotifications(prev => prev.map(x => (x.id === n.id ? { ...x, read: true } : x)))
      api.markNotificationRead(n.id).catch(() => {
        setNotifications(prev => prev.map(x => (x.id === n.id ? { ...x, read: false } : x)))
      })
    }
    setOpen(false)
    navigate(routeForNotification(n).to)
  }

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger asChild>
        <button
          className="relative flex items-center justify-center rounded-lg p-2 text-[#2a5a7a] hover:bg-[#d6eeff] transition-colors"
          aria-label="Notifications"
        >
          <Bell className="h-5 w-5" />
          {unreadCount > 0 && (
            // V2-cleanup-65.1: kept at 9px deliberately — this is a
            // superscript-style unread-count bubble in a fixed h-4 w-4
            // (16px) circle overlaid on the bell icon; bumping to text-xs
            // (12px) doesn't fit inside the circle for 2-digit counts and
            // visually breaks the badge.
            <span className="absolute -right-0.5 -top-0.5 flex h-4 w-4 items-center justify-center rounded-full bg-red-500 text-[9px] font-bold text-white">
              {unreadCount}
            </span>
          )}
        </button>
      </PopoverTrigger>
      <PopoverContent
        align="end"
        sideOffset={8}
        className="w-80 rounded-xl p-0 shadow-xl"
      >
        <div className="border-b border-[#6aade0] px-4 py-3 dark:border-gray-700">
          <h3 className="text-sm font-semibold text-[#0a2a4a] dark:text-gray-100">
            Notifications {unreadCount > 0 && `(${unreadCount})`}
          </h3>
        </div>

        <div className="max-h-80 overflow-y-auto">
          {notifications.length === 0 ? (
            <p className="px-4 py-6 text-center text-sm text-[#3a6a8a]">
              No notifications
            </p>
          ) : (
            notifications.map(n => {
              const actionable = n.type === 'connection'
              return (
              <div
                key={n.id}
                {...(actionable
                  ? {
                      role: 'button',
                      tabIndex: 0,
                      onClick: () => handleItemClick(n),
                      onKeyDown: (e: React.KeyboardEvent) => {
                        if (e.key === 'Enter' || e.key === ' ') {
                          e.preventDefault()
                          handleItemClick(n)
                        }
                      },
                    }
                  : {})}
                className={`border-b border-[#d6eeff] px-4 py-3 last:border-0 dark:border-gray-800 ${
                  actionable ? 'cursor-pointer hover:bg-[#d6eeff] dark:hover:bg-gray-700' : ''
                } ${
                  !n.read ? 'bg-[#e0f0ff] dark:bg-gray-900/50' : ''
                }`}
              >
                <div className="flex items-start gap-2">
                  <span className="mt-0.5 text-sm">{typeIcon(n.type)}</span>
                  <div className="min-w-0 flex-1">
                    <p className={`text-sm ${!n.read ? 'font-semibold text-[#0a2a4a] dark:text-white' : 'text-[#1a4a6a] dark:text-gray-300'}`}>
                      {n.title}
                    </p>
                    <p className="mt-0.5 text-sm text-[#3a6a8a] dark:text-gray-400">{n.description}</p>
                    <p className="mt-1 text-sm text-[#5a8aaa] dark:text-gray-500">{timeAgo(n.timestamp)}</p>
                    {actionable && (
                      <p className="mt-1 text-xs font-medium text-teal-600 dark:text-teal-400">
                        {routeForNotification(n).label}
                      </p>
                    )}
                  </div>
                  {!n.read && (
                    <div className="mt-1.5 h-2 w-2 shrink-0 rounded-full bg-blue-500" />
                  )}
                </div>
              </div>
              )
            })
          )}
        </div>
      </PopoverContent>
    </Popover>
  )
}
