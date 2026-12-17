import './lib/csp-nonce'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { BrowserRouter } from 'react-router'
import { App } from './App'
import { SessionProvider } from './auth/session'
import { SheetStackProvider } from './components/sheets'
import { I18nProvider } from './i18n/provider'
import { TooltipProvider } from './components/ui/tooltip'
import { ToastProvider } from './ui/toast'
import './index.css'

const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: true, staleTime: 5_000 } },
})

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <I18nProvider>
      <QueryClientProvider client={queryClient}>
        <BrowserRouter>
          <SessionProvider>
            <ToastProvider>
              <TooltipProvider delayDuration={300}>
                <SheetStackProvider>
                  <App />
                </SheetStackProvider>
              </TooltipProvider>
            </ToastProvider>
          </SessionProvider>
        </BrowserRouter>
      </QueryClientProvider>
    </I18nProvider>
  </StrictMode>,
)
