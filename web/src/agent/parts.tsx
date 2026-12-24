// The pieces of the agent chat, in the manner of shadcn-style AI components but written for this
// panel (ADR-0026): a quiet line per tool step, plain message bubbles, one prompt box.
import { useRef, useState } from 'react'
import { ArrowUp, Square } from 'lucide-react'
import { ApiError } from '@/api/client'
import { Button } from '@/components/ui/button'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import type { MessageKey } from '@/i18n/i18n'
import { cn } from '@/lib/utils'
import { Markdown } from '@/ui/markdown'
import { StatusText } from '@/ui/status'
import type { AgentUsage } from './api'
import type { ChatMessage, ChatPart } from './stream'

type ToolPart = Extract<ChatPart, { toolCallId: string }>

const toolWords: Record<string, MessageKey> = {
  list_files: 'agent.tool.list_files',
  search: 'agent.tool.search',
  read_file: 'agent.tool.read_file',
  write_file: 'agent.tool.write_file',
  delete_file: 'agent.tool.delete_file',
  move_file: 'agent.tool.move_file',
  list_uploads: 'agent.tool.list_uploads',
  place_upload: 'agent.tool.place_upload',
  resize_images: 'agent.tool.resize_images',
  list_changes: 'agent.tool.list_changes',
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
  const word = toolWords[name] ? t(toolWords[name]) : name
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
  if (usage.cost !== undefined) {
    const money = new Intl.NumberFormat(t.lang, { style: 'currency', currency: 'USD', maximumFractionDigits: 4 }).format(usage.cost)
    parts.push(usage.cost_source === 'api' ? money : t('agent.usage.estimate', { money }))
  }
  return <p className="text-muted-foreground text-[11px] tabular-nums">{parts.join(' · ')}</p>
}

export function MessageView({ message }: { message: ChatMessage }) {
  if (message.role === 'user') {
    const text = message.parts.map((p) => (p.type === 'text' ? p.text : '')).join('')
    return (
      <div className="flex justify-end">
        <div className="bg-muted max-w-[85%] px-3 py-2 text-sm whitespace-pre-wrap">{text}</div>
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

/** A stream or send error, in words. */
export function ChatError({ code }: { code: string }) {
  const { t } = useI18n()
  return <p className="text-[var(--status-bad-fg)] text-sm">{errorMessage(t, new ApiError(0, code))}</p>
}

/** The prompt box: Enter sends, Shift+Enter breaks the line; Stop while a turn runs. */
export function Composer({ busy, disabled, onSend, onStop }: { busy: boolean; disabled?: boolean; onSend: (text: string) => void; onStop: () => void }) {
  const { t } = useI18n()
  const [text, setText] = useState('')
  const area = useRef<HTMLTextAreaElement>(null)
  const send = () => {
    const v = text.trim()
    if (!v || busy || disabled) return
    onSend(v)
    setText('')
  }
  return (
    <form
      className="bg-background flex items-end gap-2 border-t p-3 pb-[max(0.75rem,env(safe-area-inset-bottom))]"
      onSubmit={(e) => {
        e.preventDefault()
        send()
      }}
    >
      <label htmlFor="agent-prompt" className="sr-only">
        {t('agent.prompt')}
      </label>
      <textarea
        ref={area}
        id="agent-prompt"
        rows={1}
        value={text}
        disabled={disabled}
        placeholder={t('agent.promptPlaceholder')}
        onChange={(e) => setText(e.target.value)}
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
        <Button type="submit" size="icon" disabled={!text.trim() || disabled} aria-label={t('agent.send')}>
          <ArrowUp />
        </Button>
      )}
    </form>
  )
}
