import { afterEach, expect, it } from 'vitest'
import { clearAllDrafts, clearEditorDraft, getEditorDraft, hasDrafts, setEditorDraft } from './drafts'

afterEach(() => clearAllDrafts())

it('keeps an editor draft in tab memory only', () => {
  localStorage.clear()
  sessionStorage.clear()
  setEditorDraft('site', '/index.html', { content: 'draft', etag: 'etag-1' })
  expect(getEditorDraft('site', '/index.html')).toEqual({ content: 'draft', etag: 'etag-1' })
  expect(hasDrafts()).toBe(true)
  expect(localStorage.length).toBe(0)
  expect(sessionStorage.length).toBe(0)
  clearEditorDraft('site', '/index.html')
  expect(hasDrafts()).toBe(false)
})

it('explicit sign-out discards every draft', () => {
  setEditorDraft('a', '/one.html', { content: 'one', etag: '' })
  setEditorDraft('b', '/two.html', { content: 'two', etag: '' })
  clearAllDrafts()
  expect(getEditorDraft('a', '/one.html')).toBeUndefined()
  expect(hasDrafts()).toBe(false)
})
