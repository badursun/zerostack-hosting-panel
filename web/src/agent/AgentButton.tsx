import { Sparkles } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useI18n } from '@/i18n/provider'
import { useAgent } from './AgentSheet'

/** Opens the agent from the top bar on wide screens. */
export function AgentHeaderButton() {
  const { t } = useI18n()
  const { openAgent } = useAgent()
  return (
    <Button variant="outline" size="sm" className="hidden md:inline-flex" onClick={() => openAgent()}>
      <Sparkles />
      {t('agent.open')}
    </Button>
  )
}

/** Opens the agent from the bottom corner on phones, on every screen. */
export function AgentButton() {
  const { t } = useI18n()
  const { openAgent } = useAgent()
  return (
    <>
      <Button
        size="icon"
        variant="outline"
        className="bg-background fixed end-4 bottom-[max(1rem,env(safe-area-inset-bottom))] z-30 size-12 md:hidden"
        onClick={() => openAgent()}
        aria-label={t('agent.open')}
      >
        <Sparkles className="size-5" />
      </Button>
    </>
  )
}
