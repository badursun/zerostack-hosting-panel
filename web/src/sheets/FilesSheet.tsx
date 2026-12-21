import { useMemo, useRef, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ChevronRight, Download, File as FileIcon, FilePlus, Folder, FolderPlus, Pencil, Trash2, Upload } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { StackableSheet } from '@/components/sheets'
import { keys, siteApi, useFiles, useSystem } from '@/api/hooks'
import type { FileInfo, Site } from '@/api/types'
import { ApiError } from '@/api/client'
import { uploadForm } from '@/api/upload'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { formatBytes } from '@/lib/format'
import { ConfirmDialog } from '@/ui/confirm'
import { ErrorAlert } from '@/ui/form'
import { useSheetNav } from '@/ui/nav'
import { useToast } from '@/ui/toast'

type Entry = { kind: 'dir'; path: string; name: string } | { kind: 'file'; path: string; name: string; file: FileInfo }

function join(dir: string, name: string) {
  return dir === '/' ? `/${name}` : `${dir}/${name}`
}

/** The direct children of dir: folders first, then files. */
function children(files: FileInfo[], dirs: string[], dir: string): Entry[] {
  const prefix = dir === '/' ? '/' : `${dir}/`
  const folders = new Set<string>()
  const out: Entry[] = []
  for (const d of dirs) if (d.startsWith(prefix)) folders.add(d.slice(prefix.length).split('/')[0]!)
  for (const f of files) {
    if (!f.path.startsWith(prefix)) continue
    const rest = f.path.slice(prefix.length)
    if (rest.includes('/')) folders.add(rest.split('/')[0]!)
    else out.push({ kind: 'file', path: f.path, name: rest, file: f })
  }
  const dirEntries: Entry[] = [...folders].toSorted().map((name) => ({ kind: 'dir', path: join(dir, name), name }))
  return [...dirEntries, ...out.toSorted((a, b) => a.name.localeCompare(b.name))]
}

