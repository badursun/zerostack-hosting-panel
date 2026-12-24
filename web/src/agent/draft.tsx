// The draft bar under a session: what the agent changed, a read-only look at a file, the preview
// and one Publish. The agent never publishes; this is the only way its work goes live.
import { useState } from 'react'
import { ExternalLink, MoreHorizontal } from 'lucide-react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ApiError } from '@/api/client'
import { StackableSheet } from '@/components/sheets'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import type { MessageKey } from '@/i18n/i18n'
import { formatBytes } from '@/lib/format'
import { openPreviewTab } from '@/lib/preview-tab'
import { ConfirmDialog } from '@/ui/confirm'
import { useToast } from '@/ui/toast'
import { agentDraftFile, discardAgentDraft, previewAgentDraft, publishAgentDraft, updateAgentDraft, useAgentDraft, type AgentDraftChange } from './api'

const kindWords: Record<AgentDraftChange['kind'], MessageKey> = {
  created: 'agent.draft.created',
  changed: 'agent.draft.changed',
  deleted: 'agent.draft.deleted',
}

/**
 * While a turn runs only a quiet "working" line shows; Preview and Publish come when the turn has
 * ended. A turn that was cut off (stopped, interrupted, an error or a limit) still shows the bar,
 * with a note that the work may be unfinished.
 */
