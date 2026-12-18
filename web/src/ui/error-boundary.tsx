import { Component } from 'react'
import { Button } from '@/components/ui/button'
import { useI18n } from '@/i18n/provider'
import { Notice } from './notice'

type Props = { children: React.ReactNode; resetKey?: string }
type State = { failed: boolean; resetKey?: string }

/** Keeps a part of the panel that fails from taking the rest with it: instead of a blank page there
 * is a message, and everything around it goes on working. A new `resetKey` (another page) is tried
 * afresh. */
export class ErrorBoundary extends Component<Props, State> {
  state: State = { failed: false, resetKey: this.props.resetKey }

  static getDerivedStateFromError(): Partial<State> {
    return { failed: true }
  }

  static getDerivedStateFromProps(props: Props, state: State): Partial<State> | null {
    return props.resetKey === state.resetKey ? null : { failed: false, resetKey: props.resetKey }
  }

  render() {
    return this.state.failed ? <Failed onRetry={() => this.setState({ failed: false })} /> : this.props.children
  }
}

function Failed({ onRetry }: { onRetry: () => void }) {
  const { t } = useI18n()
  return (
    <Notice kind="bad">
      <p role="alert" className="font-medium">
        {t('crash.title')}
      </p>
      <p>{t('crash.hint')}</p>
      <Button type="button" variant="outline" size="sm" className="mt-1 w-fit" onClick={onRetry}>
        {t('common.retry')}
      </Button>
    </Notice>
  )
}
