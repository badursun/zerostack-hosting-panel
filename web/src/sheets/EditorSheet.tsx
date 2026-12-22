import { lazy, Suspense, useCallback, useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Download, Save, Search, Undo2, WrapText, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { ApiError } from '@/api/client'
import { putQueryData } from '@/api/cache'
import { keys, siteApi, useFiles, useText } from '@/api/hooks'
import type { FileInfo, Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { clearEditorDraft, getEditorDraft, setEditorDraft } from '@/lib/drafts'
import { formatBytes } from '@/lib/format'
import { ConfirmDialog } from '@/ui/confirm'
import { ErrorAlert } from '@/ui/form'
import { useToast } from '@/ui/toast'
import type { EditorHandle } from './MonacoEditor'

const MonacoEditor = lazy(() => import('./MonacoEditor'))

const WRAP_KEY = 'zerostack.editor.wrap'

export function EditorSheet({ site, path, onClose }: { site: Site; path: string | null; onClose: () => void }) {
  const files = useFiles(path ? site.id : null)
  const info = files.data?.files.find((f) => f.path === path)
  const [guard, setGuard] = useState<{ dirty: boolean; ask: () => void }>({ dirty: false, ask: onClose })
  return (
    <StackableSheet
      open={!!path}
      onOpenChange={(o) => {
        if (!o) (guard.dirty ? guard.ask : onClose)()
      }}
      title={path ?? ''}
      size="xl"
      layout="custom"
      stackId="editor"
      loading={!!path && files.isPending}
    >
      {path && info && (
        <EditorBody key={path} site={site} file={info} onClose={onClose} onGuard={setGuard} />
      )}
    </StackableSheet>
  )
}

function EditorBody({
  site,
  file,
  onClose,
  onGuard,
}: {
  site: Site
  file: FileInfo
  onClose: () => void
  onGuard: (g: { dirty: boolean; ask: () => void }) => void
}) {
  const { t, lang } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const text = useText(site.id, file.editable ? file.path : null)
  // The editor's content is ours once loaded: background refetches never overwrite what is
  // being typed. Server content is adopted on first load and on an explicit reload only;
  // `revision` tells the editor to replace its text.
  const [value, setValue] = useState<string | null>(null)
  const [base, setBase] = useState<string | null>(null)
  const [etag, setEtag] = useState('')
  const [revision, setRevision] = useState(0)
  const [saving, setSaving] = useState(false)
  const [conflict, setConflict] = useState(false)
  const [confirmClose, setConfirmClose] = useState(false)
  const [confirmOverwrite, setConfirmOverwrite] = useState(false)
  const [error, setError] = useState('')
  const [actions, setActions] = useState<EditorHandle | null>(null)
  // Long lines wrap unless switched off; remembered in this browser.
  const [wrap, setWrap] = useState(() => localStorage.getItem(WRAP_KEY) !== 'off')
  function toggleWrap() {
    localStorage.setItem(WRAP_KEY, wrap ? 'off' : 'on')
    setWrap(!wrap)
  }

  // The newest text, updated synchronously on every keystroke: a save pressed right after
  // typing must not send a state value React has not rendered yet.
  const latest = useRef<string | null>(null)
  const baseRef = useRef<string | null>(null)
  const etagRef = useRef('')
  const edit = useCallback(
    (v: string) => {
      latest.current = v
      setValue(v)
      if (!file.editable) return
      if (baseRef.current !== null && v === baseRef.current) clearEditorDraft(site.id, file.path)
      else setEditorDraft(site.id, file.path, { content: v, etag: etagRef.current })
    },
    [file.editable, file.path, site.id],
  )

  const loaded = text.data
  if (loaded && base === null) {
    const draft = file.editable ? getEditorDraft(site.id, file.path) : undefined
    if (draft && draft.content !== loaded.content) {
      // A draft left by a session that ended elsewhere: the server content stays the base,
      // while the ETag the draft was written against makes a changed file conflict normally.
      setBase(loaded.content)
      setValue(draft.content)
      setEtag(draft.etag)
    } else {
      setBase(loaded.content)
      setValue(loaded.content)
      setEtag(loaded.file.etag)
    }
  }
  // The first adopted text is also the newest until the user types.
  useEffect(() => {
    if (latest.current === null && value !== null) latest.current = value
  }, [value])
  const dirty = base !== null && value !== null && value !== base

  useEffect(() => {
    onGuard({ dirty, ask: () => setConfirmClose(true) })
  }, [dirty, onGuard])
  useEffect(() => {
    baseRef.current = base
    etagRef.current = etag
  }, [base, etag])
  useEffect(() => {
    if (base !== null && !dirty && file.editable) clearEditorDraft(site.id, file.path)
  }, [base, dirty, file.editable, file.path, site.id])
  useEffect(() => {
    if (!dirty) return
    const warn = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [dirty])

  async function save(withTag = etag) {
    const content = latest.current
    if (content === null || saving) return
    setSaving(true)
    setError('')
    try {
      const r = await siteApi.writeText(site.id, file.path, content, withTag)
      clearEditorDraft(site.id, file.path)
      latest.current = content
      baseRef.current = content
      etagRef.current = r.file.etag
      setEtag(r.file.etag)
      setBase(content)
      putQueryData(qc, keys.text(site.id, file.path), { file: r.file, content })
      setConflict(false)
      void qc.invalidateQueries({ queryKey: keys.files(site.id) })
      toast(t('editor.saved'))
    } catch (e) {
      if (e instanceof ApiError && e.code === 'files.conflict') setConflict(true)
      else setError(errorMessage(t, e))
    } finally {
      setSaving(false)
    }
  }
  async function overwrite() {
    // Explicit choice: save this version over the newer one.
    await save(await fetchLatest(site.id, file.path))
  }
  async function reload() {
    setConflict(false)
    const r = await text.refetch()
    if (r.data) {
      clearEditorDraft(site.id, file.path)
      latest.current = r.data.content
      baseRef.current = r.data.content
      etagRef.current = r.data.file.etag
      setBase(r.data.content)
      setValue(r.data.content)
      setEtag(r.data.file.etag)
      setRevision((n) => n + 1)
    }
  }
  function discardAndClose() {
    clearEditorDraft(site.id, file.path)
    setConfirmClose(false)
    latest.current = null
    onClose()
  }

  const header = (
    <div className="flex min-h-14 shrink-0 flex-wrap items-center gap-2 border-b px-3 py-2 sm:px-4">
      <div className="flex min-w-0 flex-1 items-center gap-2">
        <span className="truncate font-mono text-sm">{file.path}</span>
        {dirty && <span className="bg-primary size-2 shrink-0" aria-label={t('editor.unsaved')} title={t('editor.unsaved')} />}
      </div>
      {file.editable && (
        <Button
          size="sm"
          variant={wrap ? 'secondary' : 'ghost'}
          aria-pressed={wrap}
          aria-label={t('editor.wrap')}
          title={t('editor.wrap')}
          onClick={toggleWrap}
        >
          <WrapText aria-hidden="true" />
          <span className="hidden sm:inline">{t('editor.wrap')}</span>
        </Button>
      )}
      {file.editable && (
        <Button size="sm" disabled={!dirty || saving} onClick={() => void save()}>
          <Save aria-hidden="true" />
          {t('common.save')}
        </Button>
      )}
      <Button variant="ghost" size="icon" onClick={() => (dirty ? setConfirmClose(true) : onClose())}>
        <X aria-hidden="true" />
        <span className="sr-only">{t('sheet.close')}</span>
      </Button>
    </div>
  )

  return (
    <div className="flex h-full flex-col">
      {header}
      {confirmClose && (
        <Bar text={t('editor.discardQuestion')}>
          <Button size="sm" variant="destructive" onClick={discardAndClose}>
            {t('editor.discard')}
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setConfirmClose(false)}>
            {t('editor.keepEditing')}
          </Button>
        </Bar>
      )}
      {conflict && (
        <Bar text={t('editor.conflict')}>
          <Button size="sm" variant="outline" onClick={() => void reload()}>
            {t('editor.reload')}
          </Button>
          <Button size="sm" variant="destructive" onClick={() => setConfirmOverwrite(true)}>
            {t('editor.overwrite')}
          </Button>
        </Bar>
      )}
      <ConfirmDialog
        open={confirmOverwrite}
        onOpenChange={setConfirmOverwrite}
        title={t('editor.overwrite')}
        confirmLabel={t('editor.overwrite')}
        destructive
        requireText={file.path.split('/').pop() ?? file.path}
        description={<p>{t('editor.overwriteExplain')}</p>}
        onConfirm={overwrite}
      />
      {error && (
        <div className="p-3">
          <ErrorAlert message={error} />
        </div>
      )}
      {file.editable && (
        <div className="hidden items-center gap-2 border-b px-3 py-2 sm:px-4 pointer-coarse:flex">
          <Button type="button" variant="outline" size="sm" disabled={!actions} onClick={() => actions?.undo()}>
            <Undo2 aria-hidden="true" />
            {t('editor.undo')}
          </Button>
          <Button type="button" variant="outline" size="sm" disabled={!actions} onClick={() => actions?.find()}>
            <Search aria-hidden="true" />
            {t('editor.find')}
          </Button>
        </div>
      )}
      <div className="min-h-0 flex-1">
        {file.editable ? (
          value !== null ? (
            <Suspense fallback={<p className="text-muted-foreground p-4 text-sm">{t('editor.loading')}</p>}>
              <MonacoEditor
                initial={value}
                revision={revision}
                path={file.path}
                onChange={edit}
                onSave={() => void save()}
                onReady={setActions}
                label={t('editor.label', { path: file.path })}
                wrap={wrap}
              />
            </Suspense>
          ) : text.isError ? (
            <div className="p-4">
              <ErrorAlert message={errorMessage(t, text.error)} />
            </div>
          ) : null
        ) : (
          <Preview site={site} file={file} sizeText={formatBytes(lang, file.size)} />
        )}
      </div>
    </div>
  )
}

async function fetchLatest(site: string, path: string): Promise<string> {
  const res = await fetch(`/api/sites/${site}/files/text?path=${encodeURIComponent(path)}`, { credentials: 'same-origin' })
  const data = (await res.json()) as { file?: { etag: string } }
  return data.file?.etag ?? ''
}

function Bar({ text, children }: { text: string; children: React.ReactNode }) {
  return (
    <div role="alert" className="bg-muted flex flex-wrap items-center gap-2 border-b px-3 py-2 text-sm sm:px-4">
      <span className="flex-1">{text}</span>
      {children}
    </div>
  )
}

/** Images are shown from a blob URL; nothing uploaded is ever rendered as a panel document. */
function Preview({ site, file, sizeText }: { site: Site; file: FileInfo; sizeText: string }) {
  const { t } = useI18n()
  const image = file.type.startsWith('image/')
  const blob = useQuery({
    queryKey: ['preview', site.id, file.etag],
    queryFn: async () => URL.createObjectURL(await (await fetch(siteApi.rawURL(site.id, file.path), { credentials: 'same-origin' })).blob()),
    enabled: image,
    gcTime: 0,
  })
  useEffect(() => () => {
    if (blob.data) URL.revokeObjectURL(blob.data)
  }, [blob.data])
  return (
    <div className="grid h-full place-items-center gap-4 overflow-auto overscroll-contain p-6 text-center">
      {image && blob.data && <img src={blob.data} alt={file.path} className="max-h-[70dvh] max-w-full border object-contain" />}
      <div className="grid gap-2 text-sm">
        <p className="text-muted-foreground">
          {file.type} · {sizeText}
        </p>
        {!image && <p className="text-muted-foreground">{t('editor.notEditable')}</p>}
        <Button asChild variant="outline" className="w-fit justify-self-center">
          <a href={siteApi.rawURL(site.id, file.path)} download={file.path.split('/').pop()}>
            <Download aria-hidden="true" />
            {t('files.downloadFile')}
          </a>
        </Button>
      </div>
    </div>
  )
}
