// The site agent's chat stream: the AI SDK UI message stream protocol (v1), read by our own small
// client instead of the `ai` packages (agent-24, 2026-12-24: 37 packages and 27 KB gzip for an SSE
// reader and a part reducer). The wire format and the message shape are the AI SDK's, so moving
// to useChat later stays a swap of this file.

/** One part of a chat message, in the AI SDK UIMessage shape. */
export type ChatPart =
  | { type: 'text'; text: string; state?: 'streaming' | 'done'; id?: string }
  | { type: 'reasoning'; text: string; state?: 'streaming' | 'done'; id?: string }
  | { type: 'step-start' }
  | {
      type: `tool-${string}`
      toolCallId: string
      state: 'input-streaming' | 'input-available' | 'output-available' | 'output-error'
      input?: unknown
      output?: unknown
      errorText?: string
    }
  | { type: `data-${string}`; data: unknown }

export type ChatMessage = { id: string; role: 'user' | 'assistant'; parts: ChatPart[] }

/** A stream part as the server sends it. */
export type StreamPart = { type: string; [key: string]: unknown }

/** What the stream said about the session besides messages. */
export type StreamMeta = { state?: string; reason?: string; finishReason?: string; error?: string }

/** Applies one stream part to the message list (returns a new list) and the session meta. */
export function applyPart(messages: ChatMessage[], meta: StreamMeta, part: StreamPart): { messages: ChatMessage[]; meta: StreamMeta } {
  switch (part.type) {
    case 'start': {
      const id = String(part.messageId ?? `m${messages.length}`)
      // A replayed turn starts again from nothing.
      const rest = messages.filter((m) => m.id !== id)
      return { messages: [...rest, { id, role: 'assistant', parts: [] }], meta: { ...meta, finishReason: undefined, error: undefined } }
    }
    case 'finish':
      return { messages: closeStreaming(messages), meta: { ...meta, finishReason: String(part.finishReason ?? 'stop') } }
    case 'error':
      return { messages, meta: { ...meta, error: String(part.errorText ?? 'agent.failed') } }
    case 'data-zs-note': {
      // Something the panel did (the draft moved onto the live site), as its own line.
      const note = part.data as ChatMessage | undefined
      if (!note?.id || messages.some((m) => m.id === note.id)) return { messages, meta }
      return { messages: [...messages, { ...note, role: 'user' }], meta }
    }
    case 'data-zs-user': {
      // The user's message of a turn, for a device that did not send it. The device that sent it
      // already shows it (as a local message, which the server's one replaces).
      const user = part.data as ChatMessage | undefined
      if (!user?.id || messages.some((m) => m.id === user.id)) return { messages, meta }
      const last = messages.at(-1)
      if (last?.role === 'user' && last.id.startsWith('local-')) return { messages: [...messages.slice(0, -1), { ...user, role: 'user' }], meta }
      return { messages: [...messages, { ...user, role: 'user' }], meta }
    }
    case 'data-zs-state': {
      const data = (part.data ?? {}) as { state?: string; reason?: string }
      return { messages, meta: { ...meta, state: data.state, reason: data.reason || undefined } }
    }
  }
  const last = messages.at(-1)
  if (!last || last.role !== 'assistant') return { messages, meta }
  const parts = [...last.parts]
  const set = (next: ChatPart[]) => ({ messages: [...messages.slice(0, -1), { ...last, parts: next }], meta })
  const find = (pred: (p: ChatPart) => boolean) => parts.findIndex(pred)
  switch (part.type) {
    case 'start-step':
      return set([...parts, { type: 'step-start' }])
    case 'text-start':
    case 'reasoning-start': {
      const type = part.type === 'text-start' ? 'text' : 'reasoning'
      return set([...parts, { type, text: '', state: 'streaming', id: String(part.id) }])
    }
    case 'text-delta':
    case 'reasoning-delta': {
      const type = part.type === 'text-delta' ? 'text' : 'reasoning'
      const at = lastIndex(parts, (p) => p.type === type && 'id' in p && p.id === String(part.id))
      if (at < 0) return set([...parts, { type, text: String(part.delta ?? ''), state: 'streaming', id: String(part.id) }])
      const p = parts[at] as { text: string }
      parts[at] = { ...parts[at], text: p.text + String(part.delta ?? '') } as ChatPart
      return set(parts)
    }
    case 'text-end':
    case 'reasoning-end': {
      const type = part.type === 'text-end' ? 'text' : 'reasoning'
      const at = lastIndex(parts, (p) => p.type === type && 'id' in p && p.id === String(part.id))
      if (at >= 0) parts[at] = { ...parts[at], state: 'done' } as ChatPart
      return set(parts)
    }
    case 'tool-input-start':
      return set([...parts, { type: `tool-${String(part.toolName)}`, toolCallId: String(part.toolCallId), state: 'input-streaming' }])
    case 'tool-input-available': {
      const at = find((p) => 'toolCallId' in p && p.toolCallId === part.toolCallId)
      const tool = { type: `tool-${String(part.toolName)}`, toolCallId: String(part.toolCallId), state: 'input-available', input: part.input } as const
      if (at < 0) return set([...parts, tool])
      parts[at] = { ...parts[at], ...tool } as ChatPart
      return set(parts)
    }
    case 'tool-output-available':
    case 'tool-output-error': {
      const at = find((p) => 'toolCallId' in p && p.toolCallId === part.toolCallId)
      if (at < 0) return { messages, meta }
      parts[at] =
        part.type === 'tool-output-available'
          ? ({ ...parts[at], state: 'output-available', output: part.output } as ChatPart)
          : ({ ...parts[at], state: 'output-error', errorText: String(part.errorText ?? '') } as ChatPart)
      return set(parts)
    }
    case 'finish-step':
      return { messages, meta }
  }
  if (part.type.startsWith('data-')) return set([...parts, { type: part.type as `data-${string}`, data: part.data }])
  return { messages, meta }
}

