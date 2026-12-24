// The pieces of the agent chat, in the manner of shadcn-style AI components but written for this
// panel (ADR-0026): a quiet line per tool step, plain message bubbles, one prompt box.
import { useCallback, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react'
import { ArrowUp, Paperclip, Square, X } from 'lucide-react'
import { ApiError } from '@/api/client'
import { uploadForm } from '@/api/upload'
import { Button } from '@/components/ui/button'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import type { MessageKey, Translate } from '@/i18n/i18n'
import { cn } from '@/lib/utils'
import { Markdown } from '@/ui/markdown'
import { StatusText } from '@/ui/status'
import type { AgentUpload, AgentUsage } from './api'
import type { ChatMessage, ChatPart } from './stream'

type ToolPart = Extract<ChatPart, { toolCallId: string }>

/** What a tool did, in words; a tool this panel does not know gets a general one. A Go test checks that every tool of the agent has a text. */
function toolWord(t: Translate, name: string): string {
  const key = `agent.tool.${name}` as MessageKey
  const word = t(key)
  return word === key ? t('agent.tool.other') : word
}

function toolPath(input: unknown): string {
  if (!input || typeof input !== 'object') return ''
  const v = input as Record<string, unknown>
  const p = v.path ?? v.to ?? v.dir ?? v.query
  return typeof p === 'string' ? p : ''
}

/** One tool call as a quiet line: what it did and on which file. */
export function ToolStep({ part }: { part: ToolPart }) {
  const { t } = useI18n()
  const name = part.type.slice('tool-'.length)
  const word = toolWord(t, name)
  const path = toolPath(part.input)
  // Done is plain (ADR-0026, rule 3): a grey dot; running has the accent; a failure is red and says why.
  const kind = part.state === 'output-error' ? 'bad' : part.state === 'output-available' ? 'muted' : 'info'
  const failure = part.state === 'output-error' ? toolError(t, part.errorText) : ''
  return (
    <div className="text-muted-foreground flex min-w-0 flex-wrap items-center gap-x-2 text-xs" data-tool={name}>
      <StatusText kind={kind}>{word}</StatusText>
      {path && <span className="min-w-0 truncate font-mono">{path}</span>}
      {failure && <span className="text-[var(--status-bad-fg)]">{failure}</span>}
    </div>
  )
}

/** A failed tool's reason in words: the layer answers {"error": code}. */
function toolError(t: ReturnType<typeof useI18n>['t'], raw?: string): string {
  let code = ''
  try {
    code = (JSON.parse(raw ?? '') as { error?: string }).error ?? ''
  } catch {
    code = ''
  }
  const message = code ? errorMessage(t, new ApiError(0, code)) : ''
  return message && message !== t('errors.generic') ? message : t('agent.toolFailed')
}

function usageOf(message: ChatMessage): AgentUsage | null {
  let total: AgentUsage | null = null
  for (const p of message.parts) {
    if (p.type !== 'data-zs-usage') continue
    const u = (p as { data: AgentUsage }).data
    total ??= { input: 0, output: 0, cache_read: 0, cache_write: 0, reasoning: 0 }
    total.input += u.input
    total.output += u.output
    total.cache_read += u.cache_read
    total.cache_write += u.cache_write
    if (u.cost !== undefined) {
      total.cost = (total.cost ?? 0) + u.cost
      total.cost_source = total.cost_source && total.cost_source !== 'api' ? total.cost_source : u.cost_source
    }
  }
  return total
}

/**
 * Tokens are real figures; money only with where it came from, an estimate said as such. One short
 * line ("55K tokens · 52K from cache · <$0.01 (estimate)"); the exact figures are its tooltip and
 * accessible description.
 */
export function UsageLine({ usage }: { usage: AgentUsage }) {
  const { t } = useI18n()
  const exact = (v: number) => new Intl.NumberFormat(t.lang).format(v)
  const short = (v: number) => new Intl.NumberFormat(t.lang, { notation: 'compact', compactDisplay: t.lang === 'tr' ? 'long' : 'short', maximumFractionDigits: 0 }).format(v)
  const total = usage.input + usage.output + usage.cache_write
  const line = [t('agent.usage.total', { tokens: short(total) })]
  if (usage.cache_read) line.push(t('agent.usage.cache', { tokens: short(usage.cache_read) }))
  const detail = [t('agent.usage.tokens', { input: exact(usage.input), output: exact(usage.output) })]
  if (usage.cache_read) detail.push(t('agent.usage.cache', { tokens: exact(usage.cache_read) }))
  if (usage.cache_write) detail.push(t('agent.usage.cacheWrite', { tokens: exact(usage.cache_write) }))
  if (usage.cost !== undefined) {
    // Most turns cost a fraction of a cent: say so instead of a rounded $0.00.
    const small = usage.cost > 0 && usage.cost < 0.01
    const money = new Intl.NumberFormat(t.lang, { style: 'currency', currency: 'USD' }).format(small ? 0.01 : usage.cost)
    const said = usage.cost_source === 'api' ? (small ? t('agent.usage.less', { money }) : money) : t(small ? 'agent.usage.lessEstimate' : 'agent.usage.estimate', { money })
    line.push(said)
    detail.push(said)
  }
  return (
    <p className="text-muted-foreground text-[11px] tabular-nums" title={detail.join(' · ')}>
      <span aria-hidden="true">{line.join(' · ')}</span>
      <span className="sr-only">{detail.join(' · ')}</span>
    </p>
  )
}

export function MessageView({ message }: { message: ChatMessage }) {
  const note = message.parts.find((p) => p.type === 'data-zs-note') as { data: { kind: string; files?: string[] } } | undefined
  if (note) return <NoteLine kind={note.data.kind} files={note.data.files ?? []} />
  if (message.role === 'user') {
    const text = message.parts.map((p) => (p.type === 'text' ? p.text : '')).join('')
    const files = message.parts.filter((p) => p.type === 'data-zs-upload').length
    return (
      <div className="flex flex-col items-end gap-1">
        {text && <div className="bg-muted max-w-[85%] px-3 py-2 text-sm whitespace-pre-wrap">{text}</div>}
        {files > 0 && <UploadCount count={files} />}
      </div>
    )
  }
  const usage = usageOf(message)
  return (
    <div className="grid gap-2">
      {message.parts.map((p, i) => {
        if (p.type === 'text') return p.text ? <Markdown key={i} source={p.text} className="text-sm" /> : null
        if ('toolCallId' in p) return <ToolStep key={p.toolCallId} part={p} />
        return null
      })}
      {usage && <UsageLine usage={usage} />}
    </div>
  )
}

function UploadCount({ count }: { count: number }) {
  const { t } = useI18n()
  return <span className="text-muted-foreground text-xs">{t('agent.filesAttached', { count })}</span>
}

/** What the panel did in the session, as a quiet line between the messages. */
function NoteLine({ kind, files }: { kind: string; files: string[] }) {
  const { t } = useI18n()
  if (kind !== 'draft_updated') return null
  return (
    <p className="text-muted-foreground border-y py-2 text-center text-xs" role="note">
      {t('agent.note.draftUpdated')}
      {files.length > 0 && <> {t('agent.note.keptLive', { files: files.join(', ') })}</>}
    </p>
  )
}

/** A stream or send error, in words. */
export function ChatError({ code }: { code: string }) {
  const { t } = useI18n()
  return <p className="text-[var(--status-bad-fg)] text-sm">{errorMessage(t, new ApiError(0, code))}</p>
}

/** What was typed but not sent, per session, while the panel is open (QA #12). */
const typedText = new Map<string, string>()

/** The box grows with its text, up to its max height; then it scrolls. */
function grow(el: HTMLTextAreaElement | null) {
  if (!el) return
  el.style.height = ''
  if (el.value) el.style.height = `${el.scrollHeight + el.offsetHeight - el.clientHeight}px`
}

/** Files that go with one message; the server takes as many in one request. */
const maxFiles = 20

type Attachment = { key: string; name: string; state: 'uploading' | 'done' | 'error'; id?: string; error?: string }

// The files waiting beside the typed text, kept in the same way; an upload that ends while
// another view is open still arrives here.
const noFiles: Attachment[] = []
const waitingFiles = new Map<string, Attachment[]>()
const fileListeners = new Set<() => void>()
function subscribeFiles(listener: () => void) {
  fileListeners.add(listener)
  return () => void fileListeners.delete(listener)
}
function changeFiles(sessionId: string, change: (all: Attachment[]) => Attachment[]) {
  const next = change(waitingFiles.get(sessionId) ?? noFiles)
  if (next.length > 0) waitingFiles.set(sessionId, next)
  else waitingFiles.delete(sessionId)
  for (const listener of fileListeners) listener()
}

/**
 * The prompt box: Enter sends, Shift+Enter breaks the line; Stop while a turn runs. Files come by
 * the attach button (on phones it offers the camera and the gallery) or by dropping them on the
 * box; they upload at once and go with the next message.
 */
export function Composer({
  sessionId,
  busy,
  disabled,
  quietSend,
  onSend,
  onStop,
}: {
  sessionId: string
  busy: boolean
  disabled?: boolean
  /** Another button is the screen's primary one (Publish): Send is then an outline button. */
  quietSend?: boolean
  onSend: (text: string, uploads: string[]) => void
  onStop: () => void
}) {
  const { t } = useI18n()
  const [text, setTextState] = useState(() => typedText.get(sessionId) ?? '')
  const setText = (v: string) => {
    setTextState(v)
    if (v) typedText.set(sessionId, v)
    else typedText.delete(sessionId)
  }
  const files = useSyncExternalStore(
    subscribeFiles,
    useCallback(() => waitingFiles.get(sessionId) ?? noFiles, [sessionId]),
  )
  const setFiles = (change: (all: Attachment[]) => Attachment[]) => changeFiles(sessionId, change)
  const [dragging, setDragging] = useState(false)
  const [tooMany, setTooMany] = useState(false)
  const box = useRef<HTMLTextAreaElement>(null)
  const input = useRef<HTMLInputElement>(null)
  const uploading = files.some((f) => f.state === 'uploading')
  const ready = files.filter((f) => f.state === 'done' && f.id).map((f) => f.id as string)
  const refused = files.filter((f) => f.error)

  // Text that is there when the box opens.
  useLayoutEffect(() => grow(box.current), [])

  const add = (list: FileList | File[]) => {
    const room = maxFiles - files.filter((f) => f.state !== 'error').length
    setTooMany(list.length > room)
    for (const file of Array.from(list).slice(0, Math.max(room, 0))) {
      const key = `${file.name}-${file.size}-${Math.random().toString(36).slice(2, 8)}`
      setFiles((all) => [...all, { key, name: file.name, state: 'uploading' }])
      const form = new FormData()
      form.append('files', file)
      uploadForm<{ uploads: AgentUpload[] }>(`/api/agent/sessions/${encodeURIComponent(sessionId)}/uploads`, form, () => undefined)
        .then((r) => setFiles((all) => all.map((f) => (f.key === key ? { ...f, state: 'done', id: r.uploads[0]?.id } : f))))
        .catch((e: unknown) => setFiles((all) => all.map((f) => (f.key === key ? { ...f, state: 'error', error: /\.hei[cf]$/i.test(file.name) ? t('agent.heic') : errorMessage(t, e) } : f))))
    }
  }
  const send = () => {
    const v = text.trim()
    if ((!v && ready.length === 0) || busy || disabled || uploading) return
    onSend(v, ready)
    setText('')
    setFiles(() => [])
    setTooMany(false)
    if (box.current) box.current.style.height = ''
  }
  return (
    <form
      className={cn('bg-background grid gap-2 border-t p-3 pb-[max(0.75rem,env(safe-area-inset-bottom))]', dragging && 'outline-primary outline-2 -outline-offset-2 outline-dashed')}
      onSubmit={(e) => {
        e.preventDefault()
        send()
      }}
      onDragOver={(e) => {
        if (!e.dataTransfer.types.includes('Files')) return
        e.preventDefault()
        setDragging(true)
      }}
      onDragLeave={() => setDragging(false)}
      onDrop={(e) => {
        if (!e.dataTransfer.files.length) return
        e.preventDefault()
        setDragging(false)
        add(e.dataTransfer.files)
      }}
    >
      {files.length > 0 && (
        <ul className="flex flex-wrap gap-2" aria-label={t('agent.attachments')}>
          {files.map((f) => (
            <li key={f.key} className="bg-muted flex max-w-full min-w-0 items-center gap-1.5 py-1 ps-2 pe-1 text-xs">
              <StatusText kind={f.state === 'error' ? 'bad' : f.state === 'uploading' ? 'info' : 'ok'}>
                <span className="max-w-40 truncate">{f.name}</span>
              </StatusText>
              <button type="button" className="text-muted-foreground hover:text-foreground p-1" aria-label={t('agent.removeFile', { name: f.name })} onClick={() => {
                setFiles((all) => all.filter((x) => x.key !== f.key))
                setTooMany(false)
              }}>
                <X className="size-3.5" />
              </button>
            </li>
          ))}
        </ul>
      )}
      {(refused.length > 0 || tooMany) && (
        <div role="alert" className="grid gap-1 text-sm text-[var(--status-bad-fg)]">
          {[...new Set(refused.map((f) => f.error))].map((reason) => (
            <p key={reason} className="break-words">
              {reason}
            </p>
          ))}
          {tooMany && <p>{t('errors.agent.too_many_files', { max: maxFiles })}</p>}
        </div>
      )}
      <div className="flex items-end gap-2">
        <input
          ref={input}
          type="file"
          multiple
          hidden
          onChange={(e) => {
            if (e.target.files) add(e.target.files)
            e.target.value = ''
          }}
        />
        <Button type="button" variant="ghost" size="icon" disabled={disabled} onClick={() => input.current?.click()} aria-label={t('agent.attach')}>
          <Paperclip />
        </Button>
        <label htmlFor="agent-prompt" className="sr-only">
          {t('agent.prompt')}
        </label>
        <textarea
          ref={box}
          id="agent-prompt"
          rows={1}
          value={text}
          disabled={disabled}
          placeholder={t('agent.promptPlaceholder')}
          onChange={(e) => {
            setText(e.target.value)
            grow(e.target)
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
              e.preventDefault()
              send()
            }
          }}
          className={cn('border-input bg-background max-h-40 min-h-10 flex-1 resize-none border px-3 py-2 text-base sm:text-sm', 'focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-none')}
        />
        {busy ? (
          <Button type="button" variant="outline" size="icon" onClick={onStop} aria-label={t('agent.stop')}>
            <Square />
          </Button>
        ) : (
          <Button type="submit" size="icon" variant={quietSend ? 'outline' : 'default'} disabled={(!text.trim() && ready.length === 0) || uploading || disabled} aria-label={t('agent.send')}>
            <ArrowUp />
          </Button>
        )}
      </div>
    </form>
  )
}
