import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'
import { ChevronLeft, MoreHorizontal, Plus, Sparkles } from 'lucide-react'
import { useQueryClient } from '@tanstack/react-query'
import { StackableSheet } from '@/components/sheets'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { ApiError } from '@/api/client'
import { useSites } from '@/api/hooks'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import type { MessageKey } from '@/i18n/i18n'
import { ConfirmDialog } from '@/ui/confirm'
import { ErrorAlert } from '@/ui/form'
import { Select } from '@/ui/select'
import { StatusText } from '@/ui/status'
import {
  agentKeys,
  createAgentSession,
  deleteAgentSession,
  setAgentModel,
  lastChoice,
  rememberChoice,
  useAgentModels,
  useAgentProviders,
  useAgentSession,
  useAgentSessions,
  type AgentSession,
} from './api'
import { DraftBar } from './draft'
import { ChatError, Composer, MessageView } from './parts'
import { useAgentChat } from './use-agent-chat'

type View = { kind: 'list' } | { kind: 'new'; siteId?: string } | { kind: 'chat'; id: string }

type AgentValue = { open: boolean; openAgent: (siteId?: string) => void; close: () => void }

const AgentContext = createContext<AgentValue | null>(null)

/** Opens the agent from anywhere: the shell's button, a site's overview. */
export function useAgent(): AgentValue {
  const v = useContext(AgentContext)
  if (!v) throw new Error('useAgent needs an AgentProvider above it')
  return v
}

/**
 * The agent sheet, mounted once in the app shell and kept mounted when closed, so a running turn
 * keeps streaming into it while the user works elsewhere.
 */
export function AgentProvider({ children }: { children: React.ReactNode }) {
  const [open, setOpen] = useState(false)
  const [view, setView] = useState<View>({ kind: 'list' })
  const openAgent = useCallback((siteId?: string) => {
    if (siteId) setView({ kind: 'new', siteId })
    setOpen(true)
  }, [])
  const close = useCallback(() => setOpen(false), [])
  const value = useMemo(() => ({ open, openAgent, close }), [open, openAgent, close])
  return (
    <AgentContext.Provider value={value}>
      {children}
      <AgentSheet open={open} onOpenChange={setOpen} view={view} setView={setView} />
    </AgentContext.Provider>
  )
}

const stateWords: Record<AgentSession['state'], MessageKey> = {
  idle: 'agent.state.idle',
  running: 'agent.state.running',
  stopping: 'agent.state.stopping',
  interrupted: 'agent.state.interrupted',
  failed: 'agent.state.failed',
}

function stateKind(s: AgentSession['state']) {
  return s === 'running' || s === 'stopping' ? 'info' : s === 'interrupted' || s === 'failed' ? 'warn' : 'muted'
}

function AgentSheet({ open, onOpenChange, view, setView }: { open: boolean; onOpenChange: (o: boolean) => void; view: View; setView: (v: View) => void }) {
  const { t } = useI18n()
  const title = view.kind === 'new' ? t('agent.new') : t('agent.title')
  const actions =
    view.kind !== 'list' ? (
      <>
        <Button variant="ghost" size="sm" onClick={() => setView({ kind: 'list' })}>
          <ChevronLeft />
          {t('agent.sessions')}
        </Button>
        {view.kind === 'chat' && <SessionMenu key={view.id} id={view.id} onDeleted={() => setView({ kind: 'list' })} />}
      </>
    ) : null
  return (
    <StackableSheet open={open} onOpenChange={onOpenChange} title={title} size="md" keepMounted stackId="agent" actions={actions}>
      {view.kind === 'list' && <SessionList active={open} onOpen={(id) => setView({ kind: 'chat', id })} onNew={() => setView({ kind: 'new' })} />}
      {view.kind === 'new' && <NewSession key={view.siteId ?? ''} siteId={view.siteId} onCreated={(id) => setView({ kind: 'chat', id })} />}
      {view.kind === 'chat' && <Chat key={view.id} id={view.id} active={open} />}
    </StackableSheet>
  )
}

function SessionList({ active, onOpen, onNew }: { active: boolean; onOpen: (id: string) => void; onNew: () => void }) {
  const { t } = useI18n()
  const sessions = useAgentSessions(active)
  const sites = useSites()
  const siteName = (id: string) => sites.data?.find((s) => s.id === id)?.name ?? id
  return (
    <div className="grid gap-4">
      <Button className="justify-self-start" onClick={onNew}>
        <Plus />
        {t('agent.new')}
      </Button>
      {sessions.data?.length === 0 && <p className="text-muted-foreground text-sm">{t('agent.empty')}</p>}
      <ul className="divide-y border-y">
        {sessions.data?.map((s) => (
          <li key={s.id}>
            <button type="button" onClick={() => onOpen(s.id)} className="hover:bg-muted/60 grid w-full gap-0.5 px-1 py-3 text-start">
              <span className="truncate text-sm font-medium">{s.title || t('agent.untitled')}</span>
              <span className="flex min-w-0 items-center gap-3">
                <span className="text-muted-foreground truncate text-xs">{siteName(s.site_id)}</span>
                {s.state === 'idle' && (s.draft_changes ?? 0) > 0 ? (
                  <StatusText kind="info">{t('agent.state.draftWaiting', { count: s.draft_changes ?? 0 })}</StatusText>
                ) : (
                  <StatusText kind={stateKind(s.state)}>{t(stateWords[s.state])}</StatusText>
                )}
              </span>
            </button>
          </li>
        ))}
      </ul>
    </div>
  )
}

