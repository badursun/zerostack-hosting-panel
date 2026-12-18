import { useEffect, useRef } from 'react'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useI18n } from '@/i18n/provider'
import type { Pages } from '@/lib/pages'

/** Newer and older page. Put it in the element with data-paged, whose start is shown after a step. */
export function Pager({ pages: p }: { pages: Pages }) {
  const { t } = useI18n()
  const nav = useRef<HTMLElement>(null)
  const shown = useRef(p.index)
  useEffect(() => {
    if (shown.current === p.index) return
    shown.current = p.index
    nav.current?.closest('[data-paged]')?.scrollIntoView({ block: 'start' })
  }, [p.index])
  return (
    <nav ref={nav} aria-label={t('pager.label')} hidden={p.index === 0 && !p.hasOlder} className="flex items-center justify-between gap-2 border-t p-3 [&[hidden]]:hidden">
      <Button type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" disabled={p.index === 0 || p.busy} onClick={p.newer}>
        <ChevronLeft aria-hidden="true" />
        {t('pager.newer')}
      </Button>
      <span role="status" className="text-muted-foreground text-xs tabular-nums">
        {t('pager.page', { page: p.index + 1 })}
      </span>
      <Button type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" disabled={!p.hasOlder || p.busy} onClick={() => void p.older()}>
        {t('pager.older')}
        <ChevronRight aria-hidden="true" />
      </Button>
    </nav>
  )
}
