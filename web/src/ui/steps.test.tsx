import { render, screen } from '@testing-library/react'
import { expect, it } from 'vitest'
import { Steps } from './steps'

it('marks the current step and shows a check for completed steps', () => {
  const { rerender } = render(<Steps step={2} labels={['Address', 'DNS and check']} />)
  expect(screen.getByText('Address').closest('li')).not.toHaveAttribute('aria-current')
  expect(screen.getByText('DNS and check').closest('li')).toHaveAttribute('aria-current', 'step')
  expect(screen.getByText('Address').closest('li')?.querySelector('svg')).toBeTruthy()

  rerender(<Steps step={1} labels={['Address', 'DNS and check']} />)
  expect(screen.getByText('Address').closest('li')).toHaveAttribute('aria-current', 'step')
  expect(screen.getByText('DNS and check').closest('li')?.querySelector('svg')).toBeNull()
})

it('writes out only the current name when there are many steps', () => {
  const labels = ['One', 'Two', 'Three', 'Four', 'Five', 'Six', 'Seven']
  render(<Steps step={3} labels={labels} />)
  expect(screen.getByText('Three')).not.toHaveClass('sr-only')
  for (const label of labels.filter((l) => l !== 'Three')) expect(screen.getByText(label)).toHaveClass('sr-only')
})

it('writes out every name on a wide screen with up to five steps', () => {
  render(<Steps step={2} labels={['One', 'Two', 'Three', 'Four', 'Five']} />)
  expect(screen.getByText('One')).not.toHaveClass('sr-only')
  expect(screen.getByText('One')).toHaveClass('max-sm:sr-only')
})
