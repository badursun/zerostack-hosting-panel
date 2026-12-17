import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { keys } from '@/api/hooks'
import type { Report, Site } from '@/api/types'
import { uploadForm } from '@/api/upload'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { ConfirmDialog } from '@/ui/confirm'
import { ErrorAlert } from '@/ui/form'
import { Progress, ReportView, ZipPicker } from './upload'

export function ReplaceSheet({ site, open, onClose }: { site: Site; open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const [file, setFile] = useState<File | null>(null)
  const [confirming, setConfirming] = useState(false)
  const [progress, setProgress] = useState<number | null | undefined>(undefined)
  const [error, setError] = useState('')
  const [report, setReport] = useState<Report | null>(null)
  const busy = progress !== undefined

  async function submit() {
    if (!file) return
    setError('')
    setProgress(0)
    const form = new FormData()
    form.set('confirm', 'replace-all')
    form.set('file', file)
    try {
      const r = await uploadForm<{ report: Report }>(`/api/sites/${site.id}/content`, form, (f) => setProgress(f < 1 ? f : null))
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
            <Button variant="destructive" disabled={!file || busy} onClick={() => setConfirming(true)}>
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
            <ZipPicker id="replace-zip" file={file} onFile={setFile} />
            <ConfirmDialog
              open={confirming}
              onOpenChange={setConfirming}
              title={t('site.replace')}
              confirmLabel={t('replace.submit')}
              destructive
              requireText={site.domains.find((d) => d.primary)?.display ?? site.name}
              description={<p>{t('replace.confirm', { file: file?.name ?? '' })}</p>}
              onConfirm={async () => void submit()}
            />
            {busy && <Progress value={progress ?? null} label={progress === null ? t('upload.publishing') : t('upload.uploading')} />}
            <ErrorAlert message={error} />
          </>
        )}
      </div>
    </StackableSheet>
  )
}
