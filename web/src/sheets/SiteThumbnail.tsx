import { useEffect, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Eye, Globe } from 'lucide-react'
import { siteApi } from '@/api/hooks'
import type { Site } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import { cn } from '@/lib/utils'

const WIDTH = 1280
const HEIGHT = 800

/** A live miniature of the site's home page. It is a sandboxed document of the preview host
 * (ADR-0016): it has no access to the panel, and works before DNS points here. */
export function SiteThumbnail({ site, onOpen }: { site: Site; onOpen: () => void }) {
  const { t } = useI18n()
  const box = useRef<HTMLButtonElement>(null)
  const [scale, setScale] = useState(0)
  const [shown, setShown] = useState('')
  const link = useQuery({
    queryKey: ['thumbnail', site.id, site.generation],
    queryFn: () => siteApi.thumbnail(site.id),
    staleTime: 30 * 60_000,
    gcTime: 30 * 60_000,
    retry: false,
  })
  useEffect(() => {
    const el = box.current
    if (!el || typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(() => setScale(el.clientWidth / WIDTH))
    observer.observe(el)
    return () => observer.disconnect()
  }, [])
  const url = link.data?.url
  return (
    <button
      ref={box}
      type="button"
      onClick={onOpen}
      aria-label={t('site.thumbnail.open')}
      className="group bg-muted focus-visible:ring-ring/50 relative block aspect-[16/10] w-full overflow-hidden rounded-lg border outline-none focus-visible:ring-[3px]"
    >
      <span className="text-muted-foreground absolute inset-0 grid place-items-center">
        <Globe aria-hidden="true" className={cn('size-8 opacity-40', link.isPending && 'animate-pulse')} />
      </span>
      {url && scale > 0 && (
        <iframe
          key={url}
          src={url}
          title={t('site.thumbnail')}
          sandbox="allow-scripts"
          referrerPolicy="no-referrer"
          tabIndex={-1}
          aria-hidden="true"
          onLoad={() => setShown(url)}
          style={{ width: WIDTH, height: HEIGHT, transform: `scale(${scale})` }}
          className={cn(
            'pointer-events-none absolute start-0 top-0 max-w-none origin-top-left border-0 bg-white transition-opacity',
            shown === url ? 'opacity-100' : 'opacity-0',
            site.state === 'suspended' && 'grayscale',
          )}
        />
      )}
      <span className="absolute inset-0 grid place-items-center bg-black/0 opacity-0 transition group-hover:bg-black/40 group-hover:opacity-100 group-focus-visible:bg-black/40 group-focus-visible:opacity-100 pointer-coarse:bg-black/20 pointer-coarse:opacity-100">
        <span className="flex items-center gap-1.5 rounded-md bg-black/70 px-2.5 py-1.5 text-xs font-medium text-white">
          <Eye aria-hidden="true" className="size-4" />
          {t('site.preview')}
        </span>
      </span>
    </button>
  )
}
