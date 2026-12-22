import type { UpdateInfo, UpdateRelease } from '@/api/types'

export function updateRelease(patch: Partial<UpdateRelease> = {}): UpdateRelease {
  return {
    version: 'v0.2.0',
    changelog: '## Release notes\n\nFixed **things**.\n\n- one\n- two',
    published_at: '2026-12-10T10:00:00Z',
    asset_size: 1024 * 1024,
    min_updatable_from: 'v0.1.0',
    schema_version: 16,
    ...patch,
  }
}

export function updateInfo(patch: Partial<UpdateInfo> = {}): UpdateInfo {
  return {
    mode: 'in-app',
    version: 'v0.1.0',
    image_version: 'v0.1.0',
    platform: 'linux/amd64',
    supported: true,
    reason: '',
    can_apply: true,
    prereleases: false,
    checked_at: Date.parse('2026-12-18T10:00:00Z'),
    check_error: '',
    available: false,
    available_reason: 'update.not_newer',
    release: updateRelease(),
    trial: false,
    blocked: [],
    rollback: { available: false, version: '', snapshot: '' },
    job: { id: 0, state: '', version: '', error: '' },
    ...patch,
  }
}

export const AVAILABLE = updateInfo({ available: true, available_reason: '' })
