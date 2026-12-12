import { createContext, useContext, useState, useEffect, useCallback, useRef } from 'react'
import type { ReactNode } from 'react'
import { api } from '@/services/api'
import type { ConnectionResponse } from '@/services/models'

interface ConnectionContextValue {
  connections: ConnectionResponse[]
  activeConnection: string | null
  loading: boolean
  error: string | null
  setActiveConnection: (name: string) => Promise<void>
  refreshConnections: () => void
}

const ConnectionContext = createContext<ConnectionContextValue | null>(null)

export function ConnectionProvider({ children }: { children: ReactNode }) {
  const [connections, setConnections] = useState<ConnectionResponse[]>([])
  const [activeConnection, setActive] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  // True once a load has succeeded. After that, a refresh is a quiet
  // background update: it must NOT set `loading`, because App.tsx swaps the
  // whole app for a spinner while `loading` is true, which unmounts the page
  // the user is on and throws away its state (the green "Saved" message after
  // saving Settings). The spinner is for the first load, and for a retry
  // after a failed load, only.
  const loadedOnce = useRef(false)

  const fetchConnections = useCallback(() => {
    if (!loadedOnce.current) setLoading(true)
    setError(null)
    api.getConnections()
      .then(res => {
        loadedOnce.current = true
        setConnections(res.connections)
        setActive(res.active_connection || (res.connections.length > 0 ? res.connections[0].name : null))
      })
      .catch(err => setError(err.message))
      .finally(() => setLoading(false))
  }, [])

  useEffect(() => { fetchConnections() }, [fetchConnections])

  const setActiveConnection = useCallback(async (name: string) => {
    await api.setActiveConnection(name)
    setActive(name)
    fetchConnections()
  }, [fetchConnections])

  return (
    <ConnectionContext value={{
      connections,
      activeConnection,
      loading,
      error,
      setActiveConnection,
      refreshConnections: fetchConnections,
    }}>
      {children}
    </ConnectionContext>
  )
}

export function useConnections() {
  const ctx = useContext(ConnectionContext)
  if (!ctx) throw new Error('useConnections must be used within ConnectionProvider')
  return ctx
}

// Optional variant returns null instead of throwing when the caller isn't
// wrapped in a ConnectionProvider. Used by components that want to
// gracefully degrade in unit tests / standalone Storybook renders (e.g.
// PullRequestsPanel hides its "View all on GitHub →" escape hatch when no
// connection metadata is available).
export function useConnectionsOptional() {
  return useContext(ConnectionContext)
}
