import { useRef, useState } from 'react'
import { FileArchive } from 'lucide-react'
import type { Report } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import type { MessageKey, Translate } from '@/i18n/i18n'
import { formatBytes } from '@/lib/format'
import { cn } from '@/lib/utils'

/** Browser upload fraction, or the server's ingest count once the upload has finished. */
export type UploadProgressState = number | null | { done: number; total: number }

export function uploadProgressView(t: Translate, phase: UploadProgressState | undefined): { value: number | null; detail?: string } {
  if (typeof phase === 'number') return { value: phase }
  if (phase && phase.total > 0) {
    return { value: Math.min(1, phase.done / phase.total), detail: t('upload.progress', { done: phase.done, total: phase.total }) }
  }
  return { value: null }
}

/** A ZIP picker with drag and drop. */
export function ZipPicker({ file, onFile, onFiles, id }: { file: File | null; onFile: (f: File | null) => void; onFiles?: (files: File[]) => void; id: string }) {
  const { t, lang } = useI18n()
  const input = useRef<HTMLInputElement>(null)
  const [over, setOver] = useState(false)
  // With onFiles, several ZIPs (and the export's site.json files) go there as one batch.
  const pick = (list: FileList | null | undefined) => {
    const all = Array.from(list ?? [])
    if (onFiles && (all.length > 1 || all.some((f) => f.name.toLowerCase().endsWith('.json')))) onFiles(all)
    else onFile(all[0] ?? null)
  }
  return (
    <div
      onDragOver={(e) => {
        e.preventDefault()
        setOver(true)
      }}
      onDragLeave={() => setOver(false)}
      onDrop={(e) => {
        e.preventDefault()
        setOver(false)
        pick(e.dataTransfer.files)
      }}
      className={cn(
        'has-[input:focus-visible]:ring-ring/50 grid place-items-center gap-2 rounded-lg border border-dashed p-6 text-center text-sm has-[input:focus-visible]:ring-[3px]',
        over && 'border-primary bg-muted/50',
      )}
    >
      <FileArchive aria-hidden="true" className="text-muted-foreground size-6" />
      {file ? (
        <span className="break-all">
          {file.name} · {formatBytes(lang, file.size)}
        </span>
      ) : (
        <span className="text-muted-foreground">{t('upload.drop')}</span>
      )}
      <label htmlFor={id} className="text-primary cursor-pointer underline underline-offset-4 pointer-coarse:inline-flex pointer-coarse:min-h-11 pointer-coarse:items-center pointer-coarse:px-2">
        {file ? t('upload.change') : t('upload.choose')}
      </label>
      <input
        ref={input}
        id={id}
        type="file"
        accept={onFiles ? '.zip,application/zip,.json' : '.zip,application/zip'}
        multiple={!!onFiles}
        className="sr-only"
        onChange={(e) => {
          pick(e.target.files)
          if (onFiles) e.target.value = '' // the same files can be picked again after going back
        }}
      />
    </div>
  )
}

export function Progress({ value, label, detail }: { value: number | null; label: string; detail?: string }) {
  return (
    <div className="grid gap-1.5">
      <div className="text-muted-foreground flex items-baseline justify-between gap-3 text-sm">
        <span>{label}</span>
        {detail && <span className="shrink-0 text-xs tabular-nums">{detail}</span>}
      </div>
      <div className="bg-muted h-1.5 overflow-hidden" role="progressbar" aria-label={label} aria-valuenow={value === null ? undefined : Math.round(value * 100)}>
        <ProgressBar value={value} />
      </div>
    </div>
  )
}

function ProgressBar({ value }: { value: number | null }) {
  // Width via CSSOM (CSP forbids style attributes).
  return (
    <div
      ref={(el) => {
        if (el) el.style.width = value === null ? '40%' : `${Math.max(2, value * 100)}%`
      }}
      className={cn('bg-primary h-full transition-[width]', value === null && 'motion-safe:animate-sheet-progress')}
    />
  )
}

const reasonKey: Record<string, MessageKey> = {
  server_side: 'report.reason.server_side',
  sensitive: 'report.reason.sensitive',
  executable: 'report.reason.executable',
  system: 'report.reason.system',
  hidden: 'report.reason.hidden',
  unsupported: 'report.reason.unsupported',
}

