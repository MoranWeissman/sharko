/**
 * Leftover LO-30: Renew on an API key ran at once, with no "are you sure"
 * and no choice of how long. Both pages that list keys (API Keys, and the
 * keys part of Users) now ask first, in a confirm box with this choice in
 * it. The server counts the days from today, between 1 and 365.
 */

export type KeyNoun = 'key' | 'token'

export const RENEW_DEFAULT_DAYS = 90
export const RENEW_OPTIONS = [
  { label: '30 days', value: 30 },
  { label: '90 days (default)', value: RENEW_DEFAULT_DAYS },
  { label: '180 days', value: 180 },
  { label: '365 days', value: 365 },
] as const

export function renewConfirmTitle(name: string): string {
  return `Renew "${name}"?`
}

export function renewConfirmText(noun: KeyNoun): string {
  return `The ${noun} stays the same, so everything that uses it keeps working. Pick how long it runs from today.`
}

export function renewedNotice(name: string, days: number, noun: KeyNoun): string {
  return `"${name}" now runs for ${days} days from today. The ${noun} itself did not change.`
}

export function renewButtonHint(noun: KeyNoun): string {
  return `Pick how long this ${noun} runs from today. The ${noun} itself does not change.`
}

export function RenewDaysChoice({ value, onChange }: { value: number; onChange: (days: number) => void }) {
  return (
    <div className="mt-3">
      <label htmlFor="renew-days" className="mb-1 block text-sm font-medium text-[#0a3a5a] dark:text-gray-300">
        Runs for
      </label>
      <select
        id="renew-days"
        value={value}
        onChange={(e) => onChange(Number(e.target.value))}
        className="w-full rounded-md border border-[#5a9dd0] px-3 py-2 text-sm focus:border-teal-500 focus:outline-none focus:ring-1 focus:ring-teal-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-200"
      >
        {RENEW_OPTIONS.map((opt) => (
          <option key={opt.value} value={opt.value}>
            {opt.label}
          </option>
        ))}
      </select>
    </div>
  )
}
