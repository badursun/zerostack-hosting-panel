import { keepPreviousData, useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { api, ApiError } from './client'
import { uploadForm } from './upload'
import type {
  AuditArchive,
  McpTokens,
  AuditPage,
  AuditQuery,
  AuditSettings,
  CloudflareAccount,
  CloudflareOriginCertificate,
  CloudflareDnsApplyResult,
  CloudflareDnsPreview,
  CloudflareAttackStatus,
  CloudflareBotApplyResult,
  CloudflareBotPreview,
  CloudflareProtection,
  CloudflarePurgeResult,
  CloudflarePermission,
  CloudflareTokenCheck,
  CloudflareSiteStatus,
  CloudflareZones,
  FileInfo,
  ImageProgress,
  ImagesPlan,
  MinifyPlan,
  MinifyProgress,
  SitePerformance,
  GitAccount,
  GitRepo,
  HoldingLogo,
  HoldingPage,
  Listing,
  PublicPagesSettings,
  Redirect,
  Release,
  Report,
  FormsPlan,
  Dashboard,
  FormMessage,
  FormMessageDetail,
  FormMessagePage,
  SiteForms,
  SiteFormsTurnstile,
  FormsTurnstilePlan,
  SessionView,
  Site,
  SiteHolding,
  SiteHealthResponse,
  SystemInfo,
  UpdateInfo,
} from './types'

export const keys = {
  sites: ['sites'] as const,
  site: (id: string) => ['sites', id] as const,
  files: (id: string) => ['sites', id, 'files'] as const,
  text: (id: string, path: string) => ['sites', id, 'text', path] as const,
  redirects: (id: string) => ['sites', id, 'redirects'] as const,
  releases: (id: string) => ['sites', id, 'releases'] as const,
  cloudflareAccounts: ['cloudflare', 'accounts'] as const,
  cloudflareZones: ['cloudflare', 'zones'] as const,
  cloudflareSite: (id: string) => ['cloudflare', 'site', id] as const,
  cloudflareProtection: (id: string) => ['cloudflare', 'protection', id] as const,
  cloudflareDns: (id: string, domain: string, session: number) => ['cloudflare', 'dns', id, domain, session] as const,
  performance: (siteId: string) => ['performance', siteId] as const,
  holding: (siteId: string) => ['sites', siteId, 'holding'] as const,
  update: ['update'] as const,
  forms: (siteId: string) => ['forms', siteId] as const,
  healthSites: ['health', 'sites'] as const,
  formMessages: (siteId: string) => ['forms', siteId, 'messages'] as const,
}

/** Whether a name has a www twin (www.<apex> for an apex, the apex for www.<apex>), and whether
 * no site has that twin yet. An empty name asks nothing. */
export function useDomainTwin(domain: string) {
  return useQuery({
    queryKey: ['domains', 'twin', domain],
    queryFn: () => api<{ domain: string; twin: string; twin_display: string; twin_free: boolean }>('GET', `/api/domains/twin?domain=${encodeURIComponent(domain)}`),
    enabled: !!domain,
    staleTime: 10_000,
  })
}

export function useSites() {
  return useQuery({
    queryKey: keys.sites,
    queryFn: () => api<{ sites: Site[] }>('GET', '/api/sites').then((r) => r.sites ?? []),
    refetchInterval: 30_000,
  })
}

export function useSiteHealth() {
  return useQuery({
    queryKey: keys.healthSites,
    queryFn: () => api<SiteHealthResponse>('GET', '/api/health/sites'),
    refetchInterval: (q) => (q.state.data?.checking ? 1500 : 30_000),
  })
}

const enc = encodeURIComponent

export function useSite(id: string | null) {
  return useQuery({
    queryKey: keys.site(id ?? ''),
    queryFn: async () => {
      const r = await api<{ site: Site }>('GET', `/api/sites/${enc(id ?? '')}`)
      if (!r.site || r.site.id !== id) throw new ApiError(404, 'site.not_found')
      return r.site
    },
    enabled: !!id,
  })
}

export function useFiles(id: string | null) {
  return useQuery({
    queryKey: keys.files(id ?? ''),
    queryFn: () => api<Listing>('GET', `/api/sites/${enc(id ?? '')}/files`),
    enabled: !!id,
  })
}

export function useText(id: string, path: string | null) {
  return useQuery({
    queryKey: keys.text(id, path ?? ''),
    queryFn: () => api<{ file: FileInfo; content: string }>('GET', `/api/sites/${enc(id)}/files/text?path=${enc(path ?? '')}`),
    enabled: !!path,
    staleTime: Infinity,
    gcTime: 0,
  })
}

export function useRedirects(id: string | null) {
  return useQuery({
    queryKey: keys.redirects(id ?? ''),
    queryFn: () =>
      api<{ redirects: Redirect[]; version: string }>('GET', `/api/sites/${enc(id ?? '')}/redirects`).then((r) => ({
        redirects: r.redirects ?? [],
        version: r.version ?? '',
      })),
    enabled: !!id,
  })
}

export function useReleases(id: string | null) {
  return useQuery({
    queryKey: keys.releases(id ?? ''),
    queryFn: () => api<{ releases: Release[]; retain: number }>('GET', `/api/sites/${enc(id ?? '')}/releases`),
    enabled: !!id,
    // Any change to the site makes a release: always read the list fresh when it opens.
    staleTime: 0,
    refetchOnMount: 'always',
  })
}

export type KeyBackup = { key_id: string; confirmed: boolean; notice_dismissed?: boolean; other_key?: string[] }

/** Which secret key the installation uses and whether its copy in a safe place was confirmed. */
export function useKeyBackup() {
  return useQuery({ queryKey: ['key-backup'], queryFn: () => api<KeyBackup>('GET', '/api/key-backup') })
}

/** Whether any of the named stored secrets was saved under another key (it reads as not set). */
export function useSavedWithOtherKey(...names: string[]): boolean {
  const state = useKeyBackup()
  return names.some((n) => state.data?.other_key?.includes(n) ?? false)
}

export function useSystem() {
  return useQuery({ queryKey: ['system'], queryFn: () => api<SystemInfo>('GET', '/api/system'), staleTime: Infinity })
}

export const mcpKeys = { tokens: ['mcp', 'tokens'] as const }

export function useMcpTokens() {
  return useQuery({ queryKey: mcpKeys.tokens, queryFn: () => api<McpTokens>('GET', '/api/mcp/tokens') })
}

export const gitKeys = { accounts: ['git', 'accounts'] as const }

export function useGitAccounts() {
  return useQuery({
    queryKey: gitKeys.accounts,
    queryFn: () => api<{ accounts: GitAccount[] }>('GET', '/api/git/accounts').then((r) => r.accounts),
  })
}

export function useGitRepos(account: string) {
  return useQuery({
    queryKey: ['git', 'repos', account],
    queryFn: () => api<{ repos: GitRepo[] }>('GET', `/api/git/accounts/${account}/repos`).then((r) => r.repos),
    enabled: !!account,
    staleTime: 60_000,
  })
}

export function useGitBranches(account: string, repo: string) {
  return useQuery({
    queryKey: ['git', 'branches', account, repo],
    queryFn: () => api<{ branches: string[] }>('GET', `/api/git/accounts/${account}/branches?repo=${enc(repo)}`).then((r) => r.branches),
    enabled: !!account && !!repo,
    staleTime: 60_000,
  })
}

export const siteApi = {
  thumbnail: (id: string) => api<{ url: string }>('GET', `/api/sites/${enc(id)}/thumbnail`),
  checkDomains: (id: string) => api<{ site: Site }>('POST', `/api/sites/${enc(id)}/domains/check`, {}),
  retryCertificate: (id: string, domain: string) => api<{ site: Site }>('POST', `/api/sites/${enc(id)}/domains/${enc(domain)}/certificate`, {}),
  previewLink: (id: string) => api<{ url: string; expires_at: string }>('POST', `/api/sites/${enc(id)}/preview`),
  rollback: (id: string, generation: number) => api<{ generation: number }>('POST', `/api/sites/${enc(id)}/releases/${generation}/rollback`),
  setState: (id: string, state: Site['state'], maintenanceUntil?: string) =>
    api('POST', `/api/sites/${enc(id)}/state`, { state, ...(maintenanceUntil ? { maintenance_until: maintenanceUntil } : {}) }),
  holding: (id: string) => api<{ holding: SiteHolding }>('GET', `/api/sites/${enc(id)}/holding`),
  setHolding: (id: string, body: { use_default: boolean; page?: HoldingPage; version?: string }) =>
    api<{ holding: SiteHolding }>('PUT', `/api/sites/${enc(id)}/holding`, body),
  extend: (id: string, dryRun: boolean) =>
    api<{ extension: { from: string; to: string }; applied: boolean }>('POST', `/api/sites/${enc(id)}/extend`, { dry_run: dryRun }),
  update: (id: string, body: unknown) => api<{ site: Site }>('PATCH', `/api/sites/${enc(id)}`, body),
  remove: (id: string, confirm: string) => api('DELETE', `/api/sites/${enc(id)}`, { confirm }),
  putRedirects: (id: string, redirects: Redirect[], version = '') =>
    api('PUT', `/api/sites/${enc(id)}/redirects`, { redirects, version }),
  writeText: (id: string, path: string, content: string, etag: string) =>
    api<{ file: FileInfo }>('PUT', `/api/sites/${enc(id)}/files/text?path=${enc(path)}`, { content, etag }),
  mkdir: (id: string, path: string) => api('POST', `/api/sites/${enc(id)}/files/mkdir`, { path }),
  rename: (id: string, from: string, to: string) => api('POST', `/api/sites/${enc(id)}/files/rename`, { from, to }),
  removeFile: (id: string, path: string) => api('DELETE', `/api/sites/${enc(id)}/files?path=${enc(path)}`),
  rawURL: (id: string, path: string) => `/api/sites/${enc(id)}/files/raw?path=${enc(path)}`,
}

export type CreateResult = { site: Site; report: Report }

const auditFilterFields = ['from', 'to', 'action', 'result', 'site', 'q'] as const

function auditURL(query: AuditQuery, cursor?: string) {
  const params = new URLSearchParams()
  if (cursor) params.set('cursor', cursor)
  params.set('limit', String(query.limit ?? 50))
  for (const key of auditFilterFields) {
    const value = query[key]
    if (value) params.set(key, value)
  }
  return `/api/audit?${params.toString()}`
}

export const auditApi = {
  settings: () => api<AuditSettings>('GET', '/api/audit/settings'),
  saveSettings: (body: { retention_days?: number; without_storage: AuditSettings['without_storage'] }) =>
    api<AuditSettings>('PUT', '/api/audit/settings', body),
  impact: (days: number) => api<{ affected: number }>('GET', `/api/audit/retention/impact?days=${days}`),
  archives: () =>
    api<{ configured: boolean; archives: AuditArchive[] }>('GET', '/api/audit/archives').then((r) => r.archives ?? []),
  archiveURL: (name: string) => `/api/audit/archives/${encodeURIComponent(name)}`,
}

export function useAudit(query: AuditQuery) {
  return useInfiniteQuery({
    queryKey: ['audit', query],
    queryFn: ({ pageParam }) => api<AuditPage>('GET', auditURL(query, pageParam)),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next_cursor || undefined,
    placeholderData: keepPreviousData,
  })
}

export function useAuditSettings() {
  return useQuery({ queryKey: ['audit', 'settings'], queryFn: auditApi.settings })
}

export function useAuditArchives(enabled = true) {
  return useQuery({ queryKey: ['audit', 'archives'], queryFn: auditApi.archives, enabled })
}

export const cloudflareApi = {
  accounts: () => api<{ accounts: CloudflareAccount[] }>('GET', '/api/cloudflare/accounts').then((r) => r.accounts ?? []),
  add: (body: { token: string; label?: string }) => api<CloudflareAccount>('POST', '/api/cloudflare/accounts', body),
  remove: (id: string) => api<{ removed: boolean }>('DELETE', `/api/cloudflare/accounts/${enc(id)}`),
  check: (id: string) => api<CloudflareTokenCheck>('POST', `/api/cloudflare/accounts/${enc(id)}/check`, {}),
  checkPermission: (id: string, permission: string, zone: { zone_id: string; zone: string; account_id?: string }) => api<CloudflarePermission>('POST', `/api/cloudflare/accounts/${enc(id)}/check/${enc(permission)}`, zone),
  zones: () => api<CloudflareZones>('GET', '/api/cloudflare/zones'),
  /** What a site that does not exist yet would change in DNS. */
  dnsPreviewNew: (domain: string, proxied: boolean, www = false) =>
    api<CloudflareDnsPreview>('GET', `/api/cloudflare/dns/preview?domain=${enc(domain)}&proxied=${proxied}${www ? '&www=1' : ''}`),
  site: (siteId: string) => api<CloudflareSiteStatus>('GET', `/api/sites/${enc(siteId)}/cloudflare`),
  setAutoPurge: (siteId: string, auto_purge: boolean) =>
    api<{ auto_purge: boolean }>('PUT', `/api/sites/${enc(siteId)}/cloudflare`, { auto_purge }),
  purge: (siteId: string) => api<CloudflarePurgeResult>('POST', `/api/sites/${enc(siteId)}/cloudflare/purge`, {}),
  issueCertificate: (siteId: string) =>
    api<CloudflareOriginCertificate>('POST', `/api/sites/${enc(siteId)}/cloudflare/certificate`, {}),
  removeCertificate: (siteId: string) =>
    api<{ removed: boolean }>('DELETE', `/api/sites/${enc(siteId)}/cloudflare/certificate`),
  dnsPreview: (siteId: string, domain: string) =>
    api<CloudflareDnsPreview>('GET', `/api/sites/${enc(siteId)}/cloudflare/dns/preview?domain=${enc(domain)}`),
  dnsApply: (siteId: string, body: { domain: string; confirm: string; proxied?: boolean }) =>
    api<CloudflareDnsApplyResult>('POST', `/api/sites/${enc(siteId)}/cloudflare/dns/apply`, body),
  protection: (siteId: string) => api<CloudflareProtection>('GET', `/api/sites/${enc(siteId)}/cloudflare/protection`),
  setAttack: (siteId: string, enabled: boolean) =>
    api<CloudflareAttackStatus>('PUT', `/api/sites/${enc(siteId)}/cloudflare/attack`, { enabled }),
  botPreview: (siteId: string, enabled: boolean) =>
    api<CloudflareBotPreview>('POST', `/api/sites/${enc(siteId)}/cloudflare/bot/preview`, { enabled }),
  botApply: (siteId: string, body: { enabled: boolean; confirm: string }) =>
    api<CloudflareBotApplyResult>('POST', `/api/sites/${enc(siteId)}/cloudflare/bot/apply`, body),
}

export function useCloudflareAccounts() {
  return useQuery({ queryKey: keys.cloudflareAccounts, queryFn: cloudflareApi.accounts })
}

export function useCloudflareSite(siteId: string | null) {
  return useQuery({
    queryKey: keys.cloudflareSite(siteId ?? ''),
    queryFn: () => cloudflareApi.site(siteId ?? ''),
    enabled: !!siteId,
  })
}

export function useCloudflareProtection(siteId: string | null, enabled = true) {
  return useQuery({
    queryKey: keys.cloudflareProtection(siteId ?? ''),
    queryFn: () => cloudflareApi.protection(siteId ?? ''),
    enabled: !!siteId && enabled,
    staleTime: 0,
  })
}

/** The start page, every minute while it is looked at. */
export function useDashboard() {
  return useQuery({ queryKey: ['dashboard'], queryFn: () => api<Dashboard>('GET', '/api/dashboard'), refetchInterval: 60_000 })
}

export function useSiteForms(siteId: string, enabled = true) {
  return useQuery({ queryKey: keys.forms(siteId), queryFn: () => formsApi.get(siteId), enabled })
}

export const formsApi = {
  get: (siteId: string) => api<SiteForms>('GET', `/api/sites/${enc(siteId)}/forms`),
  save: (siteId: string, body: { enabled?: boolean; settings?: Partial<SiteForms['settings']> }, version = '') =>
    api<SiteForms>('PUT', `/api/sites/${enc(siteId)}/forms`, { ...body, version }),
  test: (siteId: string) => api<{ status: FormMessage['state'] }>('POST', `/api/sites/${enc(siteId)}/forms/test`, {}),
  messages: (siteId: string, query: URLSearchParams) => api<FormMessagePage>('GET', `/api/sites/${enc(siteId)}/forms/messages?${query}`),
  message: (siteId: string, id: number) => api<{ message: FormMessageDetail }>('GET', `/api/sites/${enc(siteId)}/forms/messages/${id}`).then((r) => r.message),
  send: (siteId: string, id: number) => api('POST', `/api/sites/${enc(siteId)}/forms/messages/${id}/send`, {}),
  remove: (siteId: string, id: number) => api('DELETE', `/api/sites/${enc(siteId)}/forms/messages/${id}`),
  removeAll: (siteId: string, state: FormMessage['state']) => api<{ deleted: number }>('POST', `/api/sites/${enc(siteId)}/forms/messages/delete`, { state }),
  plan: (siteId: string) => api<FormsPlan>('GET', `/api/sites/${enc(siteId)}/forms/connect`),
  connect: (siteId: string, generation: number, forms: { path: string; index: number }[]) =>
    api<{ connected: number }>('POST', `/api/sites/${enc(siteId)}/forms/connect`, { generation, forms }),
}
export const formsTurnstileApi = {
  status: (siteId: string) => api<SiteFormsTurnstile>('GET', `/api/sites/${enc(siteId)}/forms/turnstile`),
  preview: (siteId: string) => api<FormsTurnstilePlan>('POST', `/api/sites/${enc(siteId)}/forms/turnstile/preview`, {}),
  apply: (siteId: string, confirm: string) => api<SiteFormsTurnstile>('POST', `/api/sites/${enc(siteId)}/forms/turnstile/apply`, { confirm }),
  test: (siteId: string, body: { site_key?: string; secret?: string }) =>
    api<{ ok: boolean }>('POST', `/api/sites/${enc(siteId)}/forms/turnstile/test`, body),
}

export const performanceApi = {
  get: (siteId: string) => api<SitePerformance>('GET', `/api/sites/${enc(siteId)}/performance`),
  analyze: (siteId: string) => api<{ status: string }>('POST', `/api/sites/${enc(siteId)}/analyze`, {}),
  optimize: (siteId: string) => api<{ status: string }>('POST', `/api/sites/${enc(siteId)}/optimize`, {}),
  loadtest: (siteId: string, body: { preset: string; requests?: number; concurrency?: number; max_seconds?: number }) =>
    api<{ status: string }>('POST', `/api/sites/${enc(siteId)}/loadtest`, body),
  imagesPlan: (siteId: string) => api<ImagesPlan>('GET', `/api/sites/${enc(siteId)}/images/plan`),
  images: (siteId: string, choice: { generation: number; keep_images: string[]; keep_files: string[]; version?: string }) =>
    api<{ status: string }>('POST', `/api/sites/${enc(siteId)}/images`, choice),
  imagesStop: (siteId: string) => api<{ stopped: boolean }>('POST', `/api/sites/${enc(siteId)}/images/stop`, {}),
  imagesProgress: (siteId: string, after: number) => api<ImageProgress>('GET', `/api/sites/${enc(siteId)}/images/progress?after=${after}`),
  minifyPlan: (siteId: string) => api<MinifyPlan>('GET', `/api/sites/${enc(siteId)}/minify/plan`),
  minify: (siteId: string, body: { generation: number; enabled: boolean; keep_files: string[]; version?: string }) =>
    api<{ status: string }>('PUT', `/api/sites/${enc(siteId)}/minify`, body),
  minifyProgress: (siteId: string, after: number) => api<MinifyProgress>('GET', `/api/sites/${enc(siteId)}/minify/progress?after=${after}`),
}

export function usePerformance(siteId: string | null, enabled = true) {
  return useQuery({
    queryKey: keys.performance(siteId ?? ''),
    queryFn: () => performanceApi.get(siteId ?? ''),
    enabled: !!siteId && enabled,
    staleTime: 0,
    refetchInterval: (query) => {
      const pending = query.state.data?.pending
      return pending && (pending.analyze || pending.optimize || pending.loadtest || pending.images || pending.minify) ? 1500 : false
    },
  })
}

export function useSessions() {
  return useQuery({
    queryKey: ['sessions'],
    queryFn: () => api<{ sessions: SessionView[] }>('GET', '/api/account/sessions').then((r) => r.sessions ?? []),
  })
}

export const updateApi = {
  get: () => api<UpdateInfo>('GET', '/api/update'),
  check: () => api<UpdateInfo>('POST', '/api/update/check', {}),
  apply: (password: string, version: string) =>
    api<{ job_id: number; version: string }>('POST', '/api/update/apply', { password, version }),
  saveSettings: (prereleases: boolean) => api<UpdateInfo>('PUT', '/api/update/settings', { prereleases }),
}

export function useUpdateInfo() {
  return useQuery({
    queryKey: keys.update,
    queryFn: updateApi.get,
    staleTime: 60_000,
    refetchInterval: (query) => {
      const state = query.state.data?.job.state
      return state === 'queued' || state === 'running' ? 2_000 : false
    },
  })
}

export const settingsApi = {
  get: () => api<PublicPagesSettings>('GET', '/api/settings'),
  update: (
    body: Partial<Pick<PublicPagesSettings, 'public_pages_language' | 'holding_page' | 'contact_details'>>,
    version = '',
  ) => api<PublicPagesSettings>('PUT', '/api/settings', { ...body, version }),
}

export const holdingApi = {
  uploadLogo: (file: File) => {
    const form = new FormData()
    form.append('file', file)
    return uploadForm<{ logo: HoldingLogo }>('/api/holding/logo', form, () => undefined)
  },
}

export const healthApi = {
  check: () => api<{ status: string }>('POST', '/api/health/check', {}),
}
