import './lib/csp-nonce'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { BrowserRouter } from 'react-router'
import { LucideProvider } from 'lucide-react'
import { App } from './App'
import { SessionProvider } from './auth/session'
import { SheetStackProvider } from './components/sheets'
import { I18nProvider } from './i18n/provider'
import { TooltipProvider } from './components/ui/tooltip'
import { ThemeProvider } from './theme/provider'
import { applyTheme, loadTheme } from './theme/theme'
import { ToastProvider } from './ui/toast'
import './index.css'

// Apply the stored appearance before the first paint.
applyTheme(loadTheme())

const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: true, staleTime: 5_000 } },
})

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <ThemeProvider>
    <I18nProvider>
      <QueryClientProvider client={queryClient}>
        <BrowserRouter>
          <SessionProvider>
            <ToastProvider>
              <TooltipProvider delayDuration={300}>
                {/* Thin icons everywhere (ADR-0026); an icon may still set its own width. */}
                <LucideProvider strokeWidth={1.5}>
                  <SheetStackProvider>
                    <App />
                  </SheetStackProvider>
                </LucideProvider>
              </TooltipProvider>
            </ToastProvider>
          </SessionProvider>
        </BrowserRouter>
      </QueryClientProvider>
    </I18nProvider>
    </ThemeProvider>
  </StrictMode>,
)
