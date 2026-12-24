import { useState } from 'react'
import { ChevronsUpDown, Globe, Languages, LayoutDashboard, LogOut, Mails, Monitor, Moon, Palette, ScrollText, Settings2, ShieldCheck, Sun } from 'lucide-react'
import { Link, useLocation } from 'react-router'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
  useSidebar,
} from '@/components/ui/sidebar'
import { useSites } from '@/api/hooks'
import { useSession } from '@/auth/session'
import { isLanguage, LANGUAGES } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { hasDrafts } from '@/lib/drafts'
import { ConfirmDialog } from '@/ui/confirm'
import { useTheme } from '@/theme/provider'
import type { Mode } from '@/theme/theme'
import { Logo, Wordmark } from './Logo'
import { SidebarBusiest, SidebarConnections, SidebarTraffic, SitesBadge } from './SidebarLive'

export function AppSidebar() {
  const { t } = useI18n()
  const { pathname } = useLocation()
  const { setOpenMobile } = useSidebar()
  const sites = useSites()
  const nav = [
    { to: '/', label: t('nav.dashboard'), icon: LayoutDashboard },
    { to: '/sites', label: t('nav.sites'), icon: Globe, badge: sites.data && <SitesBadge count={sites.data.length} /> },
    { to: '/audit', label: t('nav.audit'), icon: ScrollText },
    { to: '/mail-log', label: t('nav.mailLog'), icon: Mails },
    { to: '/settings', label: t('nav.settings'), icon: Settings2 },
  ]
  const item = (to: string, label: string, Icon: typeof Globe, badge?: React.ReactNode) => {
    const active = to === '/' ? pathname === '/' : pathname.startsWith(to)
    return (
      <SidebarMenuItem key={to}>
        <SidebarMenuButton asChild isActive={active} tooltip={label} className="pointer-coarse:min-h-11">
          <Link to={to} aria-current={active ? 'page' : undefined} onClick={() => setOpenMobile(false)}>
            <Icon />
            <span>{label}</span>
          </Link>
        </SidebarMenuButton>
        {badge && <SidebarMenuBadge className="pointer-coarse:top-3!">{badge}</SidebarMenuBadge>}
      </SidebarMenuItem>
    )
  }
  return (
    <Sidebar collapsible="icon" variant="inset">
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton size="lg" asChild>
              <Link to="/">
                <Logo />
                <div className="grid flex-1 gap-1 text-start text-sm leading-tight">
                  <Wordmark name={t('app.name')} className="h-3.5" />
                  <span className="text-muted-foreground truncate text-xs">{t('app.tagline')}</span>
                </div>
              </Link>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <SidebarContent>
        <SidebarTraffic />
        <SidebarGroup className="py-0">
          <SidebarMenu aria-label={t('nav.label')}>{nav.map((n) => item(n.to, n.label, n.icon, n.badge))}</SidebarMenu>
        </SidebarGroup>
        <SidebarBusiest />
        <SidebarConnections />
      </SidebarContent>
      <SidebarFooter>
        <NavUser />
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  )
}

