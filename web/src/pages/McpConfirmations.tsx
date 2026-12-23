import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router'
import { Button } from '@/components/ui/button'
import { api, ApiError } from '@/api/client'
import { useSites } from '@/api/hooks'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import type { MessageKey } from '@/i18n/i18n'
import { formatDateTime } from '@/lib/format'
import { Notice } from '@/ui/notice'
import { useToast } from '@/ui/toast'

/** A call of an MCP token with "confirm before publishing", waiting for the administrator. */
export type McpConfirmation = {
  id: string
  token_id: string
  token_name: string
  tool: string
  site: string
  summary: Record<string, unknown>
  state: 'waiting' | 'running' | 'done' | 'failed' | 'rejected' | 'expired'
  created_at: number
  decided_at: number | null
  result: { error?: { code: string } } | null
}

const key = ['mcp', 'confirmations'] as const

export function useMcpConfirmations() {
  return useQuery({ queryKey: key, queryFn: () => api<{ confirmations: McpConfirmation[] }>('GET', '/api/mcp/confirmations').then((r) => r.confirmations), refetchInterval: 30_000 })
}

/** The tool's arguments in one short line: sizes instead of contents, no site id. */
export function summaryText(summary: Record<string, unknown>): string {
  return Object.entries(summary)
    .filter(([k]) => k !== 'site')
    .map(([k, v]) => {
      if (v && typeof v === 'object' && 'bytes' in v) return `${k}: ${(v as { bytes: number }).bytes} B`
      return `${k}: ${typeof v === 'string' ? v : JSON.stringify(v)}`
    })
    .join(' · ')
}

/** Settings → AI access: the waiting calls, each with Publish and Discard. */
export function McpConfirmations() {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const toast = useToast()
  const list = useMcpConfirmations()
  const sites = useSites()
  const decide = useMutation({
    mutationFn: (v: { id: string; action: 'confirm' | 'reject' }) => api<{ confirmation: McpConfirmation }>('POST', `/api/mcp/confirmations/${v.id}/${v.action}`),
    onSuccess: (r, v) => {
      void qc.invalidateQueries({ queryKey: key })
      const c = r.confirmation
      if (v.action === 'reject') toast(t('mcp.confirm.discarded'))
      else if (c.state === 'failed') toast(errorMessage(t, new ApiError(422, c.result?.error?.code ?? 'internal')), 'error')
      else toast(t('mcp.confirm.published'))
    },
    onError: (e) => toast(errorMessage(t, e), 'error'),
  })
  const waiting = (list.data ?? []).filter((c) => c.state === 'waiting')
  if (waiting.length === 0) return null
  const siteName = (id: string) => sites.data?.find((s) => s.id === id)?.name ?? id
  return (
    <section aria-labelledby="mcp-waiting" className="grid min-w-0 gap-2">
      <h3 id="mcp-waiting" className="text-muted-foreground text-sm font-medium">
        {t('mcp.confirm.title')}
      </h3>
      <ul className="min-w-0 divide-y border-y">
        {waiting.map((c) => (
          <li key={c.id} className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2 py-3 text-sm">
            <span className="grid min-w-0 flex-1 basis-60 gap-0.5">
              <span className="font-medium break-words">
                {t('mcp.confirm.what', { tool: toolLabel(t, c.tool), site: siteName(c.site) })}
              </span>
              <span className="text-muted-foreground text-xs break-all">{summaryText(c.summary)}</span>
              <span className="text-muted-foreground text-xs">{t('mcp.confirm.by', { token: c.token_name, time: formatDateTime(lang, c.created_at) })}</span>
            </span>
            <span className="flex gap-2">
              <Button size="sm" variant="outline" disabled={decide.isPending} onClick={() => decide.mutate({ id: c.id, action: 'confirm' })}>
                {t('mcp.confirm.publish')}
              </Button>
              <Button size="sm" variant="ghost" disabled={decide.isPending} onClick={() => decide.mutate({ id: c.id, action: 'reject' })}>
                {t('mcp.confirm.discard')}
              </Button>
            </span>
          </li>
        ))}
      </ul>
    </section>
  )
}

function toolLabel(t: ReturnType<typeof useI18n>['t'], tool: string): string {
  const k = `audit.action.mcp:${tool}` as MessageKey
  const label = t(k)
  return label === k ? tool : label.replace(/^MCP: /, '')
}

/** On the overview: calls waiting for confirmation. */
export function McpConfirmationsNotice() {
  const { t } = useI18n()
  const waiting = (useMcpConfirmations().data ?? []).filter((c) => c.state === 'waiting').length
  if (waiting === 0) return null
  return (
    <Notice kind="info">
      <p>{t('mcp.confirm.notice', { count: waiting })}</p>
      <Link to="/settings/ai" className="w-fit font-medium underline underline-offset-4">
        {t('mcp.confirm.open')}
      </Link>
    </Notice>
  )
}
