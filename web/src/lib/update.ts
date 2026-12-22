import { ApiError } from '@/api/client'
import type { UpdateInfo } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { MessageKey, Translate } from '@/i18n/i18n'

/** The exact command for installations that update by pulling the container image. */
export const UPDATE_IMAGE_COMMAND = 'docker compose pull && docker compose up -d'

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

