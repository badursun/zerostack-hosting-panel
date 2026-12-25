import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'
import { ChevronLeft, MoreHorizontal, Plus, Settings, Sparkles, X } from 'lucide-react'
import { useNavigate } from 'react-router'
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
import { cn } from '@/lib/utils'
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
  useAgentDraft,
  useAgentSessions,
  type AgentSession,
} from './api'
import { scrollToEnd, useStickToEnd } from './use-stick-to-end'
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
  const navigate = useNavigate()
  const sessions = useAgentSessions(open)
  const sites = useSites()
  // Without a provider the agent cannot work: the sheet says so up front instead of offering a
  // session. Asked again each time the sheet opens (and on focus), so a provider added meanwhile
  // shows at once.
  const providers = useAgentProviders(open)
  const { refetch: refetchProviders } = providers
  useEffect(() => {
    if (open) void refetchProviders()
  }, [open, refetchProviders])
  const noProvider = providers.isSuccess && providers.data.length === 0
  const newForm = view.kind === 'new' && !noProvider
  const openSettings = () => {
    onOpenChange(false)
    navigate('/settings/ai')
  }
  const chatId = view.kind === 'chat' ? view.id : null
  const listed = sessions.data?.find((s) => s.id === chatId)
  const opened = useAgentSession(listed ? null : chatId).data?.session
  const session = listed ?? opened
  const models = useAgentModels(session?.provider_id ?? '')
  const siteName = (id: string) => sites.data?.find((x) => x.id === id)?.name ?? id
  const heading =
    newForm ? t('agent.new') : view.kind === 'chat' && session ? sessionTitle(t, session, siteName(session.site_id)) : t('agent.title')
  const modelName = session ? (models.data?.find((m) => m.id === session.model)?.name ?? session.model) : ''
  // Every fact once: an untitled session already names its site in the title.
  const sub = view.kind === 'chat' && session ? [session.title ? siteName(session.site_id) : '', modelName].filter(Boolean).join(' · ') : ''
  // The sheet's own header (ADR-0026): back on the left, the session as the title, site and model
  // under it, rare actions in "…".
  return (
    <StackableSheet open={open} onOpenChange={onOpenChange} title={newForm ? t('agent.new') : t('agent.title')} size="md" keepMounted stackId="agent" layout="custom">
      <div className="flex h-full min-h-0 flex-col">
        <div className="flex min-h-16 shrink-0 items-center gap-1 border-b px-2 py-3 sm:px-4">
          {view.kind !== 'list' && (
            <Button variant="ghost" size="icon" onClick={() => setView({ kind: 'list' })} aria-label={t('agent.backToSessions')}>
              <ChevronLeft />
            </Button>
          )}
          <div className={cn('flex min-w-0 flex-1 flex-col gap-0.5', view.kind === 'list' && 'ps-2')}>
            <h2 className="truncate text-base font-semibold">{heading}</h2>
            {sub && <p className="text-muted-foreground truncate text-xs">{sub}</p>}
          </div>
          {view.kind === 'chat' && session && <SessionMenu key={session.id} session={session} onDeleted={() => setView({ kind: 'list' })} />}
          <Button variant="ghost" size="icon" type="button" onClick={() => onOpenChange(false)}>
            <X size={18} aria-hidden="true" />
            <span className="sr-only">{t('sheet.close')}</span>
          </Button>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 py-5 sm:px-6">
          {view.kind === 'list' && (
            <SessionList active={open} noProvider={noProvider} onOpenSettings={openSettings} onOpen={(id) => setView({ kind: 'chat', id })} onNew={() => setView({ kind: 'new' })} />
          )}
          {view.kind === 'new' &&
            (noProvider ? <NoProvider onOpenSettings={openSettings} /> : <NewSession key={view.siteId ?? ''} siteId={view.siteId} onCreated={(id) => setView({ kind: 'chat', id })} />)}
          {view.kind === 'chat' && <Chat key={view.id} id={view.id} active={open} noProvider={noProvider} onOpenSettings={openSettings} />}
        </div>
      </div>
    </StackableSheet>
  )
}

/** A session's name: its first message, or until then its site and when it was started. */
function sessionTitle(t: ReturnType<typeof useI18n>['t'], s: AgentSession, site: string): string {
  if (s.title) return s.title
  const when = new Intl.DateTimeFormat(t.lang, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }).format(new Date(s.created_at))
  return t('agent.untitledAt', { site, when })
}

/** No AI provider is set up: what is missing and the way to it, in place of a new session. */
export function NoProvider({ onOpenSettings }: { onOpenSettings: () => void }) {
  const { t } = useI18n()
  return (
    <div className="grid gap-3">
      <p className="text-muted-foreground text-sm">{t('agent.noProviders')}</p>
      <Button variant="outline" className="justify-self-start" onClick={onOpenSettings}>
        <Settings />
        {t('agent.openProviders')}
      </Button>
    </div>
  )
}

