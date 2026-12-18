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
