import { useRef, useState } from 'react'
import { FileArchive } from 'lucide-react'
import type { Report } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import type { MessageKey } from '@/i18n/i18n'
import { formatBytes } from '@/lib/format'
import { cn } from '@/lib/utils'

/** A ZIP picker with drag and drop. */
export function ZipPicker({ file, onFile, id }: { file: File | null; onFile: (f: File | null) => void; id: string }) {
  const { t, lang } = useI18n()
  const input = useRef<HTMLInputElement>(null)
  const [over, setOver] = useState(false)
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
        onFile(e.dataTransfer.files[0] ?? null)
      }}
      className={cn('grid place-items-center gap-2 rounded-lg border border-dashed p-6 text-center text-sm', over && 'border-primary bg-muted/50')}
    >
      <FileArchive aria-hidden="true" className="text-muted-foreground size-6" />
      {file ? (
        <span className="break-all">
          {file.name} · {formatBytes(lang, file.size)}
        </span>
      ) : (
        <span className="text-muted-foreground">{t('upload.drop')}</span>
      )}
      <label htmlFor={id} className="text-primary cursor-pointer underline underline-offset-4">
        {file ? t('upload.change') : t('upload.choose')}
      </label>
      <input
        ref={input}
        id={id}
        type="file"
        accept=".zip,application/zip"
        className="sr-only"
        onChange={(e) => onFile(e.target.files?.[0] ?? null)}
      />
    </div>
  )
}

export function Progress({ value, label }: { value: number | null; label: string }) {
  return (
    <div className="grid gap-1.5">
      <div className="text-muted-foreground text-sm">{label}</div>
      <div className="bg-muted h-1.5 overflow-hidden rounded-full" role="progressbar" aria-label={label} aria-valuenow={value === null ? undefined : Math.round(value * 100)}>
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
              <summary className="cursor-pointer">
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
