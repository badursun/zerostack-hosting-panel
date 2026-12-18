import { expect, test } from '@playwright/test'
import { createHash } from 'node:crypto'
import { strToU8, zipSync } from 'fflate'
import { expectOrigin, originGet, signIn, watchConsole } from './helpers'

function sources() {
  const filler = '      <!-- filler comment that the minifier can drop -->\n'.repeat(40)
  const paras = '      <p class="copy" id="line">Paragraph with <span>some</span> <span>words</span> and text.</p>\n'.repeat(18)
  const html = `<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8">
    <title>  Small code  </title>
    <link rel="stylesheet" href="css/site.css" />
    <script src="js/pinned.js" integrity="sha384-pinned"></script>
    <!-- a regular comment that should go -->
    <!--[if IE]><p>old browser</p><![endif]-->
  </head>
  <body>
${filler}    <form method="get" action="/search">
      <p class="lead" id="intro" title="Hello">Hello <span>inline</span> <span>spacing</span> and text.</p>
      <input type="text" name="q" value="" />
    </form>
${paras}    <script>/* inside script stays */ function insidePage() { return 1; }</script>
    <style>/* inside style stays */ .inside { color: red; }</style>
  </body>
</html>
`
  const css = '/* stylesheet comment */\n' + '/* rule comment */\n.hero > .title {\n  margin: 0px;\n  padding: 0px;\n  color: #ff0000;\n  font-weight: bold;\n}\n'.repeat(70)
  const app = `// app comment that does not need to ship
/* another comment */
function topLevelName(message) {
  const localValue = 40 + 2;
  return message + localValue;
}
${"console.log(topLevelName('hello from the app'), 'padding line that stays in the code');\n".repeat(60)}`
  const pinned = `function pinnedAssetName() {
  // this file is named with an integrity checksum
  return 'pinned';
}
${"console.log(pinnedAssetName(), 'pinned file padding line');\n".repeat(50)}`
  const broken = 'function broken( {\n' + '// broken padding line\n'.repeat(80)
  return { html, css, app, pinned, broken }
}

test('code minification: plan, choose, serve smaller copies and turn off', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360'].includes(info.project.name), 'desktop and phone-360 are enough')
  test.setTimeout(120_000)
  const problems = watchConsole(page)
  const src = sources()
  const domain = `minify-${info.project.name}-${Date.now()}.example.com`
  const name = `Small code ${info.project.name}`
  await signIn(page)
  await page.getByRole('button', { name: 'New site' }).first().click()
  const newSite = page.getByRole('dialog', { name: 'New site' })
  await newSite.getByLabel('Site name').fill(name)
  await newSite.getByLabel('Domain').fill(domain)
  const files: Record<string, Uint8Array> = {
    'index.html': strToU8(src.html),
    'css/site.css': strToU8(src.css),
    'js/app.js': strToU8(src.app),
    'js/pinned.js': strToU8(src.pinned),
    'js/broken.js': strToU8(src.broken),
  }
  await newSite.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: Buffer.from(zipSync(files)) })
  await newSite.getByRole('button', { name: 'Create site' }).click()
  await expect(newSite.getByText(`${name} is published.`)).toBeVisible({ timeout: 20_000 })
  await newSite.getByRole('button', { name: 'Open site' }).click()
  await expectOrigin(domain, '/', (r) => r.status === 200)
  expect((await originGet(domain, '/js/app.js')).body).toBe(src.app)

  await page.getByRole('dialog', { name }).getByRole('button', { name: /^Performance & optimization/ }).click()
  const tools = page.getByRole('dialog', { name: 'Performance & optimization' })
  await tools.getByRole('button', { name: /^Minify code/ }).click()
  const minify = page.getByRole('dialog', { name: 'Minify code' })
  await expect(minify.getByText(/\d+ of \d+ files will be minified/)).toBeVisible()
  await expect(minify.getByRole('checkbox', { name: /pinned\.js/ })).toBeDisabled()
  await expect(minify.getByRole('checkbox', { name: /broken\.js/ })).toBeDisabled()
  await expect(minify.getByText('Named in a page with an integrity checksum')).toBeVisible()
  await minify.getByRole('checkbox', { name: /css\/site\.css/ }).uncheck()
  await page.screenshot({ path: info.outputPath('01-plan.png'), animations: 'disabled' })
  await minify.getByRole('button', { name: /Minify \d+ files?/ }).click()
  await expect(minify.getByText(/^\d+ files? minified; visitors download .* less after Brotli\.$/)).toBeVisible({ timeout: 30_000 })
  await expect(minify.getByText('Before (Brotli 11)')).toBeVisible()
  await expect(minify.getByText('After (Brotli 11)')).toBeVisible()
  await expect(minify.getByRole('button', { name: 'Turn off' })).toBeVisible()
  await page.screenshot({ path: info.outputPath('02-result.png'), animations: 'disabled' })

  // Origin sends smaller code with its own validator; the source is untouched and the
  // minified copies follow the setting on later publications.
  await expectOrigin(domain, '/js/app.js', (r) => r.body != null && !r.body.includes('app comment') && r.body.includes('topLevelName'))
  const appServed = await originGet(domain, '/js/app.js')
  expect(appServed.status).toBe(200)
  expect(appServed.body).not.toBe(src.app)
  expect(appServed.body).toContain('topLevelName')
  expect(appServed.body).not.toContain('app comment')
  const sourceTag = `"${createHash('sha256').update(src.app).digest('hex').slice(0, 32)}"`
  expect(appServed.headers.etag).toMatch(/^"[0-9a-f]{32}"$/)
  expect(appServed.headers.etag).not.toBe(sourceTag)
  expect((await originGet(domain, '/js/app.js', { 'If-None-Match': String(appServed.headers.etag) })).status).toBe(304)
  expect((await originGet(domain, '/js/app.js', { 'Accept-Encoding': 'br' })).headers['content-encoding']).toBe('br')
  const pageServed = (await originGet(domain, '/')).body
  expect(pageServed).toContain('<!doctype html>')
  expect(pageServed).toContain('</span> <span>')
  expect(pageServed).not.toContain('regular comment')
  expect(pageServed).toContain('<script>/* inside script stays */ function insidePage() { return 1; }</script>')
  expect((await originGet(domain, '/css/site.css')).body).toBe(src.css)
  expect((await originGet(domain, '/js/pinned.js')).body).toBe(src.pinned)
  expect((await originGet(domain, '/js/broken.js')).body).toBe(src.broken)
  // Editor/text API reads the source, not the served copy.
  const editorSource = await page.evaluate(async (d) => {
    const sites = await (await fetch('/api/sites')).json()
    const found = sites.sites.find((s: { domains: { name: string }[] }) => s.domains.some((x) => x.name === d))
    const text = await (await fetch(`/api/sites/${found.id}/files/text?path=${encodeURIComponent('/js/app.js')}`)).json()
    return text.content as string
  }, domain)
  expect(editorSource).toBe(src.app)

  // Turning off is a release: the source is served again.
  await minify.getByRole('button', { name: 'Turn off' }).click()
  await expect(minify.getByText('Minification is off. Original files are served again.')).toBeVisible({ timeout: 30_000 })
  await expectOrigin(domain, '/js/app.js', (r) => r.body === src.app)
  await expectOrigin(domain, '/', (r) => r.body === src.html)
  await page.screenshot({ path: info.outputPath('03-off.png'), animations: 'disabled' })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  if (info.project.name !== 'webkit') expect(problems).toEqual([])
})