function SessionList({
  active,
  noProvider,
  onOpenSettings,
  onOpen,
  onNew,
}: {
  active: boolean
  noProvider: boolean
  onOpenSettings: () => void
  onOpen: (id: string) => void
  onNew: () => void
}) {
  const { t } = useI18n()
  const sessions = useAgentSessions(active)
  const sites = useSites()
  const siteName = (id: string) => sites.data?.find((s) => s.id === id)?.name ?? id
  return (
    <div className="grid gap-4">
      {noProvider ? (
        <NoProvider onOpenSettings={onOpenSettings} />
      ) : (
        <Button className="justify-self-start" onClick={onNew}>
          <Plus />
          {t('agent.new')}
        </Button>
      )}
      {!noProvider && sessions.data?.length === 0 && <p className="text-muted-foreground text-sm">{t('agent.empty')}</p>}
      {(sessions.data?.length ?? 0) > 0 && (
      <ul className="divide-y border-y">
        {sessions.data?.map((s) => (
          <li key={s.id}>
            <button type="button" onClick={() => onOpen(s.id)} className="hover:bg-muted/60 grid w-full gap-0.5 px-1 py-3 text-start">
              <span className="truncate text-sm font-medium">{sessionTitle(t, s, siteName(s.site_id))}</span>
              <span className="flex min-w-0 items-center gap-3">
                {s.title && <span className="text-muted-foreground truncate text-xs">{siteName(s.site_id)}</span>}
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
      )}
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
  // A remembered model that the provider no longer lists does not count as chosen.
  const modelKnown = !!model && !!models.data?.some((m) => m.id === model && m.tools)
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
      <ErrorAlert message={error} />
      <Button type="submit" className="justify-self-start" disabled={!site || !known || !modelKnown || busy}>
        <Sparkles />
        {t('agent.start')}
      </Button>
    </form>
  )
}

/** What one does with a session now and then, out of the way of the conversation. */
function SessionMenu({ session, onDeleted }: { session: AgentSession; onDeleted: () => void }) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const [confirm, setConfirm] = useState(false)
  const [changeModel, setChangeModel] = useState(false)
  const running = session.state === 'running' || session.state === 'stopping'
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon" aria-label={t('agent.more')}>
            <MoreHorizontal />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem disabled={running} onSelect={() => setChangeModel(true)}>
            {t('agent.changeModel')}
          </DropdownMenuItem>
          <DropdownMenuItem onSelect={() => setConfirm(true)}>{t('agent.delete')}</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <ModelDialog
        open={changeModel}
        onOpenChange={setChangeModel}
        session={session}
        onChanged={() => {
          void queryClient.invalidateQueries({ queryKey: agentKeys.sessions })
          void queryClient.invalidateQueries({ queryKey: agentKeys.session(session.id) })
        }}
      />
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title={t('agent.deleteTitle')}
        description={t('agent.deleteText')}
        confirmLabel={t('agent.delete')}
        destructive
        onConfirm={async () => {
          await deleteAgentSession(session.id)
          await queryClient.invalidateQueries({ queryKey: agentKeys.sessions })
          onDeleted()
        }}
      />
    </>
  )
}

function Chat({ id, active, noProvider, onOpenSettings }: { id: string; active: boolean; noProvider: boolean; onOpenSettings: () => void }) {
  const { t } = useI18n()
  const session = useAgentSession(id)
  if (session.isPending) return <p className="text-muted-foreground text-sm">{t('sheet.loading')}</p>
  if (session.isError) return <ChatError code="agent.session_not_found" />
  const s = session.data.session
  return <ChatBody session={s} initial={session.data.messages} lastEventId={session.data.last_event_id} active={active} noProvider={noProvider} onOpenSettings={onOpenSettings} />
}

function ChatBody({
  session,
  initial,
  lastEventId,
  active,
  noProvider,
  onOpenSettings,
}: {
  session: AgentSession
  initial: Parameters<typeof useAgentChat>[1]
  lastEventId: number
  active: boolean
  noProvider: boolean
  onOpenSettings: () => void
}) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const sites = useSites()
  const running = session.state === 'running' || session.state === 'stopping'
  const chat = useAgentChat(session.id, initial, running, { lastEventId, active })
  const siteName = sites.data?.find((x) => x.id === session.site_id)?.name ?? session.site_id
  const content = useRef<HTMLDivElement>(null)
  useStickToEnd(content)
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
  // One primary button (ADR-0026): while the draft can be published, Publish is it and Send steps back.
  const draft = useAgentDraft(session.id).data
  const publishable = !chat.busy && draft?.draft?.state === 'open' && (draft.changes?.length ?? 0) > 0
  const error = chat.sendError || chat.meta.error || endCode(chat.meta) || (chat.meta.finishReason ? '' : session.error)
  const send = (text: string, uploads: string[]) => {
    // Your own message brings you back to the end.
    scrollToEnd(content.current?.parentElement)
    void chat.send(text, uploads)
  }
  return (
    <div ref={content} className="-mb-4 flex min-h-full flex-col">
      <div className="flex-1 space-y-5 pb-4" aria-live="polite">
        {chat.messages.length === 0 && !chat.busy && <p className="text-muted-foreground text-sm">{t('agent.emptyChat', { site: siteName })}</p>}
        {chat.messages.map((m) => (
          <MessageView key={m.id} message={m} />
        ))}
        {chat.status === 'reconnecting' && <StatusText kind="info">{t('agent.reconnecting')}</StatusText>}
        {chat.busy && chat.status !== 'reconnecting' && <StatusText kind="info">{t('agent.state.running')}</StatusText>}
        {error && !chat.busy && !(noProvider && error === 'agent.no_provider') && <ChatError code={error} />}
      </div>
      <div className="sticky bottom-0 -mx-4 sm:-mx-6">
        <div className="bg-background px-4 sm:px-6">
          <DraftBar sessionId={session.id} busy={chat.busy} unfinished={unfinished} />
        </div>
        {/* The history and its draft stay; only a new message needs a provider. */}
        {noProvider && !chat.busy ? (
          <div className="bg-background border-t px-4 py-3 sm:px-6">
            <NoProvider onOpenSettings={onOpenSettings} />
          </div>
        ) : (
          <Composer sessionId={session.id} busy={chat.busy} quietSend={publishable} onSend={send} onStop={() => void chat.stop()} />
        )}
      </div>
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

