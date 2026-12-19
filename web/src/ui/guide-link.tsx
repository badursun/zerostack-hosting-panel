import { BookOpen } from 'lucide-react'
import { useSystem } from '@/api/hooks'
import { useI18n } from '@/i18n/provider'
import { guideUrl, type GuideName } from '@/lib/guides'
import { cn } from '@/lib/utils'

/** A quiet link to the guide of a service in the source repository. The page is not loaded by the panel: it
 * opens in a new tab only when clicked, at the running version's tag (or develop in a development build). */
export function GuideLink({ guide, className }: { guide: GuideName; className?: string }) {
  const { t, lang } = useI18n()
  const version = useSystem().data?.version
  return (
    <a
      href={guideUrl(guide, lang, version)}
      target="_blank"
      rel="noopener noreferrer"
      className={cn(
        'text-muted-foreground hover:text-foreground focus-visible:ring-ring/50 inline-flex w-fit shrink-0 items-center gap-1 text-xs whitespace-nowrap underline-offset-4 outline-none hover:underline focus-visible:ring-2 pointer-coarse:min-h-11',
        className,
      )}
    >
      <BookOpen aria-hidden="true" className="size-3.5 shrink-0" />
      {t('guide.open')}
    </a>
  )
}
