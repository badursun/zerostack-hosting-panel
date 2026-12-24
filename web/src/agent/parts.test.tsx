import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/api/client'
import { uploadForm } from '@/api/upload'
import { I18nProvider } from '@/i18n/provider'
import { Composer, ToolStep, UsageLine } from './parts'

vi.mock('@/api/upload', () => ({ uploadForm: vi.fn() }))

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  vi.mocked(uploadForm).mockReset()
})

const usage = { input: 12, output: 1200, cache_read: 0, cache_write: 0, reasoning: 0 }
const render1 = (u: Partial<Parameters<typeof UsageLine>[0]['usage']>) =>
  render(
    <I18nProvider>
      <UsageLine usage={{ ...usage, ...u }} />
    </I18nProvider>,
  ).container.querySelector('p') as HTMLParagraphElement
// The short line people see, and the exact figures of its tooltip.
const line = (u: Partial<Parameters<typeof UsageLine>[0]['usage']>) => render1(u).querySelector('[aria-hidden="true"]')?.textContent
const detail = (u: Partial<Parameters<typeof UsageLine>[0]['usage']>) => render1(u).title

describe('UsageLine', () => {
  it('is one short line; the exact figures, cache writes included, are its tooltip', () => {
    expect(line({ cache_write: 38648 })).toBe('40K tokens')
    expect(detail({ cache_write: 38648 })).toBe('12 in, 1,200 out · 38,648 written to cache')
    expect(line({ cache_read: 51800 })).toBe('1K tokens · 52K from cache')
  })
  it('never rounds a small cost to nothing', () => {
    expect(line({ cost: 0.0004, cost_source: 'table' })).toContain('<$0.01 (estimate)')
    expect(line({ cost: 0.0004, cost_source: 'api' })).toMatch(/<\$0\.01$/)
    expect(line({ cost: 0.126, cost_source: 'table' })).toContain('about $0.13 (estimate)')
  })
})

describe('ToolStep', () => {
  it('never shows the code name of a tool', () => {
    const word = (name: string) =>
      render(
        <I18nProvider>
          <ToolStep part={{ type: `tool-${name}`, toolCallId: 'c', state: 'output-available', input: { path: '/index.html' } }} />
        </I18nProvider>,
      ).container.textContent
    expect(word('edit_file')).toBe('Changed/index.html')
    expect(word('new_tool')).toBe('Used a tool/index.html')
  })
})

describe('Composer files', () => {
  let session = 0
  const open = () => {
    const { container } = render(
      <I18nProvider>
        <Composer sessionId={`s${session++}`} busy={false} onSend={() => undefined} onStop={() => undefined} />
      </I18nProvider>,
    )
    const input = container.querySelector('input[type=file]') as HTMLInputElement
    return (names: string[]) => fireEvent.change(input, { target: { files: names.map((n) => new File(['x'], n)) } })
  }

  it('says why a file was refused, and what to do with a HEIC photo', async () => {
    vi.mocked(uploadForm).mockRejectedValue(new ApiError(422, 'upload.type_not_allowed'))
    open()(['run.php', 'tool.exe', 'IMG_1.HEIC'])
    // The chips name the files; the reason is said once, without repeating the names.
    await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('This kind of file cannot be given to the agent.'))
    expect(screen.getByRole('alert').textContent).toContain('HEIC photos do not open in every browser.')
    expect(screen.getByRole('alert').textContent).not.toContain('run.php')
  })

  it('keeps the files when another view was open, also one that was still on its way', async () => {
    let arrive: (v: unknown) => void = () => undefined
    vi.mocked(uploadForm).mockReturnValue(new Promise((resolve) => (arrive = resolve)) as never)
    const onSend = vi.fn()
    const view = () =>
      render(
        <I18nProvider>
          <Composer sessionId="kept" busy={false} onSend={onSend} onStop={() => undefined} />
        </I18nProvider>,
      )
    const first = view()
    fireEvent.change(first.container.querySelector('input[type=file]') as HTMLInputElement, { target: { files: [new File(['x'], 'photo.jpg')] } })
    first.unmount()
    view()
    expect(screen.getByText('photo.jpg')).toBeInTheDocument()
    arrive({ uploads: [{ id: 'u7', name: 'photo.jpg', size: 1, media_type: 'image/jpeg' }] })
    await waitFor(() => expect(screen.getByRole('button', { name: 'Send' })).toBeEnabled())
    fireEvent.click(screen.getByRole('button', { name: 'Send' }))
    expect(onSend).toHaveBeenCalledWith('', ['u7'])
    expect(screen.queryByText('photo.jpg')).toBeNull()
  })

  it('takes 20 files for a message and says so when there are more', async () => {
    vi.mocked(uploadForm).mockResolvedValue({ uploads: [{ id: 'u', name: 'n', size: 1, media_type: 'text/plain' }] })
    const add = open()
    add(Array.from({ length: 18 }, (_, i) => `a${i}.txt`))
    expect(screen.queryByRole('alert')).toBeNull()
    add(['b1.txt', 'b2.txt', 'b3.txt'])
    await waitFor(() => expect(screen.getByRole('alert').textContent).toBe('At most 20 files at a time.'))
    expect(uploadForm).toHaveBeenCalledTimes(20)
  })
})