/** The account menu: who is signed in, account settings, language, sign out. */
function NavUser() {
  const { t, lang, setLanguage } = useI18n()
  const { session, logout } = useSession()
  const { isMobile } = useSidebar()
  const { theme, setTheme } = useTheme()
  const [confirmLogout, setConfirmLogout] = useState(false)
  const name = session?.username ?? ''
  return (
    <>
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <SidebarMenuButton size="lg" className="data-[state=open]:bg-sidebar-accent" aria-label={t('account.menu')}>
              <Avatar className="size-8 rounded-lg">
                <AvatarFallback className="bg-muted text-muted-foreground rounded-lg font-medium">{name.slice(0, 2).toUpperCase()}</AvatarFallback>
              </Avatar>
              <div className="grid flex-1 text-start text-sm leading-tight">
                <span className="truncate font-medium">{name}</span>
                <span className="text-muted-foreground truncate text-xs">{t('account.role')}</span>
              </div>
              <ChevronsUpDown className="ms-auto size-4" />
            </SidebarMenuButton>
          </DropdownMenuTrigger>
          <DropdownMenuContent className="min-w-56 rounded-lg" side={isMobile ? 'bottom' : 'right'} align="end" sideOffset={4}>
            <DropdownMenuLabel className="font-normal">
              <div className="grid text-sm leading-tight">
                <span className="font-medium">{name}</span>
                <span className="text-muted-foreground text-xs">{window.location.hostname}</span>
              </div>
            </DropdownMenuLabel>
            <DropdownMenuSeparator />
            <DropdownMenuGroup>
              <DropdownMenuItem asChild>
                <Link to="/settings/security">
                  <ShieldCheck />
                  {t('account.security')}
                </Link>
              </DropdownMenuItem>
              {isMobile ? (
                <>
                  <DropdownMenuLabel className="text-muted-foreground pt-2 text-xs font-normal">{t('language.label')}</DropdownMenuLabel>
                  <DropdownMenuRadioGroup value={lang} onValueChange={(v) => isLanguage(v) && setLanguage(v)}>
                    {LANGUAGES.map((code) => (
                      <DropdownMenuRadioItem key={code} value={code}>
                        {t(`language.${code}`)}
                      </DropdownMenuRadioItem>
                    ))}
                  </DropdownMenuRadioGroup>
                  <DropdownMenuSeparator />
                  <DropdownMenuLabel className="text-muted-foreground text-xs font-normal">{t('theme.title')}</DropdownMenuLabel>
                  <DropdownMenuRadioGroup value={theme.mode} onValueChange={(v) => setTheme({ mode: v as Mode })}>
                    <DropdownMenuRadioItem value="system">
                      <Monitor />
                      {t('theme.mode.system')}
                    </DropdownMenuRadioItem>
                    <DropdownMenuRadioItem value="light">
                      <Sun />
                      {t('theme.mode.light')}
                    </DropdownMenuRadioItem>
                    <DropdownMenuRadioItem value="dark">
                      <Moon />
                      {t('theme.mode.dark')}
                    </DropdownMenuRadioItem>
                  </DropdownMenuRadioGroup>
                  <DropdownMenuItem asChild>
                    <Link to="/settings/appearance">{t('theme.more')}</Link>
                  </DropdownMenuItem>
                </>
              ) : (
                <>
                  <DropdownMenuSub>
                    <DropdownMenuSubTrigger>
                      <Languages />
                      {t('language.label')}
                    </DropdownMenuSubTrigger>
                    <DropdownMenuSubContent>
                      <DropdownMenuRadioGroup value={lang} onValueChange={(v) => isLanguage(v) && setLanguage(v)}>
                        {LANGUAGES.map((code) => (
                          <DropdownMenuRadioItem key={code} value={code}>
                            {t(`language.${code}`)}
                          </DropdownMenuRadioItem>
                        ))}
                      </DropdownMenuRadioGroup>
                    </DropdownMenuSubContent>
                  </DropdownMenuSub>
                  <DropdownMenuSub>
                    <DropdownMenuSubTrigger>
                      <Palette />
                      {t('theme.title')}
                    </DropdownMenuSubTrigger>
                    <DropdownMenuSubContent>
                      <DropdownMenuRadioGroup value={theme.mode} onValueChange={(v) => setTheme({ mode: v as Mode })}>
                        <DropdownMenuRadioItem value="system">
                          <Monitor />
                          {t('theme.mode.system')}
                        </DropdownMenuRadioItem>
                        <DropdownMenuRadioItem value="light">
                          <Sun />
                          {t('theme.mode.light')}
                        </DropdownMenuRadioItem>
                        <DropdownMenuRadioItem value="dark">
                          <Moon />
                          {t('theme.mode.dark')}
                        </DropdownMenuRadioItem>
                      </DropdownMenuRadioGroup>
                      <DropdownMenuSeparator />
                      <DropdownMenuItem asChild>
                        <Link to="/settings/appearance">{t('theme.more')}</Link>
                      </DropdownMenuItem>
                    </DropdownMenuSubContent>
                  </DropdownMenuSub>
                </>
              )}
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              onSelect={() => {
                if (hasDrafts()) setConfirmLogout(true)
                else void logout()
              }}
            >
              <LogOut />
              {t('shell.logout')}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
    <ConfirmDialog
      open={confirmLogout}
      onOpenChange={setConfirmLogout}
      title={t('shell.logout')}
      confirmLabel={t('shell.logout')}
      destructive
      description={<p>{t('editor.logoutQuestion')}</p>}
      onConfirm={async () => {
        await logout()
      }}
    />
    </>
  )
}
