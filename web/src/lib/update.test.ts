import { expect, it } from 'vitest'
import en from '@/locales/en.json'
import { ApiError } from '@/api/client'
import { createTranslator, type Catalog } from '@/i18n/i18n'
import { updateInfo, updateRelease } from '@/test/update-fixtures'
import { updateCodeText, updateErrorText, updateSupportText, updateUnavailableText } from './update'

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
