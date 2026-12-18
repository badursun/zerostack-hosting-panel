import { expect, it } from 'vitest'
import { bareDomain, validDomain } from './domain'

it('reduces a pasted address to its domain', () => {
  for (const text of ['Example.com', ' https://example.com/a?b#c ', 'http://EXAMPLE.com:8080', 'example.com.']) expect(bareDomain(text), text).toBe('example.com')
})

it('knows what can be a domain', () => {
  for (const ok of ['example.com', 'a.b.example.co.uk', 'örnek.com', 'x1-y.example']) expect(validDomain(ok), ok).toBe(true)
  for (const bad of ['', 'localhost', 'a b.com', '-a.com', 'a-.com', 'a..com', `${'a'.repeat(64)}.com`]) expect(validDomain(bad), bad).toBe(false)
})
