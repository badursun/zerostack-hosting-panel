import { useQuery } from '@tanstack/react-query'
import { api } from './client'
import type { AuditEntry, FileInfo, GitAccount, GitRepo, Listing, Redirect, Release, Report, SessionView, Site, SystemInfo } from './types'

export const keys = {
  sites: ['sites'] as const,
  site: (id: string) => ['sites', id] as const,
  files: (id: string) => ['sites', id, 'files'] as const,
  text: (id: string, path: string) => ['sites', id, 'text', path] as const,
  redirects: (id: string) => ['sites', id, 'redirects'] as const,
  releases: (id: string) => ['sites', id, 'releases'] as const,
}

export function useSites() {
  return useQuery({
    queryKey: keys.sites,
    queryFn: () => api<{ sites: Site[] }>('GET', '/api/sites').then((r) => r.sites ?? []),
    refetchInterval: 30_000,
  })
}

export function useSite(id: string | null) {
  return useQuery({
    queryKey: keys.site(id ?? ''),
    queryFn: () => api<{ site: Site }>('GET', `/api/sites/${id}`).then((r) => r.site),
    enabled: !!id,
  })
}

const enc = encodeURIComponent

export function useFiles(id: string | null) {
  return useQuery({
    queryKey: keys.files(id ?? ''),
    queryFn: () => api<Listing>('GET', `/api/sites/${id}/files`),
    enabled: !!id,
  })
}

export function useText(id: string, path: string | null) {
  return useQuery({
    queryKey: keys.text(id, path ?? ''),
    queryFn: () => api<{ file: FileInfo; content: string }>('GET', `/api/sites/${id}/files/text?path=${enc(path ?? '')}`),
    enabled: !!path,
    staleTime: Infinity,
    gcTime: 0,
  })
}

export function useRedirects(id: string | null) {
  return useQuery({
    queryKey: keys.redirects(id ?? ''),
    queryFn: () => api<{ redirects: Redirect[] }>('GET', `/api/sites/${id}/redirects`).then((r) => r.redirects ?? []),
    enabled: !!id,
  })
}

export function useReleases(id: string | null) {
  return useQuery({
    queryKey: keys.releases(id ?? ''),
    queryFn: () => api<{ releases: Release[]; retain: number }>('GET', `/api/sites/${id}/releases`),
    enabled: !!id,
    // Any change to the site makes a release: always read the list fresh when it opens.
    staleTime: 0,
    refetchOnMount: 'always',
  })
}

export function useSystem() {
  return useQuery({ queryKey: ['system'], queryFn: () => api<SystemInfo>('GET', '/api/system'), staleTime: Infinity })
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
  thumbnail: (id: string) => api<{ url: string }>('GET', `/api/sites/${id}/thumbnail`),
  checkDomains: (id: string) => api<{ site: Site }>('POST', `/api/sites/${id}/domains/check`, {}),
  retryCertificate: (id: string, domain: string) => api<{ site: Site }>('POST', `/api/sites/${id}/domains/${enc(domain)}/certificate`, {}),
  previewLink: (id: string) => api<{ url: string; expires_at: string }>('POST', `/api/sites/${id}/preview`),
  rollback: (id: string, generation: number) => api<{ generation: number }>('POST', `/api/sites/${id}/releases/${generation}/rollback`),
  setState: (id: string, state: Site['state']) => api('POST', `/api/sites/${id}/state`, { state }),
  extend: (id: string, dryRun: boolean) =>
    api<{ extension: { from: string; to: string }; applied: boolean }>('POST', `/api/sites/${id}/extend`, { dry_run: dryRun }),
  update: (id: string, body: unknown) => api<{ site: Site }>('PATCH', `/api/sites/${id}`, body),
  remove: (id: string, confirm: string) => api('DELETE', `/api/sites/${id}`, { confirm }),
  putRedirects: (id: string, redirects: Redirect[]) => api('PUT', `/api/sites/${id}/redirects`, { redirects }),
  writeText: (id: string, path: string, content: string, etag: string) =>
    api<{ file: FileInfo }>('PUT', `/api/sites/${id}/files/text?path=${enc(path)}`, { content, etag }),
  mkdir: (id: string, path: string) => api('POST', `/api/sites/${id}/files/mkdir`, { path }),
  rename: (id: string, from: string, to: string) => api('POST', `/api/sites/${id}/files/rename`, { from, to }),
  removeFile: (id: string, path: string) => api('DELETE', `/api/sites/${id}/files?path=${enc(path)}`),
  rawURL: (id: string, path: string) => `/api/sites/${id}/files/raw?path=${enc(path)}`,
}

export type CreateResult = { site: Site; report: Report }

export function useAudit(action: string) {
  return useQuery({
    queryKey: ['audit', action],
    queryFn: () => api<{ entries: AuditEntry[] }>('GET', `/api/audit?limit=100&action=${enc(action)}`).then((r) => r.entries ?? []),
  })
}

export function useSessions() {
  return useQuery({
    queryKey: ['sessions'],
    queryFn: () => api<{ sessions: SessionView[] }>('GET', '/api/account/sessions').then((r) => r.sessions ?? []),
  })
}
