// oxlint-disable-next-line import/no-unassigned-import
import '../../lib/csp-nonce'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { SheetStackProvider } from '@/components/sheets'
import { I18nProvider } from '@/i18n/provider'
import { PickersHarness } from './PickersHarness'
import '../../index.css'

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <I18nProvider>
      <SheetStackProvider>
        <PickersHarness />
      </SheetStackProvider>
    </I18nProvider>
  </StrictMode>,
)
