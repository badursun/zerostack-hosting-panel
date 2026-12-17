import { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { siteApi } from '@/api/hooks'
import type { Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { formatDate } from '@/lib/format'
import { ErrorAlert, Field } from '@/ui/form'
import { useSheetNav } from '@/ui/nav'
import { useToast } from '@/ui/toast'
import { useRefreshSite } from './common'

type Props = { site: Site; open: boolean; onClose: () => void }

export function ExtendSheet({ site, open, onClose }: Props) {
  const { t, lang } = useI18n()
  const toast = useToast()
  const refresh = useRefreshSite(site.id)
  // The server computes the new date (calendar year, 29 Feb → 28 Feb) before anything changes.
  const preview = useQuery({
    queryKey: ['extend', site.id, site.expires_on],
    queryFn: () => siteApi.extend(site.id, true),
    enabled: open,
  })
  const apply = useMutation({
    mutationFn: () => siteApi.extend(site.id, false),
    onSuccess: async (r) => {
      await refresh()
      toast(t('extend.done', { date: formatDate(lang, r.extension.to) }))
      onClose()
    },
  })
  const ext = preview.data?.extension
  return (
    <StackableSheet
      open={open}
      onOpenChange={(o) => !o && onClose()}
      title={t('site.extend')}
      size="sm"
      loading={preview.isPending}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button disabled={!ext || apply.isPending} onClick={() => apply.mutate()}>
            {t('extend.confirm')}
          </Button>
        </>
      }
    >
      {ext && (
        <div className="grid gap-3 text-sm">
          <p>{t('extend.explain', { from: formatDate(lang, ext.from), to: formatDate(lang, ext.to) })}</p>
          <p className="text-muted-foreground">{t('extend.noBilling')}</p>
        </div>
      )}
      <ErrorAlert message={apply.isError ? errorMessage(t, apply.error) : preview.isError ? errorMessage(t, preview.error) : ''} />
    </StackableSheet>
  )
}

export function StateSheet({ site, open, onClose }: Props) {
  const { t } = useI18n()
  const toast = useToast()
  const refresh = useRefreshSite(site.id)
  const next = site.state === 'active' ? 'suspended' : 'active'
  const apply = useMutation({
    mutationFn: () => siteApi.setState(site.id, next),
    onSuccess: async () => {
      await refresh()
      toast(next === 'active' ? t('state.resumed') : t('state.suspended'))
      onClose()
    },
  })
  return (
    <StackableSheet
      open={open}
      onOpenChange={(o) => !o && onClose()}
      title={next === 'active' ? t('site.resume') : t('site.suspend')}
      size="sm"
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button variant={next === 'suspended' ? 'destructive' : 'default'} disabled={apply.isPending} onClick={() => apply.mutate()}>
            {next === 'active' ? t('site.resume') : t('site.suspend')}
          </Button>
        </>
      }
    >
      <div className="grid gap-3 text-sm">
        <p>{next === 'suspended' ? t('state.suspendExplain') : t('state.resumeExplain')}</p>
        <ErrorAlert message={apply.isError ? errorMessage(t, apply.error) : ''} />
      </div>
    </StackableSheet>
  )
}

export function DeleteSheet({ site, open, onClose }: Props) {
  const { t } = useI18n()
  const toast = useToast()
  const { close, open: go } = useSheetNav()
  const refresh = useRefreshSite(site.id)
  const [confirm, setConfirm] = useState('')
  const primary = site.domains.find((d) => d.primary)?.display ?? ''
  const remove = useMutation({
    mutationFn: () => siteApi.remove(site.id, confirm),
    onSuccess: async () => {
      await refresh()
      toast(t('delete.done', { name: site.name }))
      close('site')
    },
  })
  const active = site.state === 'active'
  return (
    <StackableSheet
      open={open}
      onOpenChange={(o) => !o && onClose()}
      title={t('site.delete')}
      size="sm"
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          {active ? (
            <Button onClick={() => go({ panel: 'state' })}>{t('site.suspend')}</Button>
          ) : (
            <Button variant="destructive" disabled={!confirm.trim() || remove.isPending} onClick={() => remove.mutate()}>
              {t('site.delete')}
            </Button>
          )}
        </>
      }
    >
      <div className="grid gap-4 text-sm">
        {active ? (
          <p>{t('delete.suspendFirst')}</p>
        ) : (
          <>
            <p>{t('delete.explain')}</p>
            <Field
              id="delete-confirm"
              label={t('delete.typeName', { name: site.name, domain: primary })}
              autoComplete="off"
              value={confirm}
              onChange={(e) => setConfirm(e.target.value)}
            />
          </>
        )}
        <ErrorAlert message={remove.isError ? errorMessage(t, remove.error) : ''} />
      </div>
    </StackableSheet>
  )
}
