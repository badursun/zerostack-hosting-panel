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
