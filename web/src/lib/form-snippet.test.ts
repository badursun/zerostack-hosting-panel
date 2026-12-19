/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { CONTACT_FORM_SNIPPETS, contactFormSnippet } from './form-snippet'

const guide = (file: string) => readFileSync(resolve(process.cwd(), '../deploy/guides', file), 'utf8')

describe('contact form snippet', () => {
  it('matches the guide in English and Turkish', () => {
    expect(guide('contact-form.md')).toContain(CONTACT_FORM_SNIPPETS.en)
    expect(guide('contact-form.tr.md')).toContain(CONTACT_FORM_SNIPPETS.tr)
    expect(contactFormSnippet('en')).toBe(CONTACT_FORM_SNIPPETS.en)
    expect(contactFormSnippet('tr')).toBe(CONTACT_FORM_SNIPPETS.tr)
  })
})
