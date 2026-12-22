/** What a token for the panel needs. `group` and `level` are the words of Cloudflare's own form, in
 * whatever language the panel is. `link` is what its prefilled form understands; it has no word for
 * the others, which are added by hand. Checked against Cloudflare's API documentation (2026-12-22):
 * Turnstile is an account-level permission (Turnstile Edit/Write); the widget API accepts it.
 * Cloudflare's user-token template URL accepts only user permission short keys and silently drops
 * unmatched entries, so Account permissions such as Turnstile are never in `link`. */
export const TOKEN_PERMISSIONS = [
  { name: 'zone_read', group: 'Zone', level: 'Read', link: { key: 'zone', type: 'read' } },
  { name: 'ssl_read', group: 'Zone Settings', level: 'Read', link: { key: 'zone_settings', type: 'read' } },
  { name: 'dns_write', group: 'DNS', level: 'Edit', link: { key: 'dns', type: 'edit' } },
  { name: 'cache_purge', group: 'Cache Purge', level: 'Purge', link: { key: 'cache', type: 'purge' } },
  { name: 'ssl_edit', group: 'SSL and Certificates', level: 'Edit', optional: true, link: { key: 'ssl_and_certificates', type: 'edit' } },
  { name: 'config_edit', group: 'Config Rules', level: 'Edit', optional: true },
  { name: 'bot_edit', group: 'Bot Management', level: 'Edit', optional: true },
  { name: 'turnstile_edit', group: 'Turnstile', level: 'Edit', optional: true },
] as const satisfies readonly { name: string; group: string; level: string; optional?: boolean; link?: { key: string; type: string } }[]

export type TokenPermission = (typeof TOKEN_PERMISSIONS)[number]

/** Cloudflare asks for Turnstile under the Account section, not Zone. */
export function permissionScope(p: TokenPermission): 'zone' | 'account' {
  return p.name === 'turnstile_edit' ? 'account' : 'zone'
}

/** Where tokens are listed and edited. */
export const TOKENS_URL = 'https://dash.cloudflare.com/profile/api-tokens'

/** Opens Cloudflare's form for a new token with the Zone permissions it can pre-fill by short key
 * (developers.cloudflare.com/fundamentals/api/how-to/account-owned-token-template). Account
 * permissions such as Turnstile cannot be addressed this way and are added through the guide's
 * “Add more” → “Account” step. */
export function tokenLink(): string {
  const keys = TOKEN_PERMISSIONS.flatMap((p) => ('link' in p ? [p.link] : []))
  const query = { permissionGroupKeys: JSON.stringify(keys), accountId: '*', zoneId: 'all', name: 'ZeroStack' }
  // Spaces and the like must be %20, not "+".
  return `${TOKENS_URL}?${Object.entries(query)
    .map(([k, v]) => `${k}=${encodeURIComponent(v)}`)
    .join('&')}`
}
