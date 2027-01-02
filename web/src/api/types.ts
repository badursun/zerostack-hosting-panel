export type Domain = {
  name: string
  display: string
  primary: boolean
  redirect: boolean
  /** A registrable name (example.com): the panel offers www.<apex> beside it. */
  apex?: boolean
  proxy_state: string
  tls_state: string
  dns_state?: string
  dns_detail?: string
  dns_propagating_since?: number
  tls_expires_at?: number
  tls_issuer?: string
  tls_edge_state?: string
  tls_edge_error?: string
  tls_edge_deep?: boolean
  tls_edge_zone?: string
  tls_origin_state?: string
  checked_at?: number
  last_error?: string
}

export type Site = {
  id: string
  name: string
  state: 'active' | 'suspended' | 'maintenance'
  maintenance_until?: string
  opens_on: string
  expires_on: string
  renewal: 'ok' | 'due_soon' | 'expired'
  days_left: number
  generation: number
  domains: Domain[]
  owner_email?: string
  owner_notice?: boolean
  created_at: number
  updated_at: number
  details_version?: string
}

export type SiteHealthStatus = 'ok' | 'yellow' | 'red' | 'grey'
export type SiteHealth = { site_id: string; name: string; domain?: string; status: SiteHealthStatus; reason?: string }
export type SiteHealthSummary = {
  total: number
  fine: number
  attention: number
  neutral: number
  paused?: number
  unchecked?: number
  red: number
  yellow: number
}
export type SiteHealthResponse = { summary: SiteHealthSummary; sites: SiteHealth[]; checking: boolean; next_cursor?: string }

export type HoldingLogo = { sha256: string; size: number; type: 'image/png' | 'image/jpeg' | 'image/webp' }
export type HoldingPage = { template: 'plain' | 'logo' | 'contact'; title: string; text: string; logo?: HoldingLogo }
export type HoldingContact = { name: string; phone: string; email: string; website: string }
export type SiteHolding = { use_default: boolean; page: HoldingPage; default_page: HoldingPage; contact_details: HoldingContact; version?: string }
export type PublicPagesSettings = {
  public_pages_language: string
  holding_page: HoldingPage
  contact_details: HoldingContact
  version?: string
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
  version?: string
}

export type GitAccount = { id: string; provider: 'github' | 'gitlab'; host: string; login: string; sites: number; created_at: number }

export type McpScope = 'read' | 'content' | 'publish' | 'lifecycle'
/** An access token for the MCP endpoint (ADR draft: MCP server). The secret is returned once. */
export type McpToken = {
  id: string
  name: string
  scopes: McpScope[]
  /** Empty: every site. */
  sites: string[]
  confirm_publish: boolean
  created_at: number
  /** null: never expires. */
  expires_at: number | null
  last_used_at: number | null
  last_used_ip: string
  hint: string
  state: 'active' | 'expired'
}
export type McpTokens = { endpoint: string; tokens: McpToken[] }
export type McpTokenCreated = { token: McpToken; secret: string; endpoint: string }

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

/** One thing the server should have; `state` says which text is shown. */
export type ServerCheck = {
  id: string
  status: 'ok' | 'warn' | 'bad'
  state: string
  params: Record<string, string | number>
  note?: string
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
  /** Restore points whose manifest does not open with the current key (made before a key change). */
  snapshots_other_key?: string[]
  storage_version?: string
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
  health_daily_enabled: boolean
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
  version?: string
}

export type MailTestResult = { outcome: MailOutcome; provider: MailProvider; reason?: string; error?: string }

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

