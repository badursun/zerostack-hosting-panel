import { useState } from 'react'
import { keepPreviousData, useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronRight, Send, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { StackableSheet } from '@/components/sheets'
import { formsApi, keys } from '@/api/hooks'
import type { FormMessage, FormMessageState, Site, SiteForms } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { MessageKey } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { formatDateTime } from '@/lib/format'
import { usePages } from '@/lib/pages'
import { cn } from '@/lib/utils'
import { ConfirmDialog } from '@/ui/confirm'
import { FilterField } from '@/ui/filter-bar'
import { ErrorAlert, Row } from '@/ui/form'
import { Notice } from '@/ui/notice'
import { Pager } from '@/ui/pager'
import { Select } from '@/ui/select'
import { Status } from '@/ui/status'
import { useToast } from '@/ui/toast'

const states = ['sent', 'waiting', 'failed', 'quarantine'] as const
const kind = { waiting: 'info', sending: 'info', sent: 'ok', failed: 'bad', quarantine: 'warn' } as const
const reasons: Record<string, MessageKey> = {
  no_token: 'forms.reason.no_token',
  too_fast: 'forms.reason.too_fast',
  no_browser: 'forms.reason.no_browser',
  links: 'forms.reason.links',
  duplicate: 'forms.reason.duplicate',
  site_limit: 'forms.reason.site_limit',
  turnstile_unavailable: 'forms.reason.turnstile_unavailable',
}
// The server's words for a mail that was handed over without an answer.
const unsure = (m: FormMessage) => m.state === 'failed' && !!m.last_error?.startsWith('outcome unknown')

function MessageStatus({ message: m }: { message: FormMessage }) {
  const { t } = useI18n()
  return unsure(m) ? <Status kind="warn">{t('forms.state.unsure')}</Status> : <Status kind={kind[m.state]}>{t(`forms.state.${m.state}`)}</Status>
}

/** The messages of a site's forms, a page at a time; each opens in its own sheet. */
export function FormMessagesSheet({ site, forms, open, onClose }: { site: Site; forms: SiteForms; open: boolean; onClose: () => void }) {
  const { t, lang } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const [state, setState] = useState<FormMessageState | ''>('')
  const [shown, setShown] = useState<number | null>(null)
  const [clearing, setClearing] = useState(false)
  const query = useInfiniteQuery({
    queryKey: [...keys.formMessages(site.id), state],
    queryFn: ({ pageParam }) => formsApi.messages(site.id, new URLSearchParams([['limit', '25'], ...(state ? [['state', state]] : []), ...(pageParam ? [['before', pageParam]] : [])])),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor || undefined,
    placeholderData: keepPreviousData,
    enabled: open,
    refetchInterval: 5000,
  })
  const pages = usePages(query, state)
  const messages = pages.page?.messages ?? []
  const refresh = () => qc.invalidateQueries({ queryKey: keys.forms(site.id) })
  const close = () => {
    setShown(null)
    onClose()
  }
  return (
    <StackableSheet open={open} onOpenChange={(o) => !o && close()} title={t('forms.messages.title')} size="lg">
      <div data-paged="" className="grid grid-cols-[minmax(0,1fr)] gap-4">
        {forms.counts.trapped_30d > 0 && <Notice>{t('forms.messages.trapped', { count: forms.counts.trapped_30d })}</Notice>}
        <div className="flex flex-wrap items-end justify-between gap-3">
          <FilterField id="form-messages-state" label={t('forms.messages.filter')} className="min-w-52 max-sm:w-full">
            <Select
              id="form-messages-state"
              value={state}
              onChange={(v) => setState(v as FormMessageState | '')}
              options={[{ value: '', label: t('forms.messages.all') }, ...states.map((s) => ({ value: s, label: t(`forms.state.${s}`) }))]}
            />
          </FilterField>
          {state !== '' && messages.length > 0 && (
            <Button variant="outline" size="sm" className="text-destructive" onClick={() => setClearing(true)}>
              <Trash2 aria-hidden="true" />
              {t('forms.messages.deleteAll')}
            </Button>
          )}
        </div>
        {query.isError && <ErrorAlert message={errorMessage(t, query.error)} />}
        {query.isPending && open && (
          <div className="grid gap-3">
            <Skeleton className="h-14 w-full" />
            <Skeleton className="h-14 w-full" />
          </div>
        )}
        {query.isSuccess && messages.length === 0 && <p className="text-muted-foreground border p-6 text-center text-sm">{t(state ? 'forms.messages.noMatches' : 'forms.messages.empty')}</p>}
        {messages.length > 0 && (
          <div className="border">
            <ul aria-label={t('forms.messages.title')} className={cn('divide-y', query.isPlaceholderData && 'opacity-60')}>
              {messages.map((m) => (
                <li key={m.id}>
                  <button
                    type="button"
                    onClick={() => setShown(m.id)}
                    className="hover:bg-accent/60 focus-visible:ring-ring/50 flex w-full items-center gap-3 px-4 py-3 text-start text-sm outline-none focus-visible:ring-[3px]"
                  >
                    <span className="grid min-w-0 flex-1 gap-0.5">
                      <span className="font-medium">{formatDateTime(lang, m.received_at)}</span>
                      {m.page && <span className="text-muted-foreground truncate text-xs">{m.page}</span>}
                    </span>
                    <MessageStatus message={m} />
                    <ChevronRight aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
                  </button>
                </li>
              ))}
            </ul>
            <Pager pages={pages} />
          </div>
        )}
      </div>
      {open && shown !== null && <MessageSheet siteId={site.id} id={shown} onClose={() => setShown(null)} onChanged={refresh} />}
      <ConfirmDialog
        open={open && clearing}
        onOpenChange={setClearing}
        destructive
        title={t('forms.messages.deleteAll')}
        description={<p>{t('forms.messages.deleteAllConfirm')}</p>}
        confirmLabel={t('common.delete')}
        onConfirm={async () => {
          if (!state) return
          const { deleted } = await formsApi.removeAll(site.id, state)
          await refresh()
          toast(t('forms.messages.deleted', { count: deleted }))
        }}
      />
    </StackableSheet>
  )
}

function MessageSheet({ siteId, id, onClose, onChanged }: { siteId: string; id: number; onClose: () => void; onChanged: () => Promise<unknown> }) {
  const { t, lang } = useI18n()
  const toast = useToast()
  const [deleting, setDeleting] = useState(false)
  // Read once: every opening of a message is in the audit log.
  const query = useQuery({ queryKey: ['form-message', siteId, id], queryFn: () => formsApi.message(siteId, id), gcTime: 0, staleTime: Infinity, refetchOnWindowFocus: false })
  const m = query.data
  const send = useMutation({
    mutationFn: () => formsApi.send(siteId, id),
    onSuccess: async () => {
      toast(t('forms.message.queued'))
      await onChanged()
      onClose()
    },
    onError: (err) => toast(errorMessage(t, err), 'error'),
  })
  const reason = m?.reason ? reasons[m.reason] : undefined
  return (
    <StackableSheet
      open
      onOpenChange={(o) => !o && onClose()}
      title={t('forms.message.title')}
      size="md"
      loading={query.isPending}
      busy={send.isPending}
      footer={
        m && (
          <div className="flex w-full flex-wrap justify-between gap-2">
            <Button variant="outline" className="text-destructive" disabled={send.isPending} onClick={() => setDeleting(true)}>
              <Trash2 aria-hidden="true" />
              {t('common.delete')}
            </Button>
            {(m.state === 'failed' || m.state === 'quarantine') && (
              <Button disabled={send.isPending} onClick={() => send.mutate()}>
                <Send aria-hidden="true" />
                {t(m.state === 'failed' ? 'forms.message.sendAgain' : 'forms.message.send')}
              </Button>
            )}
          </div>
        )
      }
    >
      {query.isError && <ErrorAlert message={errorMessage(t, query.error)} />}
      {m && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
          <div className="grid gap-2.5">
            <div>
              <MessageStatus message={m} />
            </div>
            <Row label={t('forms.message.received')}>{formatDateTime(lang, m.received_at)}</Row>
            {m.page && <Row label={t('forms.message.page')}>{m.page}</Row>}
            {!!m.sent_at && <Row label={t('forms.message.sentAt')}>{formatDateTime(lang, m.sent_at)}</Row>}
            {m.state === 'waiting' && m.attempts > 0 && !!m.next_at && <Row label={t('forms.message.next')}>{formatDateTime(lang, m.next_at)}</Row>}
          </div>
          {reason && m.state === 'quarantine' && <Notice kind="warn">{t(reason)}</Notice>}
          {m.last_error && (
            <Notice kind={m.state === 'failed' && !unsure(m) ? 'bad' : 'warn'}>
              {unsure(m) ? t('forms.message.unsure') : t(m.state === 'sent' ? 'forms.message.refused' : 'forms.message.error', { error: m.last_error })}
            </Notice>
          )}
          {m.fields.length === 0 ? (
            <p className="text-muted-foreground text-sm">{t('forms.message.wiped')}</p>
          ) : (
            <dl className="divide-y border">
              {m.fields.map((f, i) => (
                <div key={i} className="grid gap-1 px-4 py-3 text-sm">
                  <dt className="text-muted-foreground text-xs [overflow-wrap:anywhere]">{f.name}</dt>
                  {/* Plain text: an address in a message is not a link to click. */}
                  <dd className="whitespace-pre-wrap [overflow-wrap:anywhere]">{f.value || '–'}</dd>
                </div>
              ))}
            </dl>
          )}
          <ConfirmDialog
            open={deleting}
            onOpenChange={setDeleting}
            destructive
            title={t('common.delete')}
            description={<p>{t('forms.message.deleteConfirm')}</p>}
            confirmLabel={t('common.delete')}
            onConfirm={async () => {
              await formsApi.remove(siteId, id)
              toast(t('forms.message.deleted'))
              await onChanged()
              onClose()
            }}
          />
        </div>
      )}
    </StackableSheet>
  )
}