export function DraftBar({ sessionId, busy, unfinished }: { sessionId: string; busy: boolean; unfinished: boolean }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const draft = useAgentDraft(sessionId)
  const [showList, setShowList] = useState(false)
  const [file, setFile] = useState<string | null>(null)
  const [publishing, setPublishing] = useState(false)
  const [confirmDiscard, setConfirmDiscard] = useState(false)
  const [error, setError] = useState('')
  const [liveChanged, setLiveChanged] = useState(false)
  const [updating, setUpdating] = useState(false)
  const [conflicts, setConflicts] = useState<string[]>([])
  const refresh = () => queryClient.invalidateQueries({ queryKey: ['agent', 'draft', sessionId] })

  const d = draft.data?.draft
  if (!d) return null
  if (d.state === 'expired') return <p className="text-muted-foreground border-t py-3 text-sm">{t('agent.draft.expired')}</p>
  if (d.state === 'published') return <p className="text-muted-foreground border-t py-3 text-sm">{t('agent.draft.published', { n: d.published_generation ?? 0 })}</p>
  const changes = draft.data?.changes ?? []
  if (d.state !== 'open' || changes.length === 0) return null
  // A file the agent changed again is no longer the live version.
  const open = conflicts.filter((c) => !changes.some((ch) => ch.path === c))
  if (busy) return <p className="text-muted-foreground border-t py-3 text-sm" role="status">{t('agent.draft.working')}</p>

  async function preview() {
    try {
      await openPreviewTab(async () => (await previewAgentDraft(sessionId)).url, t('preview.preparing'))
    } catch (e) {
      toast(errorMessage(t, e), 'error')
    }
  }
  async function publish() {
    setPublishing(true)
    setError('')
    setLiveChanged(false)
    try {
      const rel = await publishAgentDraft(sessionId)
      setConflicts([])
      toast(t('agent.draft.published', { n: rel.generation }))
      await refresh()
    } catch (e) {
      const changed = e instanceof ApiError && e.code === 'draft.live_changed'
      setLiveChanged(changed)
      setError(changed ? t('agent.draft.liveChanged') : errorMessage(t, e))
    } finally {
      setPublishing(false)
    }
  }

  async function updateFromLive() {
    setUpdating(true)
    try {
      const up = await updateAgentDraft(sessionId)
      setError('')
      setLiveChanged(false)
      setConflicts(up.conflicts)
      if (up.conflicts.length === 0) toast(t('agent.draft.updated'))
      await refresh()
    } catch (e) {
      setError(errorMessage(t, e))
    } finally {
      setUpdating(false)
    }
  }

  return (
    <section className="grid gap-2 border-t py-3" aria-label={t('agent.draft.title')}>
      <div className="flex flex-wrap items-center gap-2">
        <button type="button" className="text-sm font-medium underline-offset-4 hover:underline" aria-expanded={showList} onClick={() => setShowList((v) => !v)}>
          {t('agent.draft.changes', { count: changes.length })}
        </button>
        {/* On a phone the buttons take the full width under the count, Preview and Publish side by side. */}
        <div className="flex items-center gap-2 max-sm:w-full sm:ms-auto">
          <Button variant="outline" size="sm" className="max-sm:flex-1" onClick={() => void preview()}>
            <ExternalLink />
            {t('agent.draft.preview')}
          </Button>
          <Button size="sm" className="max-sm:flex-1" disabled={busy || publishing} aria-busy={publishing || undefined} onClick={() => void publish()}>
            {t('agent.draft.publish')}
          </Button>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="icon" className="size-8" aria-label={t('agent.draft.more')} disabled={busy}>
                <MoreHorizontal />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem onSelect={() => setConfirmDiscard(true)}>{t('agent.draft.discard')}</DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </div>
      {unfinished && <p className="text-[var(--status-warn-fg)] text-sm">{t('agent.draft.unfinished')}</p>}
      {error && <p className="text-[var(--status-bad-fg)] text-sm">{error}</p>}
      {liveChanged && (
        <Button variant="outline" size="sm" className="w-fit" disabled={updating} aria-busy={updating || undefined} onClick={() => void updateFromLive()}>
          {t('agent.draft.update')}
        </Button>
      )}
      {open.length > 0 && (
        <div className="grid gap-1 text-sm" role="status">
          <p>{t('agent.draft.conflicts', { count: open.length })}</p>
          <ul className="text-muted-foreground font-mono text-xs">
            {open.map((c) => (
              <li key={c} className="truncate">
                {c}
              </li>
            ))}
          </ul>
        </div>
      )}
      {showList && (
        <ul className="divide-y border-y text-sm">
          {changes.map((c) => (
            <li key={c.path} className="flex min-w-0 items-center gap-3 py-2">
              {c.kind === 'deleted' ? (
                <span className="min-w-0 flex-1 truncate font-mono text-xs line-through">{c.path}</span>
              ) : (
                <button type="button" className="min-w-0 flex-1 truncate text-start font-mono text-xs underline-offset-4 hover:underline" onClick={() => setFile(c.path)}>
                  {c.path}
                </button>
              )}
              <span className="text-muted-foreground shrink-0 text-xs">{t(kindWords[c.kind])}</span>
            </li>
          ))}
        </ul>
      )}
      <FileView sessionId={sessionId} path={file} onClose={() => setFile(null)} />
      <ConfirmDialog
        open={confirmDiscard}
        onOpenChange={setConfirmDiscard}
        title={t('agent.draft.discardTitle')}
        description={t('agent.draft.discardText')}
        confirmLabel={t('agent.draft.discard')}
        destructive
        onConfirm={async () => {
          await discardAgentDraft(sessionId)
          toast(t('agent.draft.discarded'))
          await refresh()
        }}
      />
    </section>
  )
}

/** A read-only look at one file of the draft. */
function FileView({ sessionId, path, onClose }: { sessionId: string; path: string | null; onClose: () => void }) {
  const { t } = useI18n()
  const file = useQuery({
    queryKey: ['agent', 'draft-file', sessionId, path],
    queryFn: () => agentDraftFile(sessionId, path ?? ''),
    enabled: !!path,
    gcTime: 0,
  })
  return (
    <StackableSheet open={!!path} onOpenChange={(o) => !o && onClose()} title={path ?? ''} subtitle={t('agent.draft.readOnly')} size="lg" loading={file.isPending && !!path}>
      {file.isError && <p className="text-[var(--status-bad-fg)] text-sm">{errorMessage(t, file.error)}</p>}
      {file.data?.binary && <p className="text-muted-foreground text-sm">{t('agent.draft.binary', { size: formatBytes(t.lang, file.data.info.size) })}</p>}
      {file.data?.text !== undefined && <pre className="bg-muted overflow-x-auto p-3 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap sm:break-normal sm:whitespace-pre">{file.data.text}</pre>}
    </StackableSheet>
  )
}
