// Prints the Playwright browsers a CI e2e part needs, read from the configs themselves: the
// browser of every named project of playwright.config.ts, and with --pickers every project of
// playwright.pickers.config.ts. Usage: node scripts/e2e-browsers.mjs [--pickers] project...
const args = process.argv.slice(2)
const pickers = args.includes('--pickers')
const wanted = args.filter((a) => a !== '--pickers')
const browserOf = (project) => project.use?.browserName ?? project.use?.defaultBrowserType ?? 'chromium'

const { default: main } = await import('../playwright.config.ts')
const browsers = new Set()
for (const name of wanted) {
  const project = main.projects.find((p) => p.name === name)
  if (!project) {
    console.error(`e2e-browsers: no project "${name}" in playwright.config.ts`)
    process.exit(1)
  }
  browsers.add(browserOf(project))
}
if (pickers) {
  const { default: picker } = await import('../playwright.pickers.config.ts')
  for (const project of picker.projects) browsers.add(browserOf(project))
}
console.log([...browsers].sort().join(' '))
