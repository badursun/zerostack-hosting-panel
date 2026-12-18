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
import { useI18n } from '@/i18n/provider'
import { AuditPage } from '@/pages/AuditPage'
import { SettingsPage } from '@/pages/SettingsPage'
import { SitesPage } from '@/pages/SitesPage'
import { SiteSheets } from '@/sheets/SiteSheets'
import { AppSidebar } from './AppSidebar'

export function AppShell() {
  const { t } = useI18n()
  const { pathname } = useLocation()
  const page = pathname.startsWith('/audit') ? t('nav.audit') : pathname.startsWith('/settings') ? t('nav.settings') : t('nav.sites')
  return (
    <SidebarProvider>
      <AppSidebar />
      <SidebarInset>
        <header className="flex h-14 shrink-0 items-center gap-2 border-b px-4">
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
        </header>
        <div className="flex-1 p-4 sm:p-6">
          <Routes>
            <Route path="/" element={<SitesPage />} />
            <Route path="/audit" element={<AuditPage />} />
            <Route path="/settings/:section?" element={<SettingsPage />} />
            <Route path="*" element={<SitesPage />} />
          </Routes>
        </div>
      </SidebarInset>
      <SiteSheets />
    </SidebarProvider>
  )
}
