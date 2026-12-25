import { useMemo, useState } from 'react'
import { ExternalLink } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { useSession } from '@/auth/session'
import { useI18n } from '@/i18n/provider'
import { REPOSITORY_URL } from '@/lib/guides'
import { whatsNewFor } from '@/lib/whats-new'

/** Shown once after an update: what the new release brings. Closing it stores that on the server. */
export function WhatsNewSheet() {
  const { t, lang } = useI18n()
  const { session, markWhatsNewSeen } = useSession()
  const [closed, setClosed] = useState(false)
  const news = useMemo(() => whatsNewFor(session?.version, session?.whats_new_seen, lang), [session?.version, session?.whats_new_seen, lang])
  const newest = news[0]
  if (!newest) return null

  // "Got it", Escape and the sheet's own close all end here, once. If storing fails the sheet
  // stays closed for now and comes back at the next sign-in.
  const close = () => {
    if (closed) return
    setClosed(true)
    void markWhatsNewSeen().catch(() => undefined)
  }
  const many = news.length > 1
  const changelog = many ? `${REPOSITORY_URL}/releases` : `${REPOSITORY_URL}/releases/tag/v${newest.version}`
  return (
    <StackableSheet
      open={!closed}
      onOpenChange={(next) => !next && close()}
      title={t('whatsNew.title', { version: newest.version })}
      footer={
        <div className="flex w-full flex-wrap items-center justify-between gap-3">
          <a href={changelog} target="_blank" rel="noreferrer noopener" className="text-muted-foreground inline-flex items-center gap-1 text-sm underline-offset-4 hover:underline">
            {t('whatsNew.changelog')}
            <ExternalLink aria-hidden="true" className="size-3.5" />
          </a>
          <Button type="button" onClick={close}>
            {t('whatsNew.gotIt')}
          </Button>
        </div>
      }
    >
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
    </StackableSheet>
  )
}
