import { ApiError } from '@/api/client'
import type { UpdateInfo } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { MessageKey, Translate } from '@/i18n/i18n'

/**
 * The exact commands for an installation that updates from the container image: the installer
 * pins ZEROSTACK_IMAGE to a digest, so pulling alone changes nothing until the digest is read
 * from the target release's IMAGE_DIGEST asset and written to .env.
 */
export function updateImageCommand(version: string): string {
  const tag = /^v\d+\.\d+\.\d+(?:-rc\.\d+)?$/.test(version) ? version : 'vX.Y.Z'
  return [
    `TAG=${tag}`,
    'digest=$(curl -fsSL --proto \'=https\' --proto-redir \'=https\' "https://github.com/badursun/zerostack-hosting-panel/releases/download/$TAG/IMAGE_DIGEST")',
    'case "$digest" in sha256:*) ;; *) echo "invalid IMAGE_DIGEST" >&2; exit 1 ;; esac',
    'hex=${digest#sha256:}',
    'case "$hex" in ""|*[!0-9a-f]*) echo "invalid IMAGE_DIGEST" >&2; exit 1 ;; esac',
    '[ "${#hex}" -eq 64 ] || { echo "invalid IMAGE_DIGEST" >&2; exit 1; }',
    'cp .env .env.bak',
    'sed -i "s|^ZEROSTACK_IMAGE=.*|ZEROSTACK_IMAGE=ghcr.io/badursun/zerostack@$digest|" .env',
    'docker compose pull control origin',
    'docker compose up -d control origin',
  ].join('\n')
}

/** Translates an update error or job code; unknown codes fall back to the generic message. */
export function updateCodeText(t: Translate, code: string): string {
  if (!code) return t('errors.generic')
  const key = `errors.${code}` as MessageKey
  const text = t(key)
  return text === key ? t('errors.generic') : text
}

/** Translates an API error from an update action, with readable context for conflicts. */
export function updateErrorText(t: Translate, err: unknown): string {
  if (err instanceof ApiError) {
    if (err.code === 'update.conflict') {
      const kind = String(err.params.kind ?? '')
      if (kind === 'backup') return t('update.conflictBackup')
      if (kind === 'git.deploy') return t('update.conflictDeploy')
      if (kind === 'restore') return t('update.conflictRestore')
    }
  }
  return errorMessage(t, err)
}

/** Why there is no offered update: a failed check first, otherwise the checked release's reason. */
export function updateUnavailableText(t: Translate, info: UpdateInfo): string {
  if (info.check_error) return updateCodeText(t, info.check_error)
  switch (info.available_reason) {
    case 'update.not_newer':
      return t('update.reason.notNewer')
    case 'update.prerelease':
      return t('update.reason.prerelease')
    case 'update.too_old':
      return t('update.reason.tooOld', {
        version: info.release.version,
        min: info.release.min_updatable_from,
      })
    case 'update.no_asset':
      return t('update.reason.noAsset', { platform: info.platform })
    case 'update.blocked':
      return t('update.reason.blocked', { version: info.release.version })
    default:
      return info.available_reason ? updateCodeText(t, info.available_reason) : ''
  }
}

/** Why this build or installation cannot check or install updates. */
export function updateSupportText(t: Translate, reason: string): string {
  return updateCodeText(t, reason || 'update.unsupported')
}


type ReleaseVersion = { major: number; minor: number; patch: number; rc: number | null }

function parseReleaseVersion(value: string): ReleaseVersion | null {
  const m = /^v?(\d+)\.(\d+)\.(\d+)(?:-rc\.(\d+))?$/.exec(value.trim())
  if (!m) return null
  return { major: Number(m[1]), minor: Number(m[2]), patch: Number(m[3]), rc: m[4] === undefined ? null : Number(m[4]) }
}

