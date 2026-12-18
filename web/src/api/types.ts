export type Domain = {
  name: string
  display: string
  primary: boolean
  redirect: boolean
  proxy_state: string
  tls_state: string
  dns_state?: string
  dns_detail?: string
  tls_expires_at?: number
  tls_issuer?: string
  checked_at?: number
  last_error?: string
}

export type Site = {
  id: string
  name: string
  state: 'active' | 'suspended'
  opens_on: string
  expires_on: string
  renewal: 'ok' | 'due_soon' | 'expired'
  days_left: number
  generation: number
  domains: Domain[]
  created_at: number
  updated_at: number
}

export type Report = {
  files: number
  bytes: number
  skipped: Record<string, string[]>
  skipped_total: number
  root?: string
}

export type FileInfo = {
  path: string
  size: number
  type: string
  mtime: string
  etag: string
  editable: boolean
}

export type Listing = { files: FileInfo[]; dirs: string[] }

export type Redirect = { from: string; to: string; code: 301 | 308 }

export type AuditEntry = {
  id: number
  at: string
  actor: string
  ip: string
  action: string
  target: string
  result: string
  details: Record<string, unknown>
}

export type SessionView = {
  created_at: string
  last_seen: string
  expires_at: string
  ip: string
  user_agent: string
  current: boolean
}

export type Release = {
  generation: number
  reason: string
  source: string
  files: number
  bytes: number
  fingerprint: string
  created_at: string
  current: boolean
  available: boolean
}

export type GitSource = {
  configured: boolean
  repo: string
  branch: string
  subdir: string
  auto_deploy: boolean
  ssh: boolean
  account_id?: string
  public_key?: string
  webhook_url: string
  webhook_ready: boolean
  last_commit?: string
  last_deploy_at?: string
  last_error?: string
}

export type GitAccount = { id: string; provider: 'github' | 'gitlab'; host: string; login: string; sites: number; created_at: number }

export type GitRepo = { full_name: string; url: string; private: boolean; default_branch: string }

/** How this installation is set up (read-only). */
export type SystemInfo = {
  version: string
  proxy: 'caddy' | 'traefik' | 'none'
  public_ips: string[]
  panel_host: string
  preview_host: string
  domain_checks: boolean
  max_upload: number
}

export type BackupStorage = { endpoint: string; region: string; bucket: string; prefix: string; access_key: string }

export type BackupRun = {
  id: number
  trigger: 'schedule' | 'manual'
  state: 'running' | 'done' | 'failed' | 'interrupted'
  started_at: number
  finished_at?: number
  sites: number
  uploaded: number
  uploaded_bytes: number
  errors: { site: string; name: string; code: string; detail: string }[]
}

export type BackupOverview = {
  configured: boolean
  source: '' | 'env' | 'panel'
  storage?: BackupStorage
  storage_error?: string
  time: string
  keep: number
  runs: BackupRun[]
  snapshots: string[]
}

export type BackupRunsPage = { runs: BackupRun[]; next_cursor: string }

export type BackupSite = {
  id: string
  name: string
  state: Site['state']
  expires_on: string
  domains: { name: string; primary: boolean; redirect: boolean }[]
  files: number
  bytes: number
  exists: boolean
  same_content: boolean
  redirects_differ: boolean
  current?: Site
  conflicts: string[]
}

export type BackupSnapshot = { id: string; created_at: string; sites: BackupSite[] }

export type RestoreResult = { site: string; name: string; ok: boolean; error?: string }

export type AuditQuery = {
  cursor?: string
  limit?: number
  from?: string
  to?: string
  action?: string
  result?: string
  site?: string
  q?: string
}

export type AuditPage = { entries: AuditEntry[]; next_cursor?: string | null }

export type AuditSettings = {
  retention_days: number
  allowed_days: number[]
  source: 'env' | 'panel'
  without_storage: 'keep' | 'delete'
  archive: { configured: boolean }
  env_retention_days?: number
  waiting?: number
}

export type AuditArchive = { name: string; month: string; first_id: number; last_id: number; size: number; modified: string }

