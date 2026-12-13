import { defineConfig } from '@playwright/test'

// The setup wizard test. Run by tests/install/wizard.go, never by hand with
// real values on the command line: everything the test needs comes in as
// environment variables (see wizard.spec.ts).
//
// retries is 0 on purpose. A wizard step that fails is a wizard that fails a
// person, so it is never tried again.
const out = process.env.WIZARD_OUT || 'test-results'

export default defineConfig({
  testDir: '.',
  testMatch: 'wizard.spec.ts',
  fullyParallel: false,
  workers: 1,
  retries: 0,
  timeout: 12 * 60 * 1000,
  outputDir: out + '/artifacts',
  reporter: [
    ['list'],
    ['json', { outputFile: out + '/report.json' }],
  ],
  use: {
    baseURL: process.env.WIZARD_SHARKO_URL,
    headless: true,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    // A fresh browser every run. Nothing from the owner's own Chrome is used.
    acceptDownloads: false,
  },
  projects: [{ name: 'chromium', use: { browserName: 'chromium' } }],
})