export type CloudflarePermissionStatus = 'ok' | 'missing' | 'readable' | 'unknown'
export type CloudflarePermission = { name: string; status: CloudflarePermissionStatus; error?: string }
/** The start of a check; the other permissions are tried one by one. */
export type CloudflareTokenCheck = {
  zone_id: string
  zone: string
  account_id?: string
  zones: number
  zone_read: CloudflarePermission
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
  record_updated_at?: number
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
  modified_on?: string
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

export type CloudflareAttackDomainStatus = { domain: string; proxied: boolean | null }

export type CloudflareAttackZoneStatus = {
  zone_id: string
  zone_name: string
  account_id: string
  account_label: string
  domains: CloudflareAttackDomainStatus[]
  enabled: boolean
  effective: boolean
  enabled_at: number
  old_security_level: string
  zone_security_level: string
}

export type CloudflareAttackStatus = {
  available: boolean
  reason: string
  missing_permission: string
  enabled: boolean
  partial: boolean
  effective: boolean
  enabled_at: number
  zones: CloudflareAttackZoneStatus[]
  unmatched_domains: string[]
}

export type CloudflareBotZoneSite = { id: string; name: string; domains: string[] }

export type CloudflareBotStatus = {
  available: boolean
  reason: string
  missing_permission: string
  zone_id: string
  zone_name: string
  account_id: string
  account_label: string
  plan: string
  enabled: boolean
  enabled_externally: boolean
  managed_by_us: boolean
  enabled_at: number
  zone_sites: CloudflareBotZoneSite[]
  panel_affected: boolean
  panel_host: string
}

export type CloudflareBotFieldChange = { field: string; old: unknown; new: unknown }
export type CloudflareBotSkippedField = { field: string; current: unknown; restore_to: unknown }

export type CloudflareBotPreview = {
  enabled: boolean
  available: boolean
  reason: string
  missing_permission: string
  zone_id: string
  zone_name: string
  account_id: string
  account_label: string
  plan: string
  current_enabled: boolean
  enabled_externally: boolean
  managed_by_us: boolean
  zone_sites: CloudflareBotZoneSite[]
  panel_affected: boolean
  panel_host: string
  changes: CloudflareBotFieldChange[]
  skipped: CloudflareBotSkippedField[]
  confirm: string
}

export type CloudflareBotApplyResult = {
  requested: boolean
  enabled: boolean
  changed: boolean
  zone_id: string
  zone_name: string
  account_id: string
  account_label: string
  plan: string
  zone_sites: CloudflareBotZoneSite[]
  panel_affected: boolean
  panel_host: string
  managed_by_us: boolean
  enabled_externally: boolean
  changes: CloudflareBotFieldChange[]
  skipped: CloudflareBotSkippedField[]
}

export type CloudflareProtection = {
  configured: boolean
  optional_missing_permissions: string[]
  attack: CloudflareAttackStatus
  bot: CloudflareBotStatus
}

export type PerformanceAnalysis = {
  files: number
  source_bytes: number
  transfer_bytes: number
  savings_bytes: number
  immutable_files: number
  revalidate_files: number
  /** Missing in answers of older versions. */
  kinds?: { kind: string; files: number; bytes: number; transfer: number }[]
  heaviest_pages?: { path: string; files: number; transfer: number }[]
  unnamed_files?: { path: string; size: number; type?: string }[]
  compressible_without_derivatives: { path: string; size: number; type: string; reason: 'too_small' | 'too_large' | 'not_smaller' | string }[]
  unfingerprinted_assets: { path: string; size: number; type?: string }[]
  large_files: { path: string; size: number; type?: string }[]
  large_images: { path: string; size: number; type?: string }[]
  oversized_images: { path: string; size: number; width: number; height: number }[]
  missing_references: { from: string; target: string; path: string }[]
  /** Known form paths used by a page while forms are off for the site. Absent in older results. */
  forms_disabled?: { from: string; target: string; path: string }[]
  /** The file exists in another spelling of upper and lower case; visitors are redirected. Absent in older results. */
  case_links?: { from: string; target: string; actual: string }[]
  /** Text files in another encoding than UTF-8, and pages that say UTF-8 but are not. Absent in older results. */
  encodings?: { path: string; encoding: string }[]
  wrong_charset?: string[]
  missing_charset: string[]
  /** Addresses with both x.html (served at /x) and x/index.html (served at /x/). Absent in older results. */
  double_pages?: { path: string; html: string; index: string }[]
  mixed_content: { from: string; url: string }[]
  absolute_links: { from: string; url: string; host: string; self: boolean }[]
  asp_links: { from: string; target: string; path: string }[]
  references_scanned?: number
  reference_scan_limited?: boolean
  /** Files whose content could not be parsed and were left out of the findings. */
  skipped?: { path: string; reason: string }[]
}

export type PerformanceOptimization = {
  generation: number
  files: number
  brotli_quality: number
  before_transfer_bytes: number
  after_transfer_bytes: number
  savings_bytes: number
  fingerprint: string
  derivatized_files: number
}

export type PerformanceStats = {
  count: number
  throughput_rps: number
  avg_ms: number
  p50_ms: number
  p95_ms: number
  p99_ms: number
  status_200: number
  status_304: number
  status_other: number
  encodings: Record<string, number>
  errors: number
  error_rate: number
  bytes_transferred: number
}

export type PerformanceOriginStats = {
  available: boolean
  cpu_start_seconds?: number
  cpu_end_seconds?: number
  cpu_seconds?: number
  rss_start_bytes?: number
  rss_end_bytes?: number
  rss_delta_bytes?: number
}

export type PerformanceLoadtestResult = {
  requests: number
  concurrency: number
  max_seconds: number
  duration_ms: number
  timed_out: boolean
  cache_dropped: boolean
  path_count: number
  overall: PerformanceStats
  cold: PerformanceStats
  warm: PerformanceStats
  conditional: PerformanceStats
  origin: PerformanceOriginStats
  note: string
}

export type PerformanceLoadtest = {
  state: 'queued' | 'running' | 'done' | 'failed' | string
  preset: string
  requests: number
  concurrency: number
  max_seconds: number
  queued_at: number
  started_at?: number
  finished_at?: number
  result?: PerformanceLoadtestResult
  error?: string
}

export type ImageStep = {
  kind: 'scan' | 'convert' | 'skip' | 'rewrite' | 'keep' | 'publish' | 'done' | 'stopped' | 'error'
  path?: string
  to?: string
  before?: number
  after?: number
  count?: number
  reason?: string
  done: number
  total: number
}
/** What a conversion would touch. `reason` is why something cannot be changed. */
export type ImagesPlan = {
  generation: number
  version?: string
  images: { path: string; size: number; files: string[]; reason?: string }[]
  files: { path: string; images: string[]; reason?: string }[]
  /** JPEG and PNG files no page loads as a picture; the first ones of unused_total. */
  unused: { path: string; size: number; reason: 'unused' | 'elsewhere' }[]
  unused_total: number
}
export type ImageProgress = { steps: ImageStep[]; next: number; running: boolean }
export type MinifyFile = { path: string; before: number; after: number; reason?: string }
export type MinifyPlan = {
  generation: number
  version?: string
  enabled: boolean
  files: MinifyFile[]
  before: number
  after: number
}
export type MinifyStep = {
  kind: 'scan' | 'minify' | 'skip' | 'off' | 'publish' | 'done' | 'error' | string
  path?: string
  before?: number
  after?: number
  count?: number
  reason?: string
  done: number
  total: number
}
export type MinifyProgress = { steps: MinifyStep[]; next: number; running: boolean }
export type MinifyResult = {
  generation: number
  enabled: boolean
  files: number
  skipped: Record<string, number>
  before_bytes: number
  after_bytes: number
}

export type ImagesResult = {
  generation: number
  used: number
  converted: number
  skipped: Record<string, number>
  before_bytes: number
  after_bytes: number
  references: number
  files: number
  images: { path: string; to: string; before: number; after: number }[]
  pages: { path: string; before: number; after: number }[]
}

export type SitePerformance = {
  analysis: { analyzed_at: number; result: PerformanceAnalysis } | null
  optimization: { optimized_at: number; result: PerformanceOptimization } | null
  loadtest: PerformanceLoadtest | null
  /** Missing in answers of older versions. */
  images?: { finished_at: number; result: ImagesResult } | null
  minify?: { finished_at: number; result: MinifyResult } | null
  minify_enabled?: boolean
  pending: { analyze: boolean; optimize: boolean; loadtest: boolean; images?: boolean; minify?: boolean }
  /** The last run gave up: an older result is not its answer. */
  failed?: { analyze: boolean; optimize: boolean; loadtest: boolean; images?: boolean; minify?: boolean }
  /** Jobs waiting for new content or a manual retry after repeated crashes. */
  quarantined?: { analyze?: boolean; optimize?: boolean; loadtest?: boolean; images?: boolean; minify?: boolean }
}

export type UpdateRelease = {
  version: string
  changelog: string
  published_at: string
  asset_size: number
  min_updatable_from: string
  schema_version: number
}

export type UpdateRollback = { available: boolean; version: string; snapshot: string }

export type UpdateJob = { id: number; state: 'queued' | 'running' | 'done' | 'failed' | string; version: string; error: string }

export type UpdateInfo = {
  mode: 'in-app' | 'image' | 'off' | string
  version: string
  /** Version of the container image/base binary, when it differs from the running release. */
  image_version?: string
  platform: string
  supported: boolean
  reason: string
  can_apply: boolean
  prereleases: boolean
  checked_at: number
  check_error: string
  available: boolean
  available_reason: string
  release: UpdateRelease
  /** The running release still has to prove itself and may be taken back. */
  trial: boolean
  blocked: string[]
  rollback: UpdateRollback
  job: UpdateJob
}

/** A form in a page of the site; `after` is its tag once connected, empty when that cannot be. */
export type FoundForm = {
  path: string
  index: number
  line: number
  state: 'broken' | 'no_target' | 'external' | 'works' | 'connected'
  target: string
  fields: string[]
  suggested: boolean
  reason?: 'password' | 'files' | 'base'
  before: string
  after: string
}
export type SiteForms = {
  enabled: boolean
  settings: {
    recipients: string[]
    subject: string
    thanks_path: string
    retention_days: number
    mails_per_hour: number
    turnstile_site_key: string
    turnstile_secret_set: boolean
    turnstile_secret?: string
  }
  state: 'off' | 'ready' | 'no_mail' | 'no_recipient' | 'no_route'
  counts: { waiting: number; failed: number; quarantine: number; sent_30d: number; trapped_30d: number }
  owner_email: string
  /** Where messages go now. */
  recipients_effective: string[]
  /** A Turnstile key problem the panel should warn about, if any. */
  turnstile_problem?: string
  version?: string
}
export type TrafficView = {
  requests: number
  bytes: number
  /** Answers 4xx and 5xx; failures are the 5xx among them. */
  errors: number
  failures: number
  points: { at: number; requests: number; bytes: number }[]
  /** days: requests of each day, for the week only. */
  busiest: { id: string; name: string; requests: number; bytes: number; days?: number[] }[]
}
export type LoadPoint = { at: number; cpu: number; mem_used: number; mem_total: number; disk_used: number; disk_total: number }
export type DashboardEvent = { kind: 'backup_failed' | 'update_failed' | 'deploy_failed' | 'forms_failed'; at?: number; site_id?: string; name?: string; count?: number }
export type Connection = { kind: 'cloudflare' | 'backups' | 'mail'; state: 'ok' | 'problem' | 'off' }
export type Dashboard = {
  sites: { total: number; active: number; suspended: number; maintenance: number }
  renewals: { ok: number; due_soon: number; expired: number }
  traffic: { day: TrafficView; week: TrafficView; month: TrafficView }
  server: { points: LoadPoint[]; jobs: number; sites_bytes?: number }
  ending: { id: string; name: string; domain: string; expires_on: string; days_left: number; owner_told: boolean }[]
  events: DashboardEvent[]
  /** The days of traffic.week with their 24 hours; -1: still to come. */
  heat: number[][]
  connections: Connection[]
}
export type FormMessageState = 'waiting' | 'sending' | 'sent' | 'failed' | 'quarantine'
export type FormMessage = {
  id: number
  state: FormMessageState
  reason?: string
  page?: string
  size: number
  received_at: number
  attempts: number
  next_at?: number
  sent_at?: number
  last_error?: string
}
export type FormMessageDetail = FormMessage & { fields: { name: string; value: string }[] }
export type FormMessagePage = { messages: FormMessage[]; next_cursor: string }
export type FormsPlan = { generation: number; forms: FoundForm[] }

export type FormsTurnstileCloudflare = {
  configured: boolean
  ready: boolean
  account_id?: string
  account_label?: string
  reason?: string
  missing_permissions: string[]
}
export type FormsTurnstileAssignment = {
  account_id: string
  account_label?: string
  widget_name: string
  sitekey: string
  managed: boolean
}
export type SiteFormsTurnstile = {
  domains: string[]
  enabled: boolean
  site_key: string
  secret_set: boolean
  problem: string
  orphan_warning?: boolean
  assignment?: FormsTurnstileAssignment
  cloudflare: FormsTurnstileCloudflare
}
export type FormsTurnstilePlan = {
  confirm: string
  account_id: string
  account_label: string
  action: 'create_widget' | 'update_widget' | 'unchanged'
  widget_name: string
  widget_sitekey?: string
  new_widget: boolean
  old_domains: string[]
  new_domains: string[]
  added_domains: string[]
  removed_domains: string[]
  orphan_warning?: boolean
}

