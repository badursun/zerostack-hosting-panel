import { defineConfig, devices } from '@playwright/test'

const port = Number(process.env.PICKERS_PORT ?? 5279)

// Runs the new Select/DatePicker components on a harness page served with the panel's CSP.
export default defineConfig({
  testDir: './e2e-pickers',
  timeout: 60_000,
  fullyParallel: false,
  workers: 1,
  reporter: 'list',
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    contextOptions: { reducedMotion: 'reduce' },
  },
  projects: [
    { name: 'desktop', use: { ...devices['Desktop Chrome'], viewport: { width: 1440, height: 900 } } },
    { name: 'phone-360', use: { ...devices['Galaxy S9+'], viewport: { width: 360, height: 740 } } },
    { name: 'webkit', use: { ...devices['Desktop Safari'], viewport: { width: 1280, height: 800 } } },
  ],
  webServer: {
    command: 'pnpm exec vite build --config vite.pickers.config.ts && node scripts/pickers-server.mjs',
    cwd: '.',
    url: `http://127.0.0.1:${port}/pickers.html`,
    reuseExistingServer: false,
    timeout: 60_000,
  },
})
