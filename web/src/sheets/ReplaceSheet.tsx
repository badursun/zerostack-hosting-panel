import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { keys, useSystem } from '@/api/hooks'
import type { Report, Site } from '@/api/types'
import { api, ApiError } from '@/api/client'
import { uploadForm } from '@/api/upload'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { ConfirmDialog } from '@/ui/confirm'
import { ErrorAlert } from '@/ui/form'
import { Progress, ReportView, SourcePicker, type SourceKind, type UploadProgressState, uploadProgressView } from './upload'

export function ReplaceSheet({ site, open, onClose }: { site: Site; open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const system = useSystem()
  const [file, setFile] = useState<File | null>(null)
  const [kind, setKind] = useState<SourceKind>('zip')
  const [url, setUrl] = useState('')
  const [confirming, setConfirming] = useState(false)
  const [progress, setProgress] = useState<UploadProgressState | undefined>(undefined)
  const [error, setError] = useState('')
  const [report, setReport] = useState<Report | null>(null)
  const busy = progress !== undefined
  const progressView = uploadProgressView(t, progress)
  const maxUpload = system.data?.max_upload ?? 0
  const fileTooLarge = kind === 'zip' && file && maxUpload > 0 && file.size > maxUpload
    ? new ApiError(413, 'upload.too_large', { max: maxUpload, size: file.size })
    : null

  async function submit() {
    if (fileTooLarge) {
      setError(errorMessage(t, fileTooLarge))
      return
    }
    if (kind === 'url') {
      setError('')
      setProgress(null)
      try {
        const r = await api<{ report: Report }>('POST', `/api/sites/${site.id}/content/url`, { url: url.trim(), confirm: 'replace-all' })
        setReport(r.report)
        await qc.invalidateQueries({ queryKey: keys.site(site.id) })
        await qc.invalidateQueries({ queryKey: keys.files(site.id) })
      } catch (e) {
        setError(errorMessage(t, e))
      } finally {
        setProgress(undefined)
      }
      return
    }
    if (!file) return
    setError('')
    setProgress(0)
    const form = new FormData()
    form.set('confirm', 'replace-all')
    form.set('file', file)
    try {
      const r = await uploadForm<{ report: Report }>(`/api/sites/${site.id}/content`, form, (f) => setProgress(f < 1 ? f : null), {
        onServerProgress: (p) => setProgress(p.total > 0 ? { done: p.done, total: p.total } : null),
      })
      setReport(r.report)
      await qc.invalidateQueries({ queryKey: keys.site(site.id) })
      await qc.invalidateQueries({ queryKey: keys.files(site.id) })
    } catch (e) {
      setError(errorMessage(t, e))
    } finally {
      setProgress(undefined)
    }
  }
  function close() {
    if (busy) return
    setFile(null)
    setReport(null)
    setError('')
    onClose()
  }
  return (
    <StackableSheet
      open={open}
      onOpenChange={(o) => !o && close()}
      title={t('site.replace')}
      size="md"
      footer={
        report ? (
          <Button onClick={close}>{t('common.done')}</Button>
        ) : (
          <>
            <Button variant="ghost" disabled={busy} onClick={close}>
              {t('common.cancel')}
            </Button>
            <Button variant="destructive" disabled={(kind === 'zip' ? !file : !url.trim()) || !!fileTooLarge || busy} onClick={() => setConfirming(true)}>
              {t('replace.submit')}
            </Button>
          </>
        )
      }
    >
      <div className="grid gap-4">
        {report ? (
          <ReportView report={report} />
        ) : (
          <>
            <p className="text-sm">{t('replace.explain')}</p>
            <SourcePicker id="replace-zip" kind={kind} onKind={setKind} file={file} onFile={setFile} url={url} onUrl={setUrl} disabled={busy} />
            <ConfirmDialog
              open={confirming}
              onOpenChange={setConfirming}
              title={t('site.replace')}
              confirmLabel={t('replace.submit')}
              destructive
              requireText={site.domains.find((d) => d.primary)?.display ?? site.name}
              description={<p>{t('replace.confirm', { file: kind === 'zip' ? (file?.name ?? '') : url.trim() })}</p>}
              onConfirm={async () => void submit()}
            />
            {busy && (
              <Progress
                value={progressView.value}
                detail={progressView.detail}
                label={kind === 'url' ? t('upload.downloading') : typeof progress === 'number' ? t('upload.uploading') : t('upload.publishing')}
              />
            )}
            <ErrorAlert message={fileTooLarge ? errorMessage(t, fileTooLarge) : error} />
          </>
        )}
      </div>
    </StackableSheet>
  )
}
