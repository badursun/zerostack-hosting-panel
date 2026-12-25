import { expect, test } from '@playwright/test'
import { signIn, siteZip, watchConsole } from './helpers'

// The agent sheet opens from every screen and follows a session over its stream. No provider is
// configured in the test server, so a turn ends with that reason, which the chat shows.
test('agent sheet: start a session and see the turn end, from any screen', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-390', 'webkit'].includes(info.project.name), 'three browsers are enough')
  test.setTimeout(120_000) // one long tour through every part of the sheet
  const problems = watchConsole(page)
  await signIn(page)

  // A site to work on.
  const name = `Agent ${info.project.name}`
  await page.getByRole('button', { name: 'New site' }).first().click()
  const newSite = page.getByRole('dialog', { name: 'New site' })
  await newSite.getByLabel('Site name').fill(name)
  await newSite.getByLabel('Domain').fill(`agent-${info.project.name}-${Date.now()}.example.com`)
  await newSite.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) })
  await newSite.getByRole('button', { name: 'Create site' }).click()
  await expect(newSite.getByText('is published.')).toBeVisible()
  await newSite.getByRole('button', { name: 'Done' }).click()
  // In the top bar on wide screens, at the bottom corner on phones: one of them is shown.
  const open = page.getByRole('button', { name: 'Agent', exact: true }).filter({ visible: true })

  // Without providers the sheet says so up front and leads to the settings; no session is offered.
  await open.click()
  const sheet = page.getByRole('dialog', { name: 'Site agent' })
  await expect(sheet).toBeVisible()
  await expect(sheet.getByText('No AI provider is set up yet.', { exact: false })).toBeVisible()
  await expect(sheet.getByRole('button', { name: 'New session' })).toHaveCount(0)
  await sheet.getByRole('button', { name: 'Go to AI settings' }).click()
  await expect(sheet).toBeHidden()
  await expect(page).toHaveURL(/\/settings\/ai$/)

  // With a provider (its settings come with G1, answered here) a session starts and its turn
  // runs on the server; without a real provider it ends with that reason.
  await page.route('**/api/agent/providers', (route) => route.fulfill({ json: { providers: [{ id: 'p1', kind: 'anthropic', name: 'Test provider', state: 'ok' }] } }))
  await page.route('**/api/agent/providers/p1/models', (route) => route.fulfill({ json: { models: [{ id: 'm1', name: 'Model one', tools: true }, { id: 'm2', name: 'Model two', tools: true }] } }))
  await page.goto('/audit')
  await open.click()
  await page.getByRole('dialog', { name: 'Site agent' }).getByRole('button', { name: 'New session' }).click()
  const form = page.getByRole('dialog', { name: 'New session' })
  await form.getByRole('combobox', { name: 'Site' }).click()
  await page.getByRole('option', { name }).click()
  await expect(form.getByRole('button', { name: 'Start' })).toBeDisabled() // site chosen, provider and model not yet
  await form.getByRole('combobox', { name: 'Provider' }).click()
  await page.getByRole('option', { name: 'Test provider' }).click()
  await form.getByRole('combobox', { name: 'Model' }).click()
  await page.getByRole('option', { name: 'Model one' }).click()
  await form.getByRole('button', { name: 'Start' }).click()

  const chat = page.getByRole('dialog', { name: 'Site agent' })
  // The chat says which site it changes and with which model; an empty one says what to do.
  // The header: back on the left, the session as the title (site and time until the first
  // message), and under it the model's name (and the site, once the title is the message).
  await expect(chat.getByRole('heading', { name: new RegExp(`^${name} · `) })).toBeVisible()
  await expect(chat.getByText('Model one', { exact: true })).toBeVisible() // the title already names the site
  await expect(chat.getByText(`Say what should change on ${name}.`, { exact: false })).toBeVisible()

  // Typed text survives going back to the session list (QA #12).
  await chat.getByRole('textbox', { name: 'Message to the agent' }).fill('Change the title to Hello')
  await chat.getByRole('button', { name: 'Back to sessions' }).click()
  await chat.getByRole('button', { name: new RegExp(name) }).first().click()
  await expect(chat.getByRole('textbox', { name: 'Message to the agent' })).toHaveValue('Change the title to Hello')

  // A second window of the same panel, open on the session and idle, shows a turn started here.
  const other = await page.context().newPage()
  await other.route('**/api/agent/providers', (route) => route.fulfill({ json: { providers: [{ id: 'p1', kind: 'anthropic', name: 'Test provider', state: 'ok' }] } }))
  await other.goto('/sites')
  await other.getByRole('button', { name: 'Agent', exact: true }).filter({ visible: true }).click()
  const otherChat = other.getByRole('dialog', { name: 'Site agent' })
  await otherChat.getByRole('button', { name: new RegExp(name) }).first().click()
  await expect(otherChat.getByText(`Say what should change on ${name}.`, { exact: false })).toBeVisible()

  await chat.getByRole('textbox', { name: 'Message to the agent' }).press('Enter')
  await expect(chat.getByText('Change the title to Hello').last()).toBeVisible()
  await expect(chat.getByText('The provider of this session was removed.', { exact: false })).toBeVisible()
  await expect(otherChat.getByText('Change the title to Hello').last()).toBeVisible({ timeout: 15_000 })
  await expect(otherChat.getByText('The provider of this session was removed.', { exact: false })).toBeVisible()
  await other.close()

  // The model of the session can be changed for its next turns (QA #15).
  await chat.getByRole('button', { name: 'More actions for the session' }).click()
  await page.getByRole('menuitem', { name: 'Change model' }).click()
  const change = page.getByRole('alertdialog', { name: 'Change model' })
  await change.getByRole('combobox', { name: 'Model' }).click()
  await page.getByRole('option', { name: 'Model two' }).click()
  await change.getByRole('button', { name: 'Use this model' }).click()
  await expect(change).toBeHidden()
  await expect(chat.getByText(`${name} · Model two`, { exact: true })).toBeVisible()

  // The prompt box grows with its text and is small again after sending; a refused file says why.
  const box = chat.getByRole('textbox', { name: 'Message to the agent' })
  const height = async () => (await box.boundingBox())?.height ?? 0
  const oneLine = await height()
  await box.fill('one\ntwo\nthree\nfour')
  expect(await height()).toBeGreaterThan(oneLine + 40)
  await box.fill('one')
  expect(await height()).toBeCloseTo(oneLine, 0) // and gets smaller again
  await box.fill('')
  expect(await height()).toBeCloseTo(oneLine, 0)
  await chat.locator('input[type=file]').setInputFiles({ name: 'run.exe', mimeType: 'application/octet-stream', buffer: Buffer.from('MZ\x90\x00\x03\x00') })
  await expect(chat.getByRole('alert')).toHaveText('This kind of file cannot be given to the agent.')
  await chat.getByRole('button', { name: 'Remove run.exe' }).click()
  await expect(chat.getByRole('alert')).toHaveCount(0)

  // Files go with a message: chosen with the attach button (or dropped), uploaded at once.
  await chat.locator('input[type=file]').setInputFiles({ name: 'hours.txt', mimeType: 'text/plain', buffer: Buffer.from('Mon-Fri 9-17\n') })
  await expect(chat.getByRole('list', { name: 'Attached files' }).getByText('hours.txt')).toBeVisible()
  await expect(chat.getByRole('button', { name: 'Send' })).toBeEnabled()
  await chat.getByRole('textbox', { name: 'Message to the agent' }).fill('Put these hours on the contact page')
  await chat.getByRole('button', { name: 'Send' }).click()
  await expect(chat.getByText('1 file attached')).toBeVisible()
  await expect(chat.getByRole('list', { name: 'Attached files' })).toHaveCount(0)

  // The draft bar (its content is given here: no model ran): changes, a read-only file, and a
  // Publish that refuses when the live site changed meanwhile.
  await page.route('**/api/agent/sessions/*/draft', (route) =>
    route.fulfill({
      json: { draft: { id: 'd1', state: 'open', base_generation: 1, expires_at: '2027-01-07T00:00:00Z' }, changes: [{ path: '/contact.html', kind: 'changed', size: 120 }] },
    }),
  )
  await page.route('**/api/agent/sessions/*/draft/file?*', (route) => route.fulfill({ json: { info: { size: 20, type: 'text/html' }, text: '<p>Mon-Fri 9-17</p>' } }))
  await page.route('**/api/agent/sessions/*/draft/publish', (route) => route.fulfill({ status: 409, json: { error: { code: 'draft.live_changed' } } }))
  // A turn that is still running (its stream is answered here and held open): only a quiet line,
  // no Preview or Publish until it finishes.
  const sse = (parts: object[], done: boolean) =>
    parts.map((p, i) => `id: ${9000 + i}\ndata: ${JSON.stringify(p)}\n\n`).join('') + (done ? 'data: [DONE]\n\n' : '')
  let finish: () => void = () => undefined
  const finished = new Promise<void>((resolve) => (finish = resolve))
  await page.route('**/api/agent/sessions/*/messages', (route) =>
    route.fulfill({
      contentType: 'text/event-stream',
      body: sse([{ type: 'start', messageId: 'held-1' }, { type: 'start-step' }, { type: 'data-zs-files', data: { changed: ['/contact.html'] } }], false),
    }),
  )
  let told = false
  await page.route('**/api/agent/sessions/*/stream', async (route) => {
    await finished
    // Nothing new when the idle chat looks again.
    if (told) return route.fulfill({ status: 204 })
    told = true
    await route.fulfill({
      contentType: 'text/event-stream',
      body: sse([{ type: 'text-start', id: 't' }, { type: 'text-delta', id: 't', delta: `${Array.from({ length: 30 }, (_, i) => `Line ${i + 1}.`).join('\n\n')}\n\nShall I change the title too?` }, { type: 'text-end', id: 't' }, { type: 'finish-step' }, { type: 'finish', finishReason: 'stop' }], true),
    })
  })
  // Enter does nothing while the turn before is still ending.
  await expect(chat.getByRole('button', { name: 'Stop' })).toHaveCount(0)
  await chat.getByRole('textbox', { name: 'Message to the agent' }).fill('Thanks')
  await expect(chat.getByRole('textbox', { name: 'Message to the agent' })).toHaveValue('Thanks')
  // The turn before has ended (Send, not Stop): a message is only taken when no turn runs.
  await expect(chat.getByRole('button', { name: 'Send' })).toBeVisible()
  await chat.getByRole('textbox', { name: 'Message to the agent' }).press('Enter')
  await expect(chat.getByText('The agent is working on the draft. Preview and Publish come when it is done.')).toBeVisible()
  await expect(chat.getByRole('button', { name: 'Publish' })).toHaveCount(0)
  finish()
  const bar = chat.getByRole('region', { name: 'Draft' })
  await expect(bar.getByRole('button', { name: 'Publish' })).toBeVisible()
  // The end of the answer stays in view above the bar that just grew.
  await expect.poll(async () => {
    const last = await chat.getByText('Shall I change the title too?').boundingBox()
    const top = await bar.boundingBox()
    return last !== null && top !== null && last.y + last.height <= top.y
  }).toBe(true)
  // One primary button: while Publish shows, Send is an outline button.
  await expect(chat.getByRole('button', { name: 'Send' })).toHaveAttribute('data-variant', 'outline')
  await expect(bar.getByText('The agent stopped before it said it was done.', { exact: false })).toHaveCount(0)
  await bar.getByRole('button', { name: '1 change in the draft' }).click()
  await bar.getByRole('button', { name: '/contact.html' }).click()
  const view = page.getByRole('dialog', { name: '/contact.html' })
  await expect(view.getByText('<p>Mon-Fri 9-17</p>')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(view).toBeHidden()
  await bar.getByRole('button', { name: 'Publish' }).click()
  await expect(bar.getByText('The live site changed since the draft started, so it was not published.', { exact: false })).toBeVisible()
  // The way out: update the draft from live; a file both changed is named, the rest carries over.
  await page.route('**/api/agent/sessions/*/draft/update', (route) => route.fulfill({ json: { base_generation: 3, conflicts: ['/css/site.css'] } }))
  await bar.getByRole('button', { name: 'Update the draft from the live site' }).click()
  await expect(bar.getByText('This file was changed on the live site too', { exact: false })).toBeVisible()
  await expect(bar.getByText('/css/site.css')).toBeVisible()
  await expect(bar.getByRole('button', { name: 'Update the draft from the live site' })).toHaveCount(0)
  await page.unrouteAll({ behavior: 'ignoreErrors' })
  await page.route('**/api/agent/providers', (route) => route.fulfill({ json: { providers: [{ id: 'p1', kind: 'anthropic', name: 'Test provider', state: 'ok' }] } }))

  // Closed, another screen opened in the panel, opened again: the same conversation is there.
  await page.keyboard.press('Escape')
  await expect(chat).toBeHidden()
  if (info.project.name === 'phone-390') await page.getByRole('button', { name: 'Toggle sidebar' }).click()
  await page.getByRole('link', { name: 'Settings' }).click()
  await open.click()
  await expect(chat.getByText('Change the title to Hello').last()).toBeVisible()
  await chat.getByRole('button', { name: 'Back to sessions' }).click()
  await expect(chat.getByRole('button', { name: `Change the title to Hello ${name} Ready` })).toBeVisible()
  // Deleting a session is in its menu, not beside the prompt box.
  await chat.getByRole('button', { name: `Change the title to Hello ${name}` }).click()
  await chat.getByRole('button', { name: 'More actions for the session' }).click()
  await page.getByRole('menuitem', { name: 'Delete session' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete session' }).click()
  await expect(chat.getByRole('button', { name: `Change the title to Hello ${name}` })).toHaveCount(0)
  expect(problems).toEqual([])
})