function NewSession({ siteId, onCreated }: { siteId?: string; onCreated: (id: string) => void }) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const sites = useSites()
  const providers = useAgentProviders(true)
  const last = lastChoice()
  const [site, setSite] = useState(siteId ?? '')
  const [provider, setProvider] = useState(last.provider)
  const [model, setModel] = useState(last.model)
  const models = useAgentModels(provider)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  // A remembered provider that is gone is not offered.
  const known = providers.data?.some((p) => p.id === provider)
  const noProviders = providers.isSuccess && providers.data.length === 0
  const create = async () => {
    setBusy(true)
    setError('')
    try {
      const s = await createAgentSession(site, provider, model)
      rememberChoice(provider, model)
      await queryClient.invalidateQueries({ queryKey: agentKeys.sessions })
      onCreated(s.id)
    } catch (e) {
      setError(errorMessage(t, e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <form
      className="grid gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        void create()
      }}
    >
      <div className="grid gap-1.5">
        <label htmlFor="agent-site" className="text-sm font-medium">
          {t('agent.site')}
        </label>
        <Select id="agent-site" value={site} onChange={setSite} placeholder={t('agent.sitePick')} options={(sites.data ?? []).map((s) => ({ value: s.id, label: s.name }))} />
      </div>
      {noProviders ? (
        <p className="text-muted-foreground text-sm">{t('agent.noProviders')}</p>
      ) : (
        <>
          <div className="grid gap-1.5">
            <label htmlFor="agent-provider" className="text-sm font-medium">
              {t('agent.provider')}
            </label>
            <Select
              id="agent-provider"
              value={known ? provider : ''}
              onChange={(v) => {
                setProvider(v)
                setModel('')
              }}
              placeholder={t('agent.providerPick')}
              options={(providers.data ?? []).map((p) => ({ value: p.id, label: p.name }))}
            />
          </div>
          <div className="grid gap-1.5">
            <label htmlFor="agent-model" className="text-sm font-medium">
              {t('agent.model')}
            </label>
            <Select
              id="agent-model"
              value={models.data?.some((m) => m.id === model) ? model : ''}
              onChange={setModel}
              disabled={!known}
              placeholder={t('agent.modelPick')}
              options={(models.data ?? []).filter((m) => m.tools).map((m) => ({ value: m.id, label: m.name || m.id }))}
            />
          </div>
        </>
      )}
      <ErrorAlert message={error} />
      <Button type="submit" className="justify-self-start" disabled={!site || !known || !model || busy}>
        <Sparkles />
        {t('agent.start')}
      </Button>
    </form>
  )
}

/** What one does with a session now and then, out of the way of the conversation. */
function SessionMenu({ id, onDeleted }: { id: string; onDeleted: () => void }) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const [confirm, setConfirm] = useState(false)
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon" className="size-8" aria-label={t('agent.more')}>
            <MoreHorizontal />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem onSelect={() => setConfirm(true)}>{t('agent.delete')}</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title={t('agent.deleteTitle')}
        description={t('agent.deleteText')}
        confirmLabel={t('agent.delete')}
        destructive
        onConfirm={async () => {
          await deleteAgentSession(id)
          await queryClient.invalidateQueries({ queryKey: agentKeys.sessions })
          onDeleted()
        }}
      />
    </>
  )
}

function Chat({ id, active }: { id: string; active: boolean }) {
  const { t } = useI18n()
  const session = useAgentSession(id)
  if (session.isPending) return <p className="text-muted-foreground text-sm">{t('sheet.loading')}</p>
  if (session.isError) return <ChatError code="agent.session_not_found" />
  const s = session.data.session
  return <ChatBody session={s} initial={session.data.messages} lastEventId={session.data.last_event_id} active={active} />
}

