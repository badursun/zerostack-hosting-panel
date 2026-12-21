import { describe, expect, it } from 'vitest'
import { ApiError } from '@/api/client'
import en from '@/locales/en.json'
import tr from '@/locales/tr.json'
import { errorMessage } from './errors'
import { createTranslator, type Catalog } from './i18n'

describe('upload limit error', () => {
  it('names the file size and the limit in English', () => {
    const t = createTranslator('en', en as Catalog)
    const msg = errorMessage(t, new ApiError(413, 'upload.too_large', { max: 2 * 1024 * 1024, size: 3 * 1024 * 1024 }))
    expect(msg).toContain('3 MB')
    expect(msg).toContain('2 MB')
    expect(msg).toContain('limit')
  })

  it('names the file size and the limit in Turkish', () => {
    const t = createTranslator('tr', tr as Catalog)
    const msg = errorMessage(t, new ApiError(413, 'upload.too_large', { max: 512 * 1024 * 1024, size: 513 * 1024 * 1024 }))
    expect(msg).toContain('513 MB')
    expect(msg).toContain('512 MB')
    expect(msg).toContain('sınır')
  })

  it('still mentions the limit when only the server limit is known', () => {
    const t = createTranslator('en', en as Catalog)
    const msg = errorMessage(t, new ApiError(413, 'upload.too_large', { max: 1024 * 1024 }))
    expect(msg).toContain('1 MB')
    expect(msg).toContain('limit')
  })
})
