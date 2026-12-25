import { useQuery } from '@tanstack/react-query'
import { api } from '@/api/client'
import type { ChatMessage } from './stream'

export type AgentUsage = { input: number; output: number; cache_read: number; cache_write: number; reasoning: number; cost?: number; cost_source?: string }

export type AgentSession = {
  id: string
  site_id: string
  provider_id: string
  model: string
  title: string
  state: 'idle' | 'running' | 'stopping' | 'interrupted' | 'failed'
  turn: number
  draft_id: string
  usage: AgentUsage
  error: string
  created_at: number
  updated_at: number
  /** Files the waiting draft changes (list only). */
  draft_changes?: number
}

export type AgentProvider = { id: string; kind: string; name: string; state: string }
export type AgentModel = { id: string; name: string; context: number; max_output: number; tools: boolean; images: boolean }

export const agentKeys = {
  sessions: ['agent', 'sessions'] as const,
  session: (id: string) => ['agent', 'session', id] as const,
  providers: ['agent', 'providers'] as const,
  models: (provider: string) => ['agent', 'models', provider] as const,
}

const enc = encodeURIComponent

export function useAgentSessions(enabled: boolean) {
  return useQuery({
    queryKey: agentKeys.sessions,
    queryFn: () => api<{ sessions: AgentSession[] }>('GET', '/api/agent/sessions').then((r) => r.sessions),
    enabled,
    refetchInterval: (q) => (q.state.data?.some((s) => s.state === 'running' || s.state === 'stopping') ? 3000 : 30_000),
  })
}

export function useAgentSession(id: string | null) {
  return useQuery({
    queryKey: agentKeys.session(id ?? ''),
    queryFn: () => api<{ session: AgentSession; messages: ChatMessage[]; last_event_id: number }>('GET', `/api/agent/sessions/${enc(id ?? '')}`),
    enabled: !!id,
    // The chat follows the session over its own stream; this is the picture when it opens.
    staleTime: Infinity,
    gcTime: 0,
  })
}

/** Configured providers (Settings → AI). An empty list until one is added; a failed request is
 * an error, not an empty list, so it never claims that none is set up. */
export function useAgentProviders(enabled: boolean) {
  return useQuery({
    queryKey: agentKeys.providers,
    queryFn: () => api<{ providers: AgentProvider[] | null }>('GET', '/api/agent/providers').then((r) => r.providers ?? []),
    enabled,
  })
}

export function useAgentModels(provider: string) {
  return useQuery({
    queryKey: agentKeys.models(provider),
    // The settings' model list shares this key and keeps the answer as it came ({ models,
    // listed_at }); keeping the same shape here and picking the list per reader means neither
    // screen breaks when the other filled the cache first.
    queryFn: () => api<{ models: AgentModel[] | null; listed_at?: number }>('GET', `/api/agent/providers/${enc(provider)}/models`),
    select: (r) => r.models ?? [],
    enabled: !!provider,
    staleTime: 5 * 60_000,
  })
}

export function createAgentSession(siteId: string, provider: string, model: string) {
  return api<AgentSession>('POST', '/api/agent/sessions', { site_id: siteId, provider_id: provider, model })
}

export function setAgentModel(id: string, provider: string, model: string) {
  return api<AgentSession>('PUT', `/api/agent/sessions/${enc(id)}/model`, { provider_id: provider, model })
}

export function deleteAgentSession(id: string) {
  return api<void>('DELETE', `/api/agent/sessions/${enc(id)}`)
}

const lastKey = 'zerostack.agent.last'

/** The provider and model chosen last on this device; there is no default model. */
export function lastChoice(): { provider: string; model: string } {
  try {
    const v = JSON.parse(localStorage.getItem(lastKey) ?? '{}') as { provider?: string; model?: string }
    return { provider: v.provider ?? '', model: v.model ?? '' }
  } catch {
    return { provider: '', model: '' }
  }
}

export function rememberChoice(provider: string, model: string) {
  try {
    localStorage.setItem(lastKey, JSON.stringify({ provider, model }))
  } catch {
    // private mode: nothing to remember
  }
}

export type AgentDraftChange = { path: string; kind: 'created' | 'changed' | 'deleted'; size: number }
export type AgentDraft = { id: string; state: 'open' | 'published' | 'discarded' | 'expired'; base_generation: number; expires_at: string; published_generation?: number }
export type AgentUpload = { id: string; name: string; size: number; media_type: string }

export function useAgentDraft(id: string) {
  return useQuery({
    queryKey: ['agent', 'draft', id] as const,
    queryFn: () => api<{ draft: AgentDraft | null; changes: AgentDraftChange[] }>('GET', `/api/agent/sessions/${enc(id)}/draft`),
  })
}

export function agentDraftFile(id: string, path: string) {
  return api<{ text?: string; binary?: boolean; info: { size: number; type: string } }>('GET', `/api/agent/sessions/${enc(id)}/draft/file?path=${enc(path)}`)
}

export function previewAgentDraft(id: string) {
  return api<{ url: string }>('POST', `/api/agent/sessions/${enc(id)}/draft/preview`)
}

export function publishAgentDraft(id: string) {
  return api<{ site_id: string; generation: number }>('POST', `/api/agent/sessions/${enc(id)}/draft/publish`)
}

/** Moves the draft onto the current live release; files both changed keep the live version. */
export function updateAgentDraft(id: string) {
  return api<{ base_generation: number; conflicts: string[] }>('POST', `/api/agent/sessions/${enc(id)}/draft/update`)
}

export function discardAgentDraft(id: string) {
  return api<void>('POST', `/api/agent/sessions/${enc(id)}/draft/discard`)
}