export type MailProvider = 'smtp' | 'resend'
export type MailOutcome = 'accepted' | 'rejected' | 'transient' | 'timeout'

export type MailSettings = {
  primary: '' | MailProvider
  fallback_enabled: boolean
  digest_enabled: boolean
  recipients: string[]
  retention_days: number
  language: string
  smtp: {
    configured: boolean
    host: string
    port: number
    username: string
    tls: 'starttls' | 'tls' | 'none'
    from: string
    password_set: boolean
    password_hint: string
  }
  resend: { configured: boolean; from: string; api_key_set: boolean; api_key_hint: string }
}

export type MailTestResult = { outcome: MailOutcome; provider: MailProvider; error?: string }

export type MailLogPage = { entries: MailLogEntry[]; next_cursor: string }

export type MailLogEntry = {
  id: number
  started_at: number
  provider: MailProvider
  attempt_no: number
  outcome?: MailOutcome
  error?: string
  recipient: string
  subject: string
  site_name?: string
}

export type SiteNotifications = {
  events: {
    id: number
    threshold: '30' | '7' | '1' | 'expired'
    state: 'pending' | 'skipped' | 'digested'
    created_at: number
    period_expires_on: string
    messages: { id: number; recipient: string; state: 'queued' | 'sending' | 'sent' | 'failed' | 'uncertain' }[]
  }[]
}

export type CloudflareAccount = {
  id: string
  label: string
  token_hint: string
  token_expires_on?: number
  created_at: number
}

/** A domain of a connected account that no site uses yet. */
export type CloudflareFreeZone = { name: string; status: string; account_label: string }
export type CloudflareZones = { zones: CloudflareFreeZone[]; names: string[]; in_use: number; account_problems: CloudflareAccountProblem[] }

export type CloudflareDomainStatus = {
  domain: string
  zone_found: boolean
  zone_id?: string
  zone_name?: string
  account_id?: string
  account_label?: string
  proxied: boolean | null
  ssl_mode: 'flexible' | 'full' | 'strict' | 'off' | 'unknown' | string
  warnings: string[]
}

export type CloudflareLastPurge = { at: number; status: 'accepted' | 'failed' | string; error?: string }

export type CloudflareAccountProblem = { account_id: string; account_label: string; error: string }

export type CloudflareOriginCertificate = {
  hosts: string[]
  uncovered: string[]
  expires_at: number
  created_at: number
  renew_error?: string
}

export type CloudflareSiteStatus = {
  configured: boolean
  auto_purge: boolean
  domains: CloudflareDomainStatus[]
  missing_permissions: string[]
  account_problems: CloudflareAccountProblem[]
  last_purge?: CloudflareLastPurge
  certificate_available: boolean
  certificate?: CloudflareOriginCertificate
}

export type CloudflarePurgeZone = {
  zone_id: string
  zone_name: string
  account_id?: string
  hosts: string[]
  accepted: boolean
  error?: string
}

export type CloudflarePurgeResult = {
  zones: CloudflarePurgeZone[]
  unmatched: string[]
  account_problems: CloudflareAccountProblem[]
  error?: string
}

export type CloudflareDnsRecord = {
  id?: string
  type: string
  name: string
  content: string
  ttl: number
  proxied: boolean
}

export type CloudflareDnsZone = { id: string; name: string; account_id: string; account_label: string }

export type CloudflareDnsChange = {
  op: 'create' | 'update' | 'delete' | string
  record_id?: string
  type: string
  name: string
  old?: CloudflareDnsRecord
  new?: CloudflareDnsRecord
}

export type CloudflareDnsPreview = {
  domain: string
  zone: CloudflareDnsZone
  current: CloudflareDnsRecord[]
  desired: CloudflareDnsRecord[]
  changes: CloudflareDnsChange[]
  has_changes: boolean
  confirm: string
}

export type CloudflareDnsApplyResult = {
  domain: string
  zone: CloudflareDnsZone
  changed: boolean
  applied: CloudflareDnsChange[]
}