export function FilesSheet({ site, open, onClose }: { site: Site; open: boolean; onClose: () => void }) {
  const { t, lang } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const system = useSystem()
  const { params, open: go } = useSheetNav()
  const dir = params.get('dir') || '/'
  const listing = useFiles(open ? site.id : null)
  const [creating, setCreating] = useState<'file' | 'dir' | null>(null)
  const [newName, setNewName] = useState('')
  const [renaming, setRenaming] = useState<string | null>(null)
  const [renameTo, setRenameTo] = useState('')
  const [deleting, setDeleting] = useState<string | null>(null)
  const [error, setError] = useState('')
  const [uploading, setUploading] = useState(false)
  const uploadInput = useRef<HTMLInputElement>(null)

  const entries = useMemo(() => (listing.data ? children(listing.data.files, listing.data.dirs, dir) : []), [listing.data, dir])
  const crumbs = dir === '/' ? [] : dir.slice(1).split('/')

  const done = async (msg: string) => {
    setError('')
    await qc.invalidateQueries({ queryKey: keys.files(site.id) })
    toast(msg)
  }
  const fail = (e: unknown) => setError(errorMessage(t, e))

  const create = useMutation({
    mutationFn: async () => {
      const path = join(dir, newName.trim())
      if (creating === 'dir') await siteApi.mkdir(site.id, path)
      else await siteApi.writeText(site.id, path, '', '')
      return path
    },
    onSuccess: async (path) => {
      const kind = creating
      setCreating(null)
      setNewName('')
      await done(t('common.saved'))
      if (kind === 'file') go({ file: path })
      if (kind === 'dir') go({ dir: path })
    },
    onError: fail,
  })
  const rename = useMutation({
    mutationFn: (from: string) => siteApi.rename(site.id, from, join(dir, renameTo.trim())),
    onSuccess: async () => {
      setRenaming(null)
      await done(t('common.saved'))
    },
    onError: fail,
  })
  const remove = useMutation({
    mutationFn: (path: string) => siteApi.removeFile(site.id, path),
    onSuccess: async () => {
      await done(t('files.deleted'))
    },
  })

  async function upload(list: FileList | null) {
    // Snapshot first: the picker is reset right after choosing, and a live FileList would empty.
    const files = list ? Array.from(list) : []
    if (!files.length) return
    const maxUpload = system.data?.max_upload ?? 0
    const total = files.reduce((n, f) => n + f.size, 0)
    if (maxUpload > 0 && total > maxUpload) {
      fail(new ApiError(413, 'upload.too_large', { max: maxUpload, size: total }))
      return
    }
    const form = new FormData()
    for (const f of files) form.append('files', f)
    setUploading(true)
    try {
      await uploadForm(`/api/sites/${site.id}/files/upload?dir=${encodeURIComponent(dir)}`, form, () => undefined)
      await done(t('files.uploaded', { count: files.length }))
    } catch (e) {
      fail(e)
    } finally {
      setUploading(false)
    }
  }

  return (
    <StackableSheet
      open={open}
      onOpenChange={(o) => !o && onClose()}
      title={t('site.files')}
      subtitle={dir}
      size="lg"
      loading={open && listing.isPending}
      busy={uploading}
    >
      <div className="grid gap-4">
        <div className="flex flex-wrap items-center gap-2">
          <nav aria-label={t('files.path')} className="flex min-w-0 flex-1 flex-wrap items-center gap-1 text-sm">
            <button type="button" className="max-w-full text-start break-all hover:underline" onClick={() => go({ dir: '' })}>
              {site.domains.find((d) => d.primary)?.display ?? '/'}
            </button>
            {crumbs.map((c, i) => (
              <span key={i} className="flex min-w-0 items-center gap-1">
                <ChevronRight aria-hidden="true" className="text-muted-foreground size-3.5 shrink-0" />
                <button type="button" className="text-start break-all hover:underline" onClick={() => go({ dir: '/' + crumbs.slice(0, i + 1).join('/') })}>
                  {c}
                </button>
              </span>
            ))}
          </nav>
          <div className="flex gap-1">
            <Button variant="outline" size="sm" onClick={() => setCreating('file')}>
              <FilePlus aria-hidden="true" />
              <span className="max-sm:sr-only">{t('files.newFile')}</span>
            </Button>
            <Button variant="outline" size="sm" onClick={() => setCreating('dir')}>
              <FolderPlus aria-hidden="true" />
              <span className="max-sm:sr-only">{t('files.newFolder')}</span>
            </Button>
            <Button type="button" variant="outline" size="sm" onClick={() => uploadInput.current?.click()}>
              <Upload aria-hidden="true" />
              <span className="max-sm:sr-only">{t('files.upload')}</span>
            </Button>
          </div>
          <input
            ref={uploadInput}
            type="file"
            multiple
            className="hidden"
            tabIndex={-1}
            aria-hidden="true"
            onChange={(e) => {
              const list = e.target.files
              void upload(list)
              e.target.value = ''
            }}
          />
        </div>
        <ErrorAlert message={error} />
        {creating && (
          <form
            className="flex flex-wrap gap-2"
            onSubmit={(e) => {
              e.preventDefault()
              create.mutate()
            }}
          >
            <Input
              autoFocus
              className="min-w-48 flex-1"
              aria-label={creating === 'dir' ? t('files.newFolder') : t('files.newFile')}
              placeholder={creating === 'dir' ? 'images' : 'page.html'}
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
            />
            <Button type="submit" disabled={!newName.trim() || create.isPending}>
              {t('common.create')}
            </Button>
            <Button type="button" variant="ghost" onClick={() => setCreating(null)}>
              {t('common.cancel')}
            </Button>
          </form>
        )}
        <ConfirmDialog
          open={deleting !== null}
          onOpenChange={(o) => !o && setDeleting(null)}
          title={t('files.deleteTitle')}
          confirmLabel={t('common.delete')}
          destructive
          requireText={deleting?.split('/').pop() ?? ''}
          description={<p>{t('files.deleteExplain', { path: deleting ?? '' })}</p>}
          onConfirm={() => remove.mutateAsync(deleting ?? '')}
        />
        <ul className="divide-y rounded-lg border">
          {entries.map((e) => (
            <li key={e.path} className="flex min-h-11 items-center gap-2 px-2 py-1.5 text-sm">
              {renaming === e.path ? (
                <form
                  className="flex min-w-0 flex-1 flex-wrap gap-2"
                  onSubmit={(ev) => {
                    ev.preventDefault()
                    rename.mutate(e.path)
                  }}
                >
                  <Input autoFocus className="min-w-48 flex-1" aria-label={t('files.rename')} value={renameTo} onChange={(ev) => setRenameTo(ev.target.value)} />
                  <Button type="submit" size="sm" disabled={rename.isPending}>
                    {t('common.save')}
                  </Button>
                  <Button type="button" size="sm" variant="ghost" onClick={() => setRenaming(null)}>
                    {t('common.cancel')}
                  </Button>
                </form>
              ) : (
                <>
                  <button
                    type="button"
                    className="focus-visible:outline-ring flex min-h-11 min-w-0 flex-1 items-center gap-2 self-stretch py-1 text-start outline-none hover:underline focus-visible:underline pointer-coarse:focus-visible:ring-[3px]"
                    onClick={() => (e.kind === 'dir' ? go({ dir: e.path }) : go({ file: e.path }))}
                  >
                    {e.kind === 'dir' ? (
                      <Folder aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
                    ) : (
                      <FileIcon aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
                    )}
                    <span className="truncate">{e.name}</span>
                  </button>
                  {e.kind === 'file' && <span className="text-muted-foreground hidden text-xs sm:inline">{formatBytes(lang, e.file.size)}</span>}
                  {e.kind === 'file' && (
                    <Button asChild variant="ghost" size="icon" aria-label={t('files.download', { name: e.name })}>
                      <a href={siteApi.rawURL(site.id, e.path)} download={e.name}>
                        <Download aria-hidden="true" />
                      </a>
                    </Button>
                  )}
                  <Button
                    variant="ghost"
                    size="icon"
                    aria-label={t('files.renameItem', { name: e.name })}
                    onClick={() => {
                      setRenaming(e.path)
                      setRenameTo(e.name)
                    }}
                  >
                    <Pencil aria-hidden="true" />
                  </Button>
                  <Button
                    variant="ghost"
                    size="icon"
                    aria-label={t('files.deleteItem', { name: e.name })}
                    title={e.path === '/index.html' ? t('errors.files.index_required') : undefined}
                    disabled={e.path === '/index.html'}
                    onClick={() => setDeleting(e.path)}
                  >
                    <Trash2 aria-hidden="true" />
                  </Button>
                </>
              )}
            </li>
          ))}
          {listing.isSuccess && entries.length === 0 && <li className="text-muted-foreground p-6 text-center text-sm">{t('files.empty')}</li>}
        </ul>
      </div>
    </StackableSheet>
  )
}
