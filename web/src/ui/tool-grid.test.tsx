import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { Globe } from 'lucide-react'
import { expect, it, vi } from 'vitest'
import { TooltipProvider } from '@/components/ui/tooltip'
import { ToolCell, ToolGrid } from './tool-grid'

function renderCell(onClick = vi.fn()) {
  render(
    <TooltipProvider delayDuration={0}>
      <ToolGrid title="Hosting">
        <ToolCell icon={Globe} title="Domains" hint="Change addresses and SSL" value="Expires in 3 days" valueKind="warn" onClick={onClick} />
      </ToolGrid>
    </TooltipProvider>,
  )
  return onClick
}

it('shows a title and one value, and gives the hint as the description', () => {
  const onClick = renderCell()
  const button = screen.getByRole('button', { name: 'Domains Expires in 3 days' })
  expect(button).toHaveAccessibleDescription('Change addresses and SSL')
  expect(screen.getByRole('region', { name: 'Hosting' })).toContainElement(button)
  fireEvent.click(button)
  expect(onClick).toHaveBeenCalledOnce()
})

it('opens the hint on keyboard focus', async () => {
  // jsdom has no ResizeObserver; Radix measures the tooltip with it.
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  renderCell()
  const button = screen.getByRole('button', { name: /^Domains/ })
  await act(async () => button.focus())
  // The visible bubble; screen readers already have the same text as the description.
  await waitFor(() => expect(document.querySelector('[data-slot="tooltip-content"]')).toHaveTextContent('Change addresses and SSL'))
  vi.unstubAllGlobals()
})
