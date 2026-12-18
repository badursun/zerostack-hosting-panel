const address = /^[^\s@<>(),;:"\\[\]]+@(?:[\p{L}\p{N}](?:[\p{L}\p{N}-]*[\p{L}\p{N}])?\.)+[\p{L}]{2,}$/u

export function isEmail(s: string): boolean {
  const local = s.split('@')[0] ?? ''
  return s.length <= 254 && address.test(s) && !local.startsWith('.') && !local.endsWith('.') && !local.includes('..')
}

/** A bare address or "Name <address>", as a sender may be written. */
export function isSender(s: string): boolean {
  const named = /^[^<>\r\n]*<([^<>]+)>$/.exec(s.trim())
  return isEmail(named?.[1] ?? s.trim())
}

/** Splits typed or pasted text into addresses; "Name <address>" gives the address. */
export function splitEmails(text: string): string[] {
  return text
    .split(/[\s,;]+/)
    .map((p) => p.replace(/^<|>$/g, ''))
    .filter(Boolean)
}

const common = ['gmail.com', 'hotmail.com', 'outlook.com', 'yahoo.com', 'icloud.com', 'yandex.com']
// Real services whose names are one letter away from a bigger one.
const real = new Set([...common, 'ymail.com', 'mail.com', 'email.com', 'gmx.com'])

/** One letter added, missing or wrong, or two swapped. */
function nearlySame(a: string, b: string): boolean {
  if (a === b || Math.abs(a.length - b.length) > 1) return false
  let i = 0
  while (i < a.length && a[i] === b[i]) i++
  const x = a.slice(i)
  const y = b.slice(i)
  return x.slice(1) === y.slice(1) || x.slice(1) === y || x === y.slice(1) || (x[0] === y[1] && x[1] === y[0] && x.slice(2) === y.slice(2))
}

/** The address that was probably meant ("gmial.com" → "gmail.com"), if any. */
export function suggestEmail(s: string): string | undefined {
  const at = s.lastIndexOf('@')
  const domain = s.slice(at + 1).toLowerCase()
  if (at < 1 || real.has(domain)) return undefined
  const meant = common.find((c) => nearlySame(domain, c))
  return meant && s.slice(0, at + 1) + meant
}
