import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it } from 'vitest'
import { Breadcrumb } from '@/components/ui/breadcrumb'
import { Sidebar, SidebarProvider, SidebarRail, SidebarTrigger } from '@/components/ui/sidebar'
import { I18nProvider } from '@/i18n/provider'

const width = window.innerWidth
beforeEach(() => {
  localStorage.setItem('zerostack.language', 'tr')
})
afterEach(() => {
  Object.defineProperty(window, 'innerWidth', { configurable: true, value: width })
})

it('localizes the breadcrumb, sidebar trigger and rail names in Turkish', async () => {
  render(
    <I18nProvider>
      <SidebarProvider>
        <SidebarTrigger />
        <SidebarRail />
        <Breadcrumb />
      </SidebarProvider>
    </I18nProvider>,
  )
  expect(await screen.findByRole('navigation', { name: 'Sayfa yolu' })).toBeInTheDocument()
  const toggles = await screen.findAllByRole('button', { name: 'Kenar çubuğunu aç/kapat' })
  expect(toggles).toHaveLength(2)
  expect(toggles[1]).toHaveAttribute('title', 'Kenar çubuğunu aç/kapat')
})

it('localizes the mobile sidebar dialog name and description in Turkish', async () => {
  Object.defineProperty(window, 'innerWidth', { configurable: true, value: 500 })
  render(
    <I18nProvider>
      <SidebarProvider>
        <Sidebar collapsible="icon" variant="inset">
          <span>İçerik</span>
        </Sidebar>
        <SidebarTrigger />
      </SidebarProvider>
    </I18nProvider>,
  )
  const trigger = await screen.findByRole('button', { name: 'Kenar çubuğunu aç/kapat' })
  fireEvent.click(trigger)
  const dialog = await screen.findByRole('dialog', { name: 'Kenar çubuğu' })
  expect(dialog).toHaveAccessibleDescription('Mobil kenar çubuğunu gösterir.')
})
