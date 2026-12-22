import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Plus, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { StackableSheet } from '@/components/sheets'
import { keys, siteApi, useRedirects } from '@/api/hooks'
import { putQueryData } from '@/api/cache'
import { ApiError } from '@/api/client'
import type { Redirect, Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { conflictCurrent, keyedChanges } from '@/lib/conflict'
import { useToast } from '@/ui/toast'
import { ConflictNotice } from '@/ui/conflict'
import { ErrorAlert } from '@/ui/form'
import { Select } from '@/ui/select'
import { sameValue } from '@/lib/merge'

export function RedirectsSheet({ site, open, onClose }: { site: Site; open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const redirects = useRedirects(open ? site.id : null)
  return (
    <StackableSheet open={open} onOpenChange={(o) => !o && onClose()} title={t('site.redirects')} size="lg" loading={open && redirects.isPending}>
      {redirects.data && (
        <RedirectForm key={JSON.stringify(redirects.data)} site={site} initial={redirects.data.redirects} version={redirects.data.version} onClose={onClose} />
      )}
    </StackableSheet>
  )
}

function mergeRedirects(base: Redirect[], local: Redirect[], current: Redirect[]): Redirect[] {
  const key = (r: Redirect) => r.from
  const out = current.map((r) => ({ ...r }))
  const baseMap = new Map(base.map((r) => [key(r), r]))
  const localMap = new Map(local.map((r) => [key(r), r]))
  for (const b of base) {
    if (!localMap.has(key(b))) {
      const at = out.findIndex((r) => key(r) === key(b))
      if (at >= 0) out.splice(at, 1)
    }
  }
  for (const l of local) {
    const b = baseMap.get(key(l))
    if (!b || !sameValue(b, l)) {
      const at = out.findIndex((r) => key(r) === key(l))
      if (at >= 0) out[at] = { ...l }
      else out.push({ ...l })
    }
  }
  return out
}

function RedirectForm({ site, initial, version, onClose }: { site: Site; initial: Redirect[]; version: string; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const [base, setBase] = useState<Redirect[]>(initial)
  const [baseVersion, setBaseVersion] = useState(version)
  const [rows, setRows] = useState<Redirect[]>(initial)
  const [conflict, setConflict] = useState<{ current: Redirect[]; version: string; changes: string[] } | null>(null)
  const save = useMutation({
    mutationFn: (v: { rows: Redirect[]; version: string }) => siteApi.putRedirects(site.id, v.rows, v.version),
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: keys.redirects(site.id) })
      toast(t('common.saved'))
      onClose()
    },
  })
  const describe = (baseRows: Redirect[], current: Redirect[]) =>
    keyedChanges(
      t,
      baseRows,
      current,
      (r) => r.from,
      (r) => `${r.from} → ${r.to}`,
      t('site.redirects'),
    )
  const saveNow = (next: Redirect[], nextVersion: string, baseRows: Redirect[]) => {
    setConflict(null)
    save.mutate(
      { rows: next.filter((r) => r.from.trim() || r.to.trim()), version: nextVersion },
      {
        onError: (e) => {
          const cur = conflictCurrent<{ redirects: Redirect[]; version: string }>(e)
          if (cur) {
            const current = cur.redirects ?? []
            setConflict({ current, version: cur.version ?? '', changes: describe(baseRows, current) })
          }
        },
      },
    )
  }
  const reload = () => {
    if (!conflict) return
    putQueryData(qc, keys.redirects(site.id), { redirects: conflict.current, version: conflict.version })
    save.reset()
    setConflict(null)
  }
  const applyMine = () => {
    if (!conflict) return
    const local = rows.filter((r) => r.from.trim() || r.to.trim())
    const current = conflict.current
    const merged = mergeRedirects(base, local, current)
    setRows(merged)
    setBase(current)
    setBaseVersion(conflict.version)
    saveNow(merged, conflict.version, current)
  }
  const badIndex = save.error instanceof ApiError ? Number(save.error.params.index ?? -1) : -1
  const set = (i: number, patch: Partial<Redirect>) => setRows((l) => l.map((r, j) => (j === i ? { ...r, ...patch } : r)))
  return (
    <form
      className="grid gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        saveNow(rows, baseVersion, base)
      }}
    >
      <p className="text-muted-foreground text-sm">{t('redirects.explain')}</p>
      {conflict ? (
        <ConflictNotice changes={conflict.changes} onReload={reload} onApplyMine={applyMine} busy={save.isPending} />
      ) : (
        <ErrorAlert message={save.isError ? `${errorMessage(t, save.error)}${badIndex >= 0 ? ` (${t('redirects.row', { n: badIndex + 1 })})` : ''}` : ''} />
      )}
      <ul className="grid gap-2">
        {rows.map((r, i) => (
          <li key={i} className={`grid grid-cols-[minmax(0,1fr)_auto] gap-2 rounded-md border p-2 sm:grid-cols-[1fr_1fr_6rem_auto] ${i === badIndex ? 'border-destructive' : ''}`}>
            <Input className="col-span-2 sm:col-span-1" aria-label={t('redirects.from')} placeholder={t('redirects.fromExample')} value={r.from} onChange={(e) => set(i, { from: e.target.value })} />
            <Input className="col-span-2 sm:col-span-1" aria-label={t('redirects.to')} placeholder={t('redirects.toExample')} value={r.to} onChange={(e) => set(i, { to: e.target.value })} />
            <Select
              aria-label={t('redirects.code')}
              className="w-full min-w-0"
              value={String(r.code)}
              onChange={(code) => set(i, { code: Number(code) as 301 | 308 })}
              options={[
                { value: '301', label: '301' },
                { value: '308', label: '308' },
              ]}
            />
            <Button type="button" variant="ghost" size="icon" aria-label={t('redirects.remove')} onClick={() => setRows((l) => l.filter((_, j) => j !== i))}>
              <X aria-hidden="true" />
            </Button>
          </li>
        ))}
      </ul>
      {rows.length === 0 && <p className="text-muted-foreground text-sm">{t('redirects.empty')}</p>}
      <div className="flex flex-wrap justify-between gap-2">
        <Button type="button" variant="outline" onClick={() => setRows((l) => [...l, { from: '', to: '', code: 301 }])}>
          <Plus aria-hidden="true" />
          {t('redirects.add')}
        </Button>
        <div className="flex gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button type="submit" disabled={save.isPending}>
            {t('common.save')}
          </Button>
        </div>
      </div>
    </form>
  )
}