/** What a publication did, including what it skipped and why. */
export function ReportView({ report }: { report: Report }) {
  const { t, lang } = useI18n()
  return (
    <div className="grid gap-3 text-sm">
      <p>{t('report.published', { count: report.files, size: formatBytes(lang, report.bytes) })}</p>
      {report.skipped_total > 0 && (
        <div className="grid gap-2">
          <p className="text-muted-foreground">{t('report.skipped', { count: report.skipped_total })}</p>
          {Object.entries(report.skipped).map(([reason, paths]) => (
            <details key={reason} className="rounded-md border px-3 py-2">
              <summary className="cursor-pointer pointer-coarse:flex pointer-coarse:min-h-11 pointer-coarse:items-center">
                {reasonKey[reason] ? t(reasonKey[reason]) : reason} ({paths.length})
              </summary>
              <ul className="text-muted-foreground mt-2 grid gap-0.5 font-mono text-xs break-all">
                {paths.map((p) => (
                  <li key={p}>{p}</li>
                ))}
              </ul>
            </details>
          ))}
        </div>
      )}
    </div>
  )
}

export type SourceKind = 'zip' | 'url' | 'git'

/** ZIP upload, download from a URL or, where `git` is given, a repository (ADR-0011). */
export function SourcePicker({
  kind,
  onKind,
  file,
  onFile,
  onFiles,
  url,
  onUrl,
  id,
  disabled,
  git,
}: {
  kind: SourceKind
  onKind: (k: SourceKind) => void
  file: File | null
  onFile: (f: File | null) => void
  onFiles?: (files: File[]) => void
  url: string
  onUrl: (u: string) => void
  id: string
  disabled?: boolean
  git?: React.ReactNode
}) {
  const { t } = useI18n()
  const kinds: SourceKind[] = git ? ['zip', 'git', 'url'] : ['zip', 'url']
  return (
    <div className="grid gap-3">
      <div
        role="radiogroup"
        aria-label={t('source.kind')}
        className="bg-muted grid w-full auto-cols-fr grid-flow-col rounded-lg p-1 sm:inline-flex sm:w-fit"
        onKeyDown={(e) => {
          if (disabled) return
          const dir = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0
          if (!dir) return
          e.preventDefault()
          const index = kinds.indexOf(kind)
          const next = kinds[(index + dir + kinds.length) % kinds.length]!
          onKind(next)
          e.currentTarget.querySelectorAll<HTMLButtonElement>('[role="radio"]')[kinds.indexOf(next)]?.focus()
        }}
      >
        {kinds.map((k) => (
          <button
            key={k}
            type="button"
            role="radio"
            aria-checked={kind === k}
            tabIndex={kind === k ? 0 : -1}
            disabled={disabled}
            onClick={() => onKind(k)}
            className={cn(
              'focus-visible:ring-ring/50 inline-flex items-center justify-center rounded-md px-3 py-1.5 text-sm outline-none focus-visible:ring-[3px] pointer-coarse:min-h-11',
              kind === k ? 'bg-background text-foreground shadow-sm' : 'text-muted-foreground hover:text-foreground',
            )}
          >
            {t(`source.${k}`)}
          </button>
        ))}
      </div>
      {kind === 'zip' ? (
        <ZipPicker id={id} file={file} onFile={onFile} onFiles={onFiles} />
      ) : kind === 'git' ? (
        git
      ) : (
        <div className="grid gap-1.5">
          <label htmlFor={`${id}-url`} className="sr-only">
            {t('source.url')}
          </label>
          <input
            id={`${id}-url`}
            type="url"
            inputMode="url"
            placeholder={t('source.urlPlaceholder')}
            disabled={disabled}
            value={url}
            onChange={(e) => onUrl(e.target.value)}
            className="border-input bg-background focus-visible:ring-ring/50 h-9 rounded-md border px-3 text-sm outline-none focus-visible:ring-[3px] pointer-coarse:h-11"
          />
          <p className="text-muted-foreground text-xs">{t('source.urlHint')}</p>
        </div>
      )}
    </div>
  )
}
