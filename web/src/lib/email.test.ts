import { expect, it } from 'vitest'
import { isEmail, isSender, splitEmails, suggestEmail } from './email'

// Built from parts: the repository holds no addresses outside example.com.
const at = (domain: string, local = 'a') => [local, domain].join('@')

it('accepts addresses and refuses what cannot be one', () => {
  for (const ok of [at('example.com'), at('mail.example.com', 'a.b+c'), at('örnek.com', 'ş')]) expect(isEmail(ok), ok).toBe(true)
  const domains = ['', 'b', 'b.', '.com', 'b..com', '-b.com', '@b.com', 'b.com,']
  const locals = ['', '.a', 'a.', 'a..b', 'a b']
  for (const bad of ['', 'a', ...domains.map((d) => at(d)), ...locals.map((l) => at('example.com', l))]) expect(isEmail(bad), bad).toBe(false)
  expect(isSender(`Panel <${at('example.com')}>`)).toBe(true)
  expect(isSender(`Panel <${at('example')}>`)).toBe(false)
  expect(isSender(`Panel ${at('example.com')}`)).toBe(false)
})

it('splits pasted lists and finds typing mistakes', () => {
  const [a, b, c, d] = ['a', 'b', 'c', 'd'].map((l) => at('example.com', l))
  expect(splitEmails(`${a}, ${b};${c}\n<${d}> `)).toEqual([a, b, c, d])
  for (const typo of ['gmial.com', 'gmail.co', 'gmal.com', 'gmaill.com', 'gmail.con']) expect(suggestEmail(at(typo)), typo).toBe(at('gmail.com'))
  for (const fine of ['gmail.com', 'ymail.com', 'example.com', 'mail.com']) expect(suggestEmail(at(fine)), fine).toBeUndefined()
})
