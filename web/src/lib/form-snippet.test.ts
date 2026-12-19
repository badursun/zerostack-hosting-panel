import { describe, expect, it } from 'vitest'
import enGuide from '../../../deploy/guides/contact-form.md?raw'
import trGuide from '../../../deploy/guides/contact-form.tr.md?raw'
import { CONTACT_FORM_SNIPPETS, contactFormSnippet } from './form-snippet'

describe('contact form snippet', () => {
  it('matches the guide in English and Turkish', () => {
    expect(enGuide).toContain(CONTACT_FORM_SNIPPETS.en)
    expect(trGuide).toContain(CONTACT_FORM_SNIPPETS.tr)
    expect(contactFormSnippet('en')).toBe(CONTACT_FORM_SNIPPETS.en)
    expect(contactFormSnippet('tr')).toBe(CONTACT_FORM_SNIPPETS.tr)
  })
})