function lastIndex<T>(list: T[], pred: (v: T) => boolean): number {
  for (let i = list.length - 1; i >= 0; i--) if (pred(list[i] as T)) return i
  return -1
}

function closeStreaming(messages: ChatMessage[]): ChatMessage[] {
  const last = messages.at(-1)
  if (!last || last.role !== 'assistant') return messages
  const parts = last.parts.map((p) => ('state' in p && p.state === 'streaming' ? ({ ...p, state: 'done' } as ChatPart) : p))
  return [...messages.slice(0, -1), { ...last, parts }]
}

/** One SSE event: its id (for Last-Event-ID) and data. A comment line (ping) gives nothing. */
export type SSEEvent = { id?: string; data: string }

/** Splits a stream of text into SSE events. Feed it chunks; it returns the complete events. */
export function sseParser() {
  let buffer = ''
  return (chunk: string): SSEEvent[] => {
    buffer += chunk.replace(/\r\n?/g, '\n')
    const out: SSEEvent[] = []
    let end: number
    while ((end = buffer.indexOf('\n\n')) >= 0) {
      const block = buffer.slice(0, end)
      buffer = buffer.slice(end + 2)
      let id: string | undefined
      const data: string[] = []
      for (const line of block.split('\n')) {
        if (line.startsWith(':')) continue
        const colon = line.indexOf(':')
        const field = colon < 0 ? line : line.slice(0, colon)
        const value = colon < 0 ? '' : line.slice(colon + 1).replace(/^ /, '')
        if (field === 'id') id = value
        else if (field === 'data') data.push(value)
      }
      if (data.length) out.push({ id, data: data.join('\n') })
    }
    return out
  }
}

export type ReadResult = 'done' | 'dropped' | 'aborted'

/**
 * Reads one SSE response to its end. onPart gets every part with its event id. Returns 'done'
 * after `data: [DONE]`, 'dropped' when the connection ended before it, 'aborted' when signal
 * fired.
 */
export async function readStream(res: Response, onPart: (part: StreamPart, id?: string) => void, signal?: AbortSignal): Promise<ReadResult> {
  const body = res.body
  if (!body) return 'dropped'
  const reader = body.getReader()
  const decoder = new TextDecoder()
  const parse = sseParser()
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) return 'dropped'
      for (const event of parse(decoder.decode(value, { stream: true }))) {
        if (event.data === '[DONE]') return 'done'
        let part: StreamPart
        try {
          part = JSON.parse(event.data) as StreamPart
        } catch {
          continue
        }
        onPart(part, event.id)
      }
    }
  } catch {
    return signal?.aborted ? 'aborted' : 'dropped'
  } finally {
    reader.releaseLock()
  }
}