function ChatBody({
  session: initialSession,
  initial,
  lastEventId,
  active,
}: {
  session: AgentSession
  initial: Parameters<typeof useAgentChat>[1]
  lastEventId: number
  active: boolean
}) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const sites = useSites()
  const [session, setSession] = useState(initialSession)
  const [changeModel, setChangeModel] = useState(false)
  const running = session.state === 'running' || session.state === 'stopping'
  const chat = useAgentChat(session.id, initial, running, { lastEventId, active })
  const siteName = sites.data?.find((x) => x.id === session.site_id)?.name ?? session.site_id
  const end = useRef<HTMLDivElement>(null)
  // Follows the conversation as it grows.
  useEffect(() => {
    if (chat.messages.length > 0) end.current?.scrollIntoView?.({ block: 'end' })
  }, [chat.messages])
  // The session list shows the new state when a turn ends; the draft bar follows the changes.
  useEffect(() => {
    if (chat.status === 'ready') void queryClient.invalidateQueries({ queryKey: agentKeys.sessions })
  }, [chat.status, queryClient])
  const fileEvents = chat.messages.at(-1)?.parts.filter((p) => p.type === 'data-zs-files').length ?? 0
  const turnDone = chat.status === 'ready'
  useEffect(() => {
    if (fileEvents > 0 || turnDone) void queryClient.invalidateQueries({ queryKey: ['agent', 'draft', session.id] })
  }, [fileEvents, turnDone, queryClient, session.id])
  // How the last turn ended: from the stream, or from the session when the chat opened later.
  const unfinished = chat.meta.finishReason ? chat.meta.finishReason !== 'stop' : session.error !== ''
  const error = chat.sendError || chat.meta.error || endCode(chat.meta) || (chat.meta.finishReason ? '' : session.error)
  return (
    <div className="-mb-4 flex min-h-full flex-col">
      {/* Which site this chat changes, and with which model (QA #7). */}
      <p className="text-muted-foreground mb-4 flex min-w-0 flex-wrap items-center gap-x-2 text-xs">
        <span className="text-foreground truncate font-medium">{siteName}</span>
        <span aria-hidden="true">·</span>
        <span className="truncate">{session.model || t('agent.modelPick')}</span>
        <button type="button" className="underline-offset-4 hover:underline disabled:opacity-50" disabled={chat.busy} onClick={() => setChangeModel(true)}>
          {t('agent.changeModel')}
        </button>
      </p>
      <div className="flex-1 space-y-5 pb-4" aria-live="polite">
        {chat.messages.length === 0 && !chat.busy && <p className="text-muted-foreground text-sm">{t('agent.emptyChat', { site: siteName })}</p>}
        {chat.messages.map((m) => (
          <MessageView key={m.id} message={m} />
        ))}
        {chat.status === 'reconnecting' && <StatusText kind="info">{t('agent.reconnecting')}</StatusText>}
        {chat.busy && chat.status !== 'reconnecting' && <StatusText kind="info">{t('agent.state.running')}</StatusText>}
        {error && !chat.busy && <ChatError code={error} />}
        <div ref={end} />
      </div>
      <div className="sticky bottom-0 -mx-4 sm:-mx-6">
        <div className="bg-background px-4 sm:px-6">
          <DraftBar sessionId={session.id} busy={chat.busy} unfinished={unfinished} />
        </div>
        <Composer sessionId={session.id} busy={chat.busy} onSend={(text, uploads) => void chat.send(text, uploads)} onStop={() => void chat.stop()} />
      </div>
      <ModelDialog open={changeModel} onOpenChange={setChangeModel} session={session} onChanged={setSession} />
    </div>
  )
}
/** The code to show for how the last turn ended, when it did not end normally. */
function endCode(meta: { finishReason?: string; reason?: string }): string {
  if (!meta.finishReason || meta.finishReason === 'stop') return ''
  if (meta.reason === 'stopped') return 'agent.stopped'
  if (meta.reason?.startsWith('agent.')) return meta.reason
  return meta.finishReason === 'interrupted' ? 'agent.interrupted_restart' : ''
}

/** Another provider or model for the session's next turns (QA #15). */
function ModelDialog({ open, onOpenChange, session, onChanged }: { open: boolean; onOpenChange: (o: boolean) => void; session: AgentSession; onChanged: (s: AgentSession) => void }) {
  const { t } = useI18n()
  const providers = useAgentProviders(open)
  const [provider, setProvider] = useState(session.provider_id)
  const [model, setModel] = useState(session.model)
  const models = useAgentModels(open ? provider : '')
  const known = providers.data?.some((p) => p.id === provider)
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('agent.changeModel')}
      description={t('agent.changeModelText')}
      confirmLabel={t('agent.changeModelConfirm')}
      onConfirm={async () => {
        if (!known || !model) throw new ApiError(422, 'request.invalid_form')
        const s = await setAgentModel(session.id, provider, model)
        rememberChoice(provider, model)
        onChanged(s)
      }}
    >
      <div className="grid gap-3">
        <div className="grid gap-1.5">
          <label htmlFor="agent-change-provider" className="text-sm font-medium">
            {t('agent.provider')}
          </label>
          <Select
            id="agent-change-provider"
            value={known ? provider : ''}
            onChange={(v) => {
              setProvider(v)
              setModel('')
            }}
            placeholder={t('agent.providerPick')}
            options={(providers.data ?? []).map((p) => ({ value: p.id, label: p.name }))}
          />
        </div>
        <div className="grid gap-1.5">
          <label htmlFor="agent-change-model" className="text-sm font-medium">
            {t('agent.model')}
          </label>
          <Select
            id="agent-change-model"
            value={models.data?.some((m) => m.id === model) ? model : ''}
            onChange={setModel}
            disabled={!known}
            placeholder={t('agent.modelPick')}
            options={(models.data ?? []).filter((m) => m.tools).map((m) => ({ value: m.id, label: m.name || m.id }))}
          />
        </div>
      </div>
    </ConfirmDialog>
  )
}

