import type { HoldingContact, HoldingPage, Site } from '@/api/types'

export type HoldingMode = 'suspended' | 'maintenance'

export function blankHoldingPage(): HoldingPage {
  return { template: 'plain', title: '', text: '' }
}

export function blankHoldingContact(): HoldingContact {
  return { name: '', phone: '', email: '', website: '' }
}

/** Which built-in default words the preview should show while the site is still active:
 * a suspended site previews its suspended page; an active site previews the maintenance page
 * it is about to show. */
export function holdingPreviewMode(state: Site['state']): HoldingMode {
  return state === 'suspended' ? 'suspended' : 'maintenance'
}

function base64url(value: string): string {
  const bytes = new TextEncoder().encode(value)
  let binary = ''
  for (const byte of bytes) binary += String.fromCharCode(byte)
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

/** Same-origin preview URL: the control plane renders the page and returns it as HTML, and the
 * panel shows that document in an iframe. No user HTML reaches the panel document. */
export function holdingPreviewURL(input: { state: HoldingMode; page: HoldingPage; contact_details: HoldingContact }): string {
  return `/api/holding/preview?d=${base64url(JSON.stringify(input))}`
}
