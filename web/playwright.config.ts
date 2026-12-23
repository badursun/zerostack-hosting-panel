import { defineConfig, devices } from '@playwright/test'

const port = Number(process.env.E2E_CONTROL_PORT ?? 18580)

// Monaco picks Cmd or Ctrl from the user agent. Headless Chromium on macOS does not deliver
// Cmd shortcuts reliably, so every project presents a Linux/Android browser and the tests
// press Control (real Cmd+S was checked by hand in Chrome on macOS).
const linux = 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36' // scan-private:allow (browser version)
const android = 'Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36' // scan-private:allow (browser version)

// The browser tests run against the real binary (control + origin), built by `make build`.
export default defineConfig({
  testDir: './e2e',
  timeout: 60_000,
  fullyParallel: false,
  workers: 1,
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  use: {
    baseURL: `http://localhost:${port}`,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    // Sheets slide in from the side. On a slow machine a sheet can stand still for two frames
    // before it starts to move; a click aimed at it then lands beside it. With reduced motion
    // (which the panel honours) it is in its place at once.
    contextOptions: { reducedMotion: 'reduce' },
  },
  projects: [
    { name: 'desktop', use: { ...devices['Desktop Chrome'], viewport: { width: 1440, height: 900 }, userAgent: linux } },
    { name: 'tablet', use: { ...devices['Desktop Chrome'], viewport: { width: 820, height: 1180 }, hasTouch: true, userAgent: linux } },
    { name: 'phone-390', use: { ...devices['Pixel 7'], viewport: { width: 390, height: 844 }, userAgent: android } },
    { name: 'phone-360', use: { ...devices['Galaxy S9+'], viewport: { width: 360, height: 740 }, userAgent: android } },
    { name: 'webkit', use: { ...devices['Desktop Safari'], viewport: { width: 1280, height: 800 }, userAgent: linux } },
    // Firefox only checks that a real visitor's form post is accepted; the panel is tested elsewhere.
    { name: 'firefox', testMatch: /forms-browsers\.spec\.ts/, use: { ...devices['Desktop Firefox'], viewport: { width: 1280, height: 800 } } },
  ],
  webServer: {
    command: '../scripts/e2e-server.sh',
    cwd: '.',
    env: { BIN: '../bin/zerostack' },
    url: `http://localhost:${port}/api/health`,
    reuseExistingServer: false,
    timeout: 30_000,
  },
})
