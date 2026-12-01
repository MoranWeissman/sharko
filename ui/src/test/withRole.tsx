import type { ReactNode } from 'react'
import { AuthContext } from '@/hooks/useAuth'

/**
 * withRole — a render wrapper that puts a logged-in user with the given role
 * in AuthContext, so RoleGuard shows what that role may press.
 *
 *   render(<ConnectionSection />, { wrapper: withRole('viewer') })
 */
export function withRole(role: 'admin' | 'operator' | 'viewer') {
  const value = {
    token: 'test-token',
    username: role === 'admin' ? 'admin' : `a-${role}`,
    role,
    login: async () => {},
    logout: () => {},
    isAuthenticated: true,
    isAdmin: role === 'admin',
    loading: false,
    error: null,
  }
  return function RoleWrapper({ children }: { children: ReactNode }) {
    return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
  }
}
