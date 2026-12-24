import { afterEach, describe, expect, it, vi } from 'vitest'
import { openPreviewTab } from './preview-tab'

afterEach(() => vi.restoreAllMocks())

function fakeTab() {
  const doc = document.implementation.createHTMLDocument('')
  return { document: doc, opener: {} as unknown, location: { href: '' }, close: vi.fn() }
}

describe('openPreviewTab', () => {
  it('shows a waiting note in the new tab, then sends it to the link', async () => {
    const tab = fakeTab()
    vi.spyOn(window, 'open').mockReturnValue(tab as unknown as Window)
    let release: (url: string) => void = () => undefined
    const done = openPreviewTab(() => new Promise<string>((r) => (release = r)), 'Preparing the preview…')
    expect(tab.document.title).toBe('Preparing the preview…')
    expect(tab.document.body.textContent).toBe('Preparing the preview…')
    release('https://p.example.com/_zs/open/abc')
    await expect(done).resolves.toBe('tab')
    expect(tab.location.href).toBe('https://p.example.com/_zs/open/abc')
    expect(tab.opener).toBeNull()
  })

  it('closes the tab again when the link cannot be had', async () => {
    const tab = fakeTab()
    vi.spyOn(window, 'open').mockReturnValue(tab as unknown as Window)
    await expect(openPreviewTab(() => Promise.reject(new Error('preview.disabled')), 'x')).rejects.toThrow('preview.disabled')
    expect(tab.close).toHaveBeenCalled()
  })
})
