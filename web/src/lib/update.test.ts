import { expect, it } from 'vitest'
import en from '@/locales/en.json'
import { ApiError } from '@/api/client'
import { createTranslator, type Catalog } from '@/i18n/i18n'
import { updateInfo, updateRelease } from '@/test/update-fixtures'
import { changelogFor, changelogSummary, updateCodeText, updateErrorText, updateSupportText, updateUnavailableText } from './update'

const t = createTranslator('en', en as Catalog)

it('translates update codes and API errors, including conflicts', () => {
  expect(updateCodeText(t, 'update.verify_failed')).toBe(
    'The downloaded update did not match its signature or checksum. Nothing was changed.',
  )
  expect(updateCodeText(t, 'unknown.code')).toBe('Something went wrong. Please try again.')
  expect(updateErrorText(t, new ApiError(409, 'update.conflict', { kind: 'backup' }))).toBe(
    'A backup is running. Wait for it to finish, then try again.',
  )
  expect(updateErrorText(t, new ApiError(409, 'update.conflict', { kind: 'git.deploy' }))).toBe(
    'A deployment is running. Wait for it to finish, then try again.',
  )
  expect(updateErrorText(t, new ApiError(422, 'update.invalid_password'))).toBe('The password is wrong.')
  expect(updateErrorText(t, new ApiError(409, 'update.release_changed', { version: 'v0.3.0' }))).toBe(
    'Another version (v0.3.0) is offered by now. Look at it and confirm again.',
  )
})

it('explains support and unavailable reasons with their details', () => {
  expect(updateSupportText(t, 'update.disabled')).toBe('Updates are turned off on this installation.')
  expect(updateSupportText(t, '')).toBe('In-app updates are not available for this build or platform.')
  expect(updateUnavailableText(t, updateInfo({ available_reason: 'update.not_newer' }))).toBe('You have the newest version.')
  expect(
    updateUnavailableText(
      t,
      updateInfo({
        available_reason: 'update.too_old',
        release: updateRelease({ version: 'v0.3.0', min_updatable_from: 'v0.2.0' }),
      }),
    ),
  ).toBe('This version is too old to update directly to v0.3.0. It needs at least v0.2.0.')
  expect(updateUnavailableText(t, updateInfo({ available_reason: 'update.no_asset', platform: 'linux/arm64' }))).toBe(
    'The new version has no file for linux/arm64.',
  )
  expect(updateUnavailableText(t, updateInfo({ available_reason: 'update.blocked' }))).toBe(
    'Version v0.2.0 did not start before and is not offered again. Wait for a newer release.',
  )
  expect(updateUnavailableText(t, updateInfo({ check_error: 'update.signature_invalid' }))).toBe(
    'The update description is not signed by a trusted key.',
  )
})

it('shows only changelog sections newer than the installed version', () => {
  const log = [
    '## [0.1.0-rc.4]',
    '',
    '### Fixed',
    '- Fourth',
    '',
    '## [0.1.0-rc.3]',
    '',
    '### Fixed',
    '- Third',
    '',
    '## [0.1.0-rc.2] - 2026-12-22',
    '',
    '### Added',
    '- Second',
  ].join('\n')
  expect(changelogFor(log, 'v0.1.0-rc.2', 'v0.1.0-rc.4')).toBe(
    ['## [0.1.0-rc.4]', '', '### Fixed', '- Fourth', '', '## [0.1.0-rc.3]', '', '### Fixed', '- Third'].join('\n'),
  )
  expect(changelogFor(log, 'v0.1.0-rc.3', 'v0.1.0-rc.4')).toContain('Fourth')
  expect(changelogFor(log, 'v0.1.0-rc.3', 'v0.1.0-rc.4')).not.toContain('Third')
  // A section for a version newer than the offered release is not shown either.
  expect(changelogFor(log, 'v0.1.0-rc.1', 'v0.1.0-rc.3')).not.toContain('Fourth')
  // Plain notes and notes without version headings stay intact.
  expect(changelogFor('## Release notes\n\nFixed things.', 'v0.1.0', 'v0.2.0')).toBe('## Release notes\n\nFixed things.')
  expect(changelogFor('## [Unreleased]\n\n- Unversioned', 'v0.1.0', 'v0.2.0')).toBe('## [0.2.0]\n\n- Unversioned')
})

it('summarises release notes: the opening paragraph, else the item names, else the first item', () => {
  const notes = [
    '## [0.3.0] - 2027-01-10',
    '',
    'v0.3.0 makes the panel faster.',
    'It also fixes **two** things.',
    '',
    '### Added',
    '',
    '- **Ignored** because there is an opening paragraph',
    '',
    '## [0.2.1]',
    '',
    '### Fixed',
    '',
    '- **Previews** — open faster.',
    '  - a nested line',
    '- **Forms** — fewer errors.',
    '',
    '## [0.2.0]',
    '',
    '- A plain first item',
    '- A second one',
  ].join('\n')
  expect(changelogSummary(notes)).toEqual([
    { title: '0.3.0', text: 'v0.3.0 makes the panel faster. It also fixes **two** things.' },
    { title: '0.2.1', text: 'Previews, Forms' },
    { title: '0.2.0', text: 'A plain first item' },
  ])
  const many = ['## [1.0.0]', ...Array.from({ length: 8 }, (_, i) => `- **N${i}** x`)].join('\n')
  expect(changelogSummary(many)[0]!.text).toBe('N0, N1, N2, N3, N4, N5, …')
  expect(changelogSummary('Just a sentence.\n\n- item')).toEqual([{ title: '', text: 'Just a sentence.' }])
  expect(changelogSummary('')).toEqual([])
})
