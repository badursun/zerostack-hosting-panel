import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useAgentChat } from './use-agent-chat'

function sse(events: string[], end: 'close' | 'error' = 'close'): Response {
  const encoder = new TextEncoder()
  let i = 0
  return new Response(
    new ReadableStream<Uint8Array>({
      pull(controller) {
        if (i < events.length) controller.enqueue(encoder.encode(events[i++]))
        else if (end === 'error') controller.error(new Error('reset'))
        else controller.close()
      },
    }),
    { headers: { 'Content-Type': 'text/event-stream' } },
  )
}

const ev = (id: number, part: object) => `id: ${id}\ndata: ${JSON.stringify(part)}\n\n`

afterEach(() => vi.unstubAllGlobals())

describe('useAgentChat', () => {
  it('resumes a dropped stream from the last event id and never resends the message', async () => {
    const calls: { url: string; method: string; lastEventId: string | null }[] = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string, init: RequestInit = {}) => {
        const headers = new Headers(init.headers)
        calls.push({ url, method: init.method ?? 'GET', lastEventId: headers.get('Last-Event-ID') })
        if (calls.length === 1) {
          return sse([ev(7, { type: 'start', messageId: 's-1' }), ev(8, { type: 'text-start', id: 't' }), ev(9, { type: 'text-delta', id: 't', delta: 'Half' })], 'error')
        }
        return sse([ev(10, { type: 'text-delta', id: 't', delta: ' done' }), ev(11, { type: 'text-end', id: 't' }), ev(12, { type: 'finish', finishReason: 'stop' }), 'data: [DONE]\n\n'])
      }),
    )
    const { result } = renderHook(() => useAgentChat('s', [], false))
    await act(async () => {
      await result.current.send('Change the title')
    })
    await waitFor(() => expect(result.current.status).toBe('ready'))
    expect(calls.map((c) => [c.method, c.url, c.lastEventId])).toEqual([
      ['POST', '/api/agent/sessions/s/messages', null],
      ['GET', '/api/agent/sessions/s/stream', '9'],
    ])
    expect(result.current.messages.map((m) => m.role)).toEqual(['user', 'assistant'])
    expect(result.current.messages[1]?.parts[0]).toMatchObject({ type: 'text', text: 'Half done', state: 'done' })
    expect(result.current.meta.finishReason).toBe('stop')
  })

  it('opens on a running session by replaying its turn, and treats 204 as nothing running', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response(null, { status: 204 })),
    )
    const { result } = renderHook(() => useAgentChat('s', [], true))
    expect(result.current.status).toBe('reconnecting')
    await waitFor(() => expect(result.current.status).toBe('ready'))
  })

  it('shows the whole turn when it opens on a running session', async () => {
    const ids: (string | null)[] = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (_url: string, init: RequestInit = {}) => {
        ids.push(new Headers(init.headers).get('Last-Event-ID'))
        return sse([ev(7, { type: 'start', messageId: 's-1' }), ev(8, { type: 'text-start', id: 't' }), ev(9, { type: 'text-delta', id: 't', delta: 'From the start' }), ev(10, { type: 'finish', finishReason: 'stop' }), 'data: [DONE]\n\n'])
      }),
    )
    const { result } = renderHook(() => useAgentChat('s', [], true, { lastEventId: 9 }))
    await waitFor(() => expect(result.current.status).toBe('ready'))
    expect(ids[0]).toBeNull()
    expect(result.current.messages[0]?.parts[0]).toMatchObject({ type: 'text', text: 'From the start' })
  })

  it('takes back a message the server refused', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response(JSON.stringify({ error: { code: 'agent.busy' } }), { status: 409 })),
    )
    const { result } = renderHook(() => useAgentChat('s', [], false))
    await act(async () => {
      await result.current.send('again')
    })
    expect(result.current.status).toBe('error')
    expect(result.current.sendError).toBe('agent.busy')
    expect(result.current.messages).toEqual([])
  })
})
