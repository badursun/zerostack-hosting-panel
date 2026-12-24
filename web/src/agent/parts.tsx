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
  const kind = part.state === 'output-error' ? 'bad' : part.state === 'output-available' ? 'ok' : 'info'
  return (
    <div className="text-muted-foreground flex min-w-0 items-center gap-2 text-xs" data-tool={name}>
      <StatusText kind={kind}>{word}</StatusText>
      {path && <span className="min-w-0 truncate font-mono">{path}</span>}
      {part.state === 'output-error' && part.errorText && <span className="sr-only">{part.errorText}</span>}
    </div>
  )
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

/** Tokens are real figures; money only with where it came from, an estimate said as such. */
export function UsageLine({ usage }: { usage: AgentUsage }) {
  const { t } = useI18n()
  const n = (v: number) => new Intl.NumberFormat(t.lang).format(v)
  const parts = [t('agent.usage.tokens', { input: n(usage.input), output: n(usage.output) })]
  if (usage.cache_read) parts.push(t('agent.usage.cache', { tokens: n(usage.cache_read) }))
  if (usage.cache_write) parts.push(t('agent.usage.cacheWrite', { tokens: n(usage.cache_write) }))
  if (usage.cost !== undefined) {
    // Most turns cost a fraction of a cent: say so instead of a rounded $0.00.
    const small = usage.cost > 0 && usage.cost < 0.01
    const money = new Intl.NumberFormat(t.lang, { style: 'currency', currency: 'USD' }).format(small ? 0.01 : usage.cost)
    if (usage.cost_source === 'api') parts.push(small ? t('agent.usage.less', { money }) : money)
    else parts.push(t(small ? 'agent.usage.lessEstimate' : 'agent.usage.estimate', { money }))
  }
  return <p className="text-muted-foreground text-[11px] tabular-nums">{parts.join(' · ')}</p>
}

export function MessageView({ message }: { message: ChatMessage }) {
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
export function Composer({ sessionId, busy, disabled, onSend, onStop }: { sessionId: string; busy: boolean; disabled?: boolean; onSend: (text: string, uploads: string[]) => void; onStop: () => void }) {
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
              {refused.filter((f) => f.error === reason).map((f) => f.name).join(', ')}: {reason}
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
          <Button type="submit" size="icon" disabled={(!text.trim() && ready.length === 0) || uploading || disabled} aria-label={t('agent.send')}>
            <ArrowUp />
          </Button>
        )}
      </div>
    </form>
  )
}
