import { useState } from 'react'
import { api } from '@/services/api'
import { useAuth } from '@/hooks/useAuth'

/**
 * ChangePasswordScreen — leftover LO-24.
 *
 * A user who logged in with a password someone else knows (a new user, a
 * password an admin reset, the first admin from the install) must pick a new
 * one before Sharko does anything else for them. The server refuses every
 * other call until then, so this screen takes the place of the whole app:
 * App.tsx shows it before any page that would load data. Log out is the only
 * other way out.
 */
export function ChangePasswordScreen() {
  const { username, logout, passwordChanged } = useAuth()
  const [currentPassword, setCurrentPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    if (!currentPassword || !newPassword || !confirmPassword) {
      setError('Fill in all three fields.')
      return
    }
    if (newPassword !== confirmPassword) {
      setError('The two new passwords are not the same.')
      return
    }
    if (newPassword.length < 12) {
      setError('The new password needs at least 12 characters.')
      return
    }
    setSaving(true)
    try {
      await api.updatePassword(currentPassword, newPassword)
      passwordChanged?.()
    } catch (err) {
      setError(err instanceof Error && err.message ? err.message : 'The new password was not saved. Try again.')
      setSaving(false)
    }
  }

  const inputClass =
    'block w-full rounded-md border border-[#5a9dd0] bg-[#e0f0ff] px-3 py-2.5 text-sm text-[#0a2a4a] focus:border-[#9fcffb] focus:outline-none focus:ring-1 focus:ring-[#9fcffb]'

  return (
    <div className="flex min-h-screen items-center justify-center bg-[#f0f7ff] px-6 py-12">
      <div className="w-full max-w-md">
        <div className="mb-8 flex flex-col items-center gap-2 text-center">
          <img src="/sharko-banner.png" alt="Sharko" className="h-14 w-auto" loading="eager" />
          <h1
            className="text-2xl text-[#0a2a4a]"
            style={{ fontFamily: '"Quicksand", sans-serif', fontWeight: 700 }}
          >
            Pick a new password
          </h1>
          <p className="text-sm text-[#1a4a6a]">
            The password you logged in with was made for you. Pick your own password before you go on.
          </p>
          {username && (
            <p className="text-xs text-[#4a8abf]" data-testid="change-password-user">
              Logged in as {username}.
            </p>
          )}
        </div>

        <form onSubmit={handleSubmit} className="space-y-5" aria-label="Pick a new password">
          <div>
            <label htmlFor="current-password" className="mb-1.5 block text-xs text-[#4a8abf]">
              Password you logged in with
            </label>
            <input
              id="current-password"
              type="password"
              value={currentPassword}
              onChange={(e) => setCurrentPassword(e.target.value)}
              autoComplete="current-password"
              autoFocus
              className={inputClass}
            />
          </div>
          <div>
            <label htmlFor="new-password" className="mb-1.5 block text-xs text-[#4a8abf]">
              New password
            </label>
            <input
              id="new-password"
              type="password"
              value={newPassword}
              onChange={(e) => setNewPassword(e.target.value)}
              autoComplete="new-password"
              aria-describedby="new-password-hint"
              className={inputClass}
            />
            <p id="new-password-hint" className="mt-1 text-xs text-[#4a8abf]">
              At least 12 characters.
            </p>
          </div>
          <div>
            <label htmlFor="confirm-password" className="mb-1.5 block text-xs text-[#4a8abf]">
              New password again
            </label>
            <input
              id="confirm-password"
              type="password"
              value={confirmPassword}
              onChange={(e) => setConfirmPassword(e.target.value)}
              autoComplete="new-password"
              className={inputClass}
            />
          </div>

          {error && (
            <p role="alert" className="text-sm text-red-600">
              {error}
            </p>
          )}

          <button
            type="submit"
            disabled={saving}
            className="w-full rounded-full bg-[#0a2a4a] px-4 py-2.5 text-sm font-semibold text-white transition-colors hover:bg-[#14466e] focus:outline-none focus:ring-2 focus:ring-[#9fcffb] focus:ring-offset-2 disabled:opacity-50"
          >
            {saving ? 'Saving...' : 'Save new password'}
          </button>
        </form>

        <div className="mt-6 text-center">
          <button
            type="button"
            onClick={() => logout()}
            className="text-sm text-[#4a8abf] underline hover:text-[#0a2a4a]"
          >
            Log out
          </button>
        </div>
      </div>
    </div>
  )
}

export default ChangePasswordScreen
