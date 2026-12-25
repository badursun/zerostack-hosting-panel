import type { Language } from '@/i18n/i18n'

/** Where the guides live in the source repository. The links point at these files; nothing is fetched until a
 * link is clicked. */
export const REPOSITORY_URL = 'https://github.com/badursun/zerostack-hosting-panel'
const GUIDES_DIR = 'deploy/guides'

/** Guides that have a link in the panel, and the file name prefix each uses in deploy/guides. */
export const GUIDE_NAMES = ['contact-form', 'resend', 'smtp', 'cloudflare-token', 'r2-backups', 'mcp-stdio'] as const
export type GuideName = (typeof GUIDE_NAMES)[number]

/** Release tags are vX.Y.Z or vX.Y.Z-rc.N. Edge images, git-describe builds and "dev" are development builds. */
const RELEASE_TAG = /^v\d+\.\d+\.\d+(?:-rc\.\d+)?$/

/** The git ref a guide link uses: the running release's tag, or develop on a development build. */
export function guideRef(version: string | undefined): string {
  return version && RELEASE_TAG.test(version) ? version : 'develop'
}

/** The guide file in deploy/guides for a language: English has no suffix, Turkish ends in .tr.md. */
export function guideFile(name: GuideName, lang: Language): string {
  return `${name}${lang === 'en' ? '' : `.${lang}`}.md`
}

/** The repository page of a guide for the running version and language. */
export function guideUrl(name: GuideName, lang: Language, version?: string): string {
  return `${REPOSITORY_URL}/blob/${guideRef(version)}/${GUIDES_DIR}/${guideFile(name, lang)}`
}

/** A section of the troubleshooting page (deploy/TROUBLESHOOTING.md) on main, where its fixes are kept current for
 * every installed version. */
export function troubleshootingUrl(lang: Language, anchor: string): string {
  return `${REPOSITORY_URL}/blob/main/deploy/TROUBLESHOOTING${lang === 'en' ? '' : `.${lang}`}.md#${anchor}`
}
