import { describe, expect, it } from 'vitest'
import { applyPart, readStream, sseParser, type ChatMessage, type StreamMeta, type StreamPart } from './stream'

function run(parts: StreamPart[], start: ChatMessage[] = []) {
  let state: { messages: ChatMessage[]; meta: StreamMeta } = { messages: start, meta: {} }
  for (const p of parts) state = applyPart(state.messages, state.meta, p)
  return state
}

const turn: StreamPart[] = [
  { type: 'start', messageId: 's1-1' },
  { type: 'data-zs-state', data: { state: 'running' } },
  { type: 'start-step' },
  { type: 'text-start', id: 't1' },
  { type: 'text-delta', id: 't1', delta: 'Looking ' },
  { type: 'text-delta', id: 't1', delta: 'now.' },
  { type: 'text-end', id: 't1' },
  { type: 'tool-input-start', toolCallId: 'c1', toolName: 'read_file' },
  { type: 'tool-input-available', toolCallId: 'c1', toolName: 'read_file', input: { path: 'index.html' } },
  { type: 'data-zs-usage', data: { input: 10, output: 2 } },
  { type: 'tool-output-available', toolCallId: 'c1', output: '<h1>Hi</h1>' },
  { type: 'finish-step' },
  { type: 'start-step' },
  { type: 'tool-input-start', toolCallId: 'c2', toolName: 'write_file' },
  { type: 'tool-input-available', toolCallId: 'c2', toolName: 'write_file', input: { path: 'x' } },
  { type: 'tool-output-error', toolCallId: 'c2', errorText: 'access.denied' },
  { type: 'finish-step' },
  { type: 'data-zs-state', data: { state: 'idle', reason: '' } },
  { type: 'finish', finishReason: 'stop' },
]

describe('applyPart', () => {
  it('builds one assistant message per turn in the AI SDK shape', () => {
    const { messages, meta } = run(turn, [{ id: 'u1', role: 'user', parts: [{ type: 'text', text: 'Hi' }] }])
    expect(messages).toHaveLength(2)
    expect(messages[1]).toEqual({
      id: 's1-1',
      role: 'assistant',
      parts: [
        { type: 'step-start' },
        { type: 'text', text: 'Looking now.', state: 'done', id: 't1' },
        { type: 'tool-read_file', toolCallId: 'c1', state: 'output-available', input: { path: 'index.html' }, output: '<h1>Hi</h1>' },
        { type: 'data-zs-usage', data: { input: 10, output: 2 } },
        { type: 'step-start' },
        { type: 'tool-write_file', toolCallId: 'c2', state: 'output-error', input: { path: 'x' }, errorText: 'access.denied' },
      ],
    })
    expect(meta).toEqual({ state: 'idle', reason: undefined, finishReason: 'stop', error: undefined })
  })

  it('replays a turn from its start without doubling it', () => {
    const once = run(turn.slice(0, 6))
    const again = run(turn, once.messages)
    expect(again.messages).toHaveLength(1)
    expect(again.messages[0]?.parts[1]).toMatchObject({ text: 'Looking now.' })
  })

  it('closes streaming parts at finish and keeps errors', () => {
    const { messages, meta } = run([
      { type: 'start', messageId: 'a' },
      { type: 'text-start', id: 't' },
      { type: 'text-delta', id: 't', delta: 'half' },
      { type: 'error', errorText: 'agent.key_refused' },
      { type: 'finish', finishReason: 'error' },
    ])
    expect(messages[0]?.parts[0]).toMatchObject({ text: 'half', state: 'done' })
    expect(meta).toMatchObject({ error: 'agent.key_refused', finishReason: 'error' })
  })
})

describe('data-zs-user', () => {
  it('adds the user message of a turn started elsewhere, and replaces the local copy here', () => {
    const user = { id: 's-u3', role: 'user', parts: [{ type: 'text', text: 'Hi' }] }
    expect(run([{ type: 'data-zs-user', data: user }]).messages).toEqual([user])
    const local: ChatMessage = { id: 'local-1', role: 'user', parts: [{ type: 'text', text: 'Hi' }] }
    expect(run([{ type: 'data-zs-user', data: user }], [local]).messages).toEqual([user])
    expect(run([{ type: 'data-zs-user', data: user }], [user as ChatMessage]).messages).toHaveLength(1)
  })
})

describe('data-zs-note', () => {
  it('adds what the panel did as its own message, once', () => {
    const note = { id: 's-u7', role: 'user', parts: [{ type: 'data-zs-note', data: { kind: 'draft_updated', files: ['/a.html'] } }] }
    const once = run([{ type: 'data-zs-note', data: note }])
    expect(once.messages).toEqual([note])
    expect(run([{ type: 'data-zs-note', data: note }], once.messages).messages).toHaveLength(1)
  })
})

describe('sseParser', () => {
  it('reads ids and data across chunk borders and skips pings', () => {
    const parse = sseParser()
    expect(parse('id: 4\ndata: {"type":"st')).toEqual([])
    expect(parse('art"}\n\n: ping\n\nid: 5\r\ndata: [DONE]\r\n\r\n')).toEqual([
      { id: '4', data: '{"type":"start"}' },
      { id: '5', data: '[DONE]' },
    ])
  })
})

function body(chunks: string[], end: 'close' | 'error' = 'close'): Response {
  const encoder = new TextEncoder()
  let i = 0
  const stream = new ReadableStream<Uint8Array>({
    pull(controller) {
      if (i < chunks.length) controller.enqueue(encoder.encode(chunks[i++]))
      else if (end === 'error') controller.error(new Error('reset'))
      else controller.close()
    },
  })
  return new Response(stream)
}

describe('readStream', () => {
  it('ends at [DONE] and hands over every part with its id', async () => {
    const got: [string, string | undefined][] = []
    const result = await readStream(body(['id: 1\ndata: {"type":"start"}\n\n', 'id: 2\ndata: {"type":"finish"}\n\ndata: [DONE]\n\n']), (p, id) => got.push([p.type, id]))
    expect(result).toBe('done')
    expect(got).toEqual([
      ['start', '1'],
      ['finish', '2'],
    ])
  })

  it('reports a connection that ends early as dropped, so the caller resumes', async () => {
    expect(await readStream(body(['id: 1\ndata: {"type":"start"}\n\n']), () => undefined)).toBe('dropped')
    expect(await readStream(body(['id: 1\ndata: {"type":"start"}\n\n'], 'error'), () => undefined)).toBe('dropped')
  })
})
