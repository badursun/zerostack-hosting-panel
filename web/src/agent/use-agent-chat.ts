import { useCallback, useEffect, useRef, useState } from 'react'
import { csrf } from '@/api/client'
import { applyPart, readStream, type ChatMessage, type StreamMeta, type StreamPart } from './stream'

export type ChatStatus = 'ready' | 'submitted' | 'streaming' | 'reconnecting' | 'error'

const retryDelays = [500, 1000, 2000, 4000, 8000]

/**
 * Follows one agent session. The turn runs on the server: closing this view, a dropped connection
 * or a reload never stops it. A dropped stream is resumed from the last event id; a view that
 * opens on a running session replays the turn from its start.
 */
export function useAgentChat(sessionId: string, initial: ChatMessage[], running: boolean, options: { lastEventId?: number; active?: boolean } = {}) {
  const [messages, setMessages] = useState<ChatMessage[]>(initial)
  const [meta, setMeta] = useState<StreamMeta>({})
  const [status, setStatus] = useState<ChatStatus>(running ? 'reconnecting' : 'ready')
  const [sendError, setSendError] = useState<string>('')
  // A running turn is replayed from its start: its text is not among the stored messages yet.
  const lastId = useRef<string>(!running && options.lastEventId !== undefined ? String(options.lastEventId) : '')
  const controller = useRef<AbortController | null>(null)
  const state = useRef({ messages: initial, meta: {} as StreamMeta })

  // A quiet look only makes the chat busy when it finds a turn that is running (its start, or
  // anything before its finish); events of a turn that already ended are added as they are.
  const onPart = useCallback((part: StreamPart, id?: string, quiet = false) => {
    if (id) lastId.current = id
    const next = applyPart(state.current.messages, state.current.meta, part)
    state.current = next
    setMessages(next.messages)
    setMeta(next.meta)
    if (!quiet || part.type === 'start') setStatus('streaming')
    else if (part.type === 'finish') setStatus('ready')
  }, [])

  // Follows the stream until [DONE], resuming after a drop with Last-Event-ID. A quiet look (the
  // idle check for other devices) changes nothing when it fails or finds nothing new.
  const follow = useCallback(
    async (first: Promise<Response> | null, quiet = false) => {
      controller.current?.abort()
      const abort = new AbortController()
      controller.current = abort
      let attempt = 0
      let pending = first
      for (;;) {
        let res: Response
        try {
          res = pending
            ? await pending
            : await fetch(`/api/agent/sessions/${encodeURIComponent(sessionId)}/stream`, {
                credentials: 'same-origin',
                headers: lastId.current ? { 'Last-Event-ID': lastId.current } : {},
                signal: abort.signal,
              })
        } catch {
          if (abort.signal.aborted) return
          res = new Response(null, { status: 599 })
        }
        pending = null
        if (quiet && !res.ok) return
        if (res.status === 204) {
          setStatus('ready')
          return
        }
        if (res.ok) {
          attempt = 0
          const result = await readStream(res, (part, id) => onPart(part, id, quiet), abort.signal)
          if (result === 'done') {
            setStatus('ready')
            return
          }
          if (result === 'aborted') return
        } else if (res.status >= 400 && res.status < 500) {
          const body = (await res.json().catch(() => null)) as { error?: { code?: string } } | null
          setSendError(body?.error?.code ?? 'agent.failed')
          // A message the server refused (busy, empty) is not part of the conversation.
          const last = state.current.messages.at(-1)
          if (last?.id.startsWith('local-')) {
            state.current = { ...state.current, messages: state.current.messages.slice(0, -1) }
            setMessages(state.current.messages)
          }
          setStatus('error')
          return
        }
        if (attempt >= retryDelays.length) {
          setStatus('error')
          return
        }
        setStatus('reconnecting')
        const wait = retryDelays[attempt++]
        await new Promise((resolve) => setTimeout(resolve, wait))
        if (abort.signal.aborted) return
      }
    },
    [onPart, sessionId],
  )

  // A running session: replay its turn, then follow it (once, when the view opens on it).
  const openedRunning = useRef(running)
  useEffect(() => {
    if (openedRunning.current) void follow(null)
    return () => controller.current?.abort()
  }, [follow])

  // An idle chat that is on screen looks for turns started elsewhere (another device) every few
  // seconds; a running one follows its stream anyway.
  const active = options.active ?? true
  useEffect(() => {
    if (!active || status !== 'ready') return
    const timer = setInterval(() => {
      if (document.visibilityState === 'visible') void follow(null, true)
    }, 5000)
    return () => clearInterval(timer)
  }, [active, status, follow])

  // Back from the background (phone screen off): pick up what was missed.
  useEffect(() => {
    const onVisible = () => {
      if (document.visibilityState === 'visible' && (status === 'reconnecting' || status === 'error') && lastId.current) void follow(null)
    }
    document.addEventListener('visibilitychange', onVisible)
    return () => document.removeEventListener('visibilitychange', onVisible)
  }, [follow, status])

  const send = useCallback(
    async (text: string, uploadIds: string[] = []) => {
      setSendError('')
      setStatus('submitted')
      const user: ChatMessage = {
        id: `local-${Date.now()}`,
        role: 'user',
        parts: [...(text ? [{ type: 'text' as const, text }] : []), ...uploadIds.map((id) => ({ type: 'data-zs-upload' as const, data: { id } }))],
      }
      state.current = { ...state.current, messages: [...state.current.messages, user] }
      setMessages(state.current.messages)
      const response = fetch(`/api/agent/sessions/${encodeURIComponent(sessionId)}/messages`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf() },
        body: JSON.stringify({ text, upload_ids: uploadIds }),
      })
      await follow(response)
    },
    [follow, sessionId],
  )

  const stop = useCallback(async () => {
    await fetch(`/api/agent/sessions/${encodeURIComponent(sessionId)}/stop`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'X-CSRF-Token': csrf() },
    }).catch(() => undefined)
  }, [sessionId])

  const busy = status === 'submitted' || status === 'streaming' || status === 'reconnecting'
  return { messages, meta, status, busy, sendError, send, stop }
}