function compareReleaseVersions(a: ReleaseVersion, b: ReleaseVersion): number {
  if (a.major !== b.major) return a.major - b.major
  if (a.minor !== b.minor) return a.minor - b.minor
  if (a.patch !== b.patch) return a.patch - b.patch
  if (a.rc === null && b.rc === null) return 0
  if (a.rc === null) return 1
  if (b.rc === null) return -1
  return a.rc - b.rc
}

/**
 * The parts of the signed release notes that apply to an installation: only sections of
 * versions newer than the installed one up to the offered release. Notes without version
 * sections (older releases and plain rehearsal text) are shown as they are.
 */
export function changelogFor(changelog: string, from: string, to: string): string {
  const sections: { version: ReleaseVersion; lines: string[] }[] = []
  let current: { version: ReleaseVersion; lines: string[] } | null = null
  for (const line of changelog.split(/\r?\n/)) {
    const heading = /^## \[([^\]]+)\](.*)$/.exec(line)
    if (heading) {
      const label = heading[1]!.trim()
      const version = label === 'Unreleased' ? parseReleaseVersion(to) : parseReleaseVersion(label)
      if (!version) return changelog.trim()
      current = {
        version,
        lines: [label === 'Unreleased' ? line.replace(/^## \[[^\]]+\]/, `## [${to.replace(/^v/, '')}]`) : line],
      }
      sections.push(current)
    } else if (current) {
      current.lines.push(line)
    }
  }
  if (sections.length === 0) return changelog.trim()
  const fromVersion = parseReleaseVersion(from)
  const toVersion = parseReleaseVersion(to)
  if (!fromVersion || !toVersion) return changelog.trim()
  return sections
    .filter((s) => compareReleaseVersions(s.version, fromVersion) > 0 && compareReleaseVersions(s.version, toVersion) <= 0)
    .map((s) => s.lines.join('\n').trim())
    .filter(Boolean)
    .join('\n\n')
}

export type NotesSummary = { title: string; text: string }

const MAX_NAMES = 6

/**
 * A few lines for the update page; the full notes open in a sheet. Per release section, its
 * opening paragraph; without one, the bold names of its top-level items ("Site agent, AI
 * providers, …"); without those, its first item. Markdown inline formatting is kept.
 */
export function changelogSummary(notes: string): NotesSummary[] {
  type Part = NotesSummary & { intro: string[]; introOver: boolean; names: string[]; first: string }
  const parts: Part[] = []
  let part: Part | null = null
  const begin = (title: string): Part => {
    const next: Part = { title, text: '', intro: [], introOver: false, names: [], first: '' }
    parts.push(next)
    return next
  }
  for (const line of notes.split(/\r?\n/)) {
    const heading = /^##\s+(.+)$/.exec(line)
    if (heading) {
      part = begin(heading[1]!.replace(/^\[([^\]]+)\].*$/, '$1').trim())
      continue
    }
    const p: Part = part ?? (part = begin(''))
    const item = /^[-*+]\s+(.+)$/.exec(line)
    if (item) {
      p.introOver = true
      const text = item[1]!.trim()
      if (!p.first) p.first = text
      const name = /^\*\*(.+?)\*\*/.exec(text)
      if (name) p.names.push(name[1]!)
      continue
    }
    if (!line.trim()) {
      if (p.intro.length > 0) p.introOver = true
      continue
    }
    if (/^\s/.test(line) || /^(#|```|>|\d+[.)]\s)/.test(line) || /^(-{3,}|\*{3,}|_{3,})\s*$/.test(line)) {
      p.introOver = true
      continue
    }
    if (!p.introOver) p.intro.push(line.trim())
  }
  return parts
    .map(({ title, intro, names, first }) => {
      let text = intro.join(' ')
      if (!text && names.length > 0) text = names.slice(0, MAX_NAMES).join(', ') + (names.length > MAX_NAMES ? ', …' : '')
      if (!text) text = first
      return { title, text }
    })
    .filter((s) => s.text)
}
