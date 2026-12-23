import { fireEvent, render, screen } from '@testing-library/react'
import { Globe } from 'lucide-react'
import { expect, it, vi } from 'vitest'
import { ToolCell, ToolGrid } from './tool-grid'

function renderCell(onClick = vi.fn()) {
  render(
    <ToolGrid title="Hosting">
      <ToolCell icon={Globe} title="Domains" hint="Change addresses and SSL" value="Expires in 3 days" valueKind="warn" onClick={onClick} />
    </ToolGrid>,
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

it('keeps the hint out of the way of clicks', () => {
  renderCell()
  const hint = screen.getByRole('tooltip', { hidden: true })
  expect(hint).toHaveTextContent('Change addresses and SSL')
  expect(hint).toHaveClass('pointer-events-none')
})

it('never cuts the title; a long value gives way instead', () => {
  renderCell()
  const title = screen.getByText('Domains')
  expect(title).not.toHaveClass('truncate')
  expect(screen.getByText('Expires in 3 days')).toHaveClass('truncate')
})
