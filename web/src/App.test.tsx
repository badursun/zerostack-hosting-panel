import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { App } from './App'
import { I18nProvider } from './i18n/provider'

describe('App shell', () => {
  it('switches language', async () => {
    localStorage.clear()
    render(
      <I18nProvider>
        <App />
      </I18nProvider>,
    )
    fireEvent.click(screen.getByRole('button', { name: 'Türkçe' }))
    expect(await screen.findByText(/Yönetim paneli hazırlanıyor/)).toBeInTheDocument()
    expect(document.documentElement.lang).toBe('tr')
  })
})
