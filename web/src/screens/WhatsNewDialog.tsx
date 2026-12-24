import { useMemo, useRef, useState } from 'react'
import { ExternalLink } from 'lucide-react'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { useLayer } from '@/components/sheets/layer-stack'
import { useSession } from '@/auth/session'
import { useI18n } from '@/i18n/provider'
import { REPOSITORY_URL } from '@/lib/guides'
import { whatsNewFor } from '@/lib/whats-new'

/** Shown once after an update: what the new release brings. "Got it" stores it on the server. */
export function WhatsNewDialog() {
  const { t, lang } = useI18n()
  const { session, markWhatsNewSeen } = useSession()
  const [closed, setClosed] = useState(false)
  const content = useRef<HTMLDivElement>(null)
  const news = useMemo(() => whatsNewFor(session?.version, session?.whats_new_seen, lang), [session?.version, session?.whats_new_seen, lang])
  const open = !closed && news.length > 0
  useLayer(open, content)
  const newest = news[0]
  if (!newest) return null

  // "Got it", Escape and the dialog's own close all end here, once. If storing fails the window
  // stays closed for now and comes back at the next sign-in.
  const close = () => {
    if (closed) return
    setClosed(true)
    void markWhatsNewSeen().catch(() => undefined)
  }
  const many = news.length > 1
  const changelog = many ? `${REPOSITORY_URL}/releases` : `${REPOSITORY_URL}/releases/tag/v${newest.version}`
  return (
    <AlertDialog open={open} onOpenChange={(next) => !next && close()}>
      <AlertDialogContent ref={content} className="max-h-[85dvh] overflow-y-auto">
        <AlertDialogHeader className="text-start">
          <AlertDialogTitle>{t('whatsNew.title', { version: newest.version })}</AlertDialogTitle>
        </AlertDialogHeader>
        <div className="grid gap-4 text-sm">
          {news.map((n) => (
            <section key={n.version} className="grid gap-2">
              {many && <h3 className="text-muted-foreground font-medium">v{n.version}</h3>}
              <ul className="grid list-disc gap-1.5 ps-5">
                {n.items.map((item) => (
                  <li key={item}>{item}</li>
                ))}
              </ul>
            </section>
          ))}
        </div>
        <AlertDialogFooter className="items-center sm:justify-between">
          <a href={changelog} target="_blank" rel="noreferrer noopener" className="text-muted-foreground inline-flex items-center gap-1 text-sm underline-offset-4 hover:underline">
            {t('whatsNew.changelog')}
            <ExternalLink aria-hidden="true" className="size-3.5" />
          </a>
          <AlertDialogAction>{t('whatsNew.gotIt')}</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
