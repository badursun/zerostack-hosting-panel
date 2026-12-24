import { Route, Routes, useLocation } from 'react-router'
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from '@/components/ui/breadcrumb'
import { Separator } from '@/components/ui/separator'
import { SidebarInset, SidebarProvider, SidebarTrigger } from '@/components/ui/sidebar'
import { useCloudflareAccounts } from '@/api/hooks'
import { useI18n } from '@/i18n/provider'
import { ErrorBoundary } from '@/ui/error-boundary'
import { DashboardPage } from '@/pages/DashboardPage'
import { AuditPage } from '@/pages/AuditPage'
import { MailLogPage } from '@/pages/MailLogPage'
import { SettingsPage } from '@/pages/SettingsPage'
import { SitesPage } from '@/pages/SitesPage'
import { SiteSheets } from '@/sheets/SiteSheets'
import { AgentButton, AgentHeaderButton } from '@/agent/AgentButton'
import { AgentProvider } from '@/agent/AgentSheet'
import { AppSidebar } from './AppSidebar'
import { UpdateIndicator } from './UpdateIndicator'

/** The usual margins; pages with their own side menu set theirs themselves. */
function Page({ children }: { children: React.ReactNode }) {
  return <div className="p-4 sm:p-6">{children}</div>
}

export function AppShell() {
  const { t } = useI18n()
  const { pathname } = useLocation()
  // Known before a site is opened, so that its Cloudflare row is there from the start.
  useCloudflareAccounts()
  const page = pathname.startsWith('/audit') ? t('nav.audit') : pathname.startsWith('/mail-log') ? t('nav.mailLog') : pathname.startsWith('/settings') ? t('nav.settings') : pathname.startsWith('/sites') ? t('nav.sites') : t('nav.dashboard')
  return (
    <AgentProvider>
    <SidebarProvider>
      <AppSidebar />
      {/* On wide screens the frame is as high as the window and only its content scrolls; on
          phones the page scrolls (so the browser's bar can hide) below a sticky header. */}
      <SidebarInset className="min-w-0 md:h-[calc(100svh-1rem)] md:overflow-hidden">
        <header className="bg-background sticky top-0 z-20 flex min-h-14 shrink-0 items-center gap-2 border-b px-4 pt-[env(safe-area-inset-top)]">
          <SidebarTrigger className="-ms-1" aria-label={t('nav.toggle')} />
          <Separator orientation="vertical" className="me-2 data-[orientation=vertical]:h-4" />
          <Breadcrumb>
            <BreadcrumbList>
              <BreadcrumbItem className="hidden sm:block">{t('app.name')}</BreadcrumbItem>
              <BreadcrumbSeparator className="hidden sm:block" />
              <BreadcrumbItem>
                <BreadcrumbPage>{page}</BreadcrumbPage>
              </BreadcrumbItem>
            </BreadcrumbList>
          </Breadcrumb>
          <div className="ms-auto flex items-center gap-2">
            <UpdateIndicator />
            <AgentHeaderButton />
          </div>
        </header>
        <div key={pathname.split('/')[1]} data-page-scroll="" className="flex-1 overscroll-contain max-md:pb-20 md:min-h-0 md:overflow-y-auto">
          <ErrorBoundary resetKey={pathname}>
          <Routes>
            <Route path="/" element={<Page><DashboardPage /></Page>} />
            <Route path="/sites" element={<Page><SitesPage /></Page>} />
            <Route path="/audit" element={<Page><AuditPage /></Page>} />
            <Route path="/mail-log" element={<Page><MailLogPage /></Page>} />
            <Route path="/settings/:section?" element={<SettingsPage />} />
            <Route path="*" element={<Page><DashboardPage /></Page>} />
          </Routes>
          </ErrorBoundary>
        </div>
      </SidebarInset>
      <SiteSheets />
      <AgentButton />
    </SidebarProvider>
    </AgentProvider>
  )
}
