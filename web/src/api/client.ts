import type {
  Account,
  CloudflaredInfo,
  DNSRecord,
  HealthConfig,
  HealthEvent,
  IngressRule,
  LogEntry,
  NetworkStatus,
  OverviewResponse,
  Profile,
  RunnerSnapshot,
  ServiceProbeResult,
  SyncResult,
  Tunnel,
  Zone,
} from '../types'

let unauthorizedHandler: (() => void) | null = null

export function setUnauthorizedHandler(fn: () => void) {
  unauthorizedHandler = fn
}

async function request<T>(url: string, options: RequestInit = {}): Promise<T> {
  const res = await fetch(url, {
    credentials: 'same-origin',
    headers: {
      'Content-Type': 'application/json',
      ...(options.headers || {}),
    },
    ...options,
  })
  const text = await res.text()
  let data: any = {}
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = { error: text }
    }
  }
  if (res.status === 401 && !url.startsWith('/api/auth/')) {
    unauthorizedHandler?.()
  }
  if (!res.ok) {
    throw new Error(data?.error || `请求失败 (HTTP ${res.status})`)
  }
  return data as T
}

export const api = {
  // Auth
  authStatus: () =>
    request<{
      enabled: boolean
      needsSetup: boolean
      authenticated: boolean
      username: string
    }>('/api/auth/status'),
  authSetup: (username: string, password: string) =>
    request<{ ok: boolean; username: string }>('/api/auth/setup', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  authLogin: (username: string, password: string) =>
    request<{ ok: boolean; username: string }>('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  authLogout: () => request<{ ok: boolean }>('/api/auth/logout', { method: 'POST' }),
  authUpdatePassword: (payload: {
    currentPassword: string
    newUsername: string
    newPassword: string
  }) =>
    request<{ ok: boolean; username: string }>('/api/auth/password', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  authToggle: (enabled: boolean, currentPassword: string) =>
    request<{ ok: boolean; enabled: boolean }>('/api/auth/toggle', {
      method: 'PUT',
      body: JSON.stringify({ enabled, currentPassword }),
    }),

  // System & Overview
  getOverview: () => request<OverviewResponse>('/api/system/overview'),
  checkHealthNow: () =>
    request<{ network: NetworkStatus; runners: RunnerSnapshot[] }>('/api/health/check-now', {
      method: 'POST',
    }),
  probeService: (service: string, noTLSVerify = false, autoDetect = true) =>
    request<ServiceProbeResult>('/api/tools/probe-service', {
      method: 'POST',
      body: JSON.stringify({ service, noTLSVerify, autoDetect }),
    }),

  // Settings
  getSettings: () =>
    request<{
      activeProfileId: string
      profiles: Profile[]
      cloudflaredPath: string
      cloudflaredInfo: CloudflaredInfo
      health: HealthConfig
    }>('/api/settings'),

  upsertProfile: (payload: {
    id?: string
    name: string
    apiToken: string
    accountId: string
    accountName?: string
  }) => request<Profile>('/api/settings/profiles', { method: 'POST', body: JSON.stringify(payload) }),

  deleteProfile: (id: string) =>
    request<{ ok: boolean }>(`/api/settings/profiles/${encodeURIComponent(id)}`, { method: 'DELETE' }),

  activateProfile: (id: string) =>
    request<{ ok: boolean }>(`/api/settings/profiles/${encodeURIComponent(id)}/activate`, {
      method: 'POST',
    }),

  verifyToken: (payload: { apiToken?: string; profileId?: string }) =>
    request<{
      token: { id?: string; status: string }
      accounts: Account[]
      source?: string
      warning?: string
    }>('/api/settings/verify', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  updateCloudflaredPath: (path: string) =>
    request<{ cloudflaredPath: string; cloudflaredInfo: CloudflaredInfo }>('/api/settings/cloudflared', {
      method: 'PUT',
      body: JSON.stringify({ path }),
    }),

  downloadCloudflared: (mirrorOrUrl = '') =>
    request<{ cloudflaredPath: string; cloudflaredInfo: CloudflaredInfo }>(
      '/api/settings/cloudflared/download',
      {
        method: 'POST',
        body: JSON.stringify({ mirrorOrUrl }),
      },
    ),

  updateHealthConfig: (cfg: HealthConfig) =>
    request<HealthConfig>('/api/settings/health', {
      method: 'PUT',
      body: JSON.stringify(cfg),
    }),

  // Cloud Tunnels
  listTunnels: () => request<{ tunnels: Tunnel[] }>('/api/tunnels'),
  createTunnel: (name: string) =>
    request<Tunnel>('/api/tunnels', { method: 'POST', body: JSON.stringify({ name }) }),
  deleteTunnel: (
    id: string,
    opts: { clean?: boolean; cleanupDns?: boolean; cleanupLocal?: boolean } = {},
  ) => {
    const q = new URLSearchParams()
    q.set('clean', String(opts.clean ?? true))
    q.set('cleanupDns', String(opts.cleanupDns ?? true))
    q.set('cleanupLocal', String(opts.cleanupLocal ?? true))
    return request<{
      ok: boolean
      dnsCleanupResults: SyncResult[]
      removedLocalRunners: number
    }>(`/api/tunnels/${encodeURIComponent(id)}?${q.toString()}`, {
      method: 'DELETE',
    })
  },
  getTunnelToken: (id: string) =>
    request<{ token: string; commands: { windows: string; linux: string; docker: string } }>(
      `/api/tunnels/${encodeURIComponent(id)}/token`,
    ),
  getTunnelConfig: (id: string) =>
    request<{ tunnel_id: string; version: number; config: { ingress: IngressRule[] } }>(
      `/api/tunnels/${encodeURIComponent(id)}/config`,
    ),
  updateTunnelConfig: (id: string, ingress: IngressRule[], syncDns: boolean) =>
    request<{ config: any; syncResults: SyncResult[] }>(`/api/tunnels/${encodeURIComponent(id)}/config`, {
      method: 'PUT',
      body: JSON.stringify({ ingress, syncDns }),
    }),
  adoptTunnel: (
    id: string,
    payload: { name: string; protocol: string; autoStart: boolean; startNow: boolean },
  ) =>
    request<{ runner: RunnerSnapshot; startError?: string }>(
      `/api/tunnels/${encodeURIComponent(id)}/adopt`,
      { method: 'POST', body: JSON.stringify(payload) },
    ),

  // Zones & DNS
  listZones: () => request<{ zones: Zone[] }>('/api/zones'),
  listDNS: (zoneId: string, search = '', type = 'ALL') => {
    const q = new URLSearchParams()
    if (search) q.set('search', search)
    if (type && type !== 'ALL') q.set('type', type)
    return request<{ records: DNSRecord[] }>(
      `/api/zones/${encodeURIComponent(zoneId)}/dns?${q.toString()}`,
    )
  },
  createDNS: (zoneId: string, payload: any) =>
    request<DNSRecord>(`/api/zones/${encodeURIComponent(zoneId)}/dns`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateDNS: (zoneId: string, recordId: string, payload: any) =>
    request<DNSRecord>(
      `/api/zones/${encodeURIComponent(zoneId)}/dns/${encodeURIComponent(recordId)}`,
      { method: 'PUT', body: JSON.stringify(payload) },
    ),
  deleteDNS: (zoneId: string, recordId: string) =>
    request<{ ok: boolean }>(
      `/api/zones/${encodeURIComponent(zoneId)}/dns/${encodeURIComponent(recordId)}`,
      { method: 'DELETE' },
    ),

  // Local Runners
  listRunners: () =>
    request<{ runners: RunnerSnapshot[]; network: NetworkStatus; events: HealthEvent[] }>('/api/runners'),
  upsertRunner: (payload: {
    id?: string
    name: string
    tunnelId?: string
    token: string
    protocol: string
    autoStart: boolean
    extraArgs?: string[]
  }) => request<RunnerSnapshot>('/api/runners', { method: 'POST', body: JSON.stringify(payload) }),
  deleteRunner: (id: string) =>
    request<{ ok: boolean }>(`/api/runners/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  startRunner: (id: string) =>
    request<{ ok: boolean }>(`/api/runners/${encodeURIComponent(id)}/start`, { method: 'POST' }),
  stopRunner: (id: string) =>
    request<{ ok: boolean }>(`/api/runners/${encodeURIComponent(id)}/stop`, { method: 'POST' }),
  restartRunner: (id: string) =>
    request<{ ok: boolean }>(`/api/runners/${encodeURIComponent(id)}/restart`, { method: 'POST' }),
  getRunnerLogs: (id: string) =>
    request<{ logs: LogEntry[] }>(`/api/runners/${encodeURIComponent(id)}/logs`),
  clearRunnerLogs: (id: string) =>
    request<{ ok: boolean }>(`/api/runners/${encodeURIComponent(id)}/logs`, { method: 'DELETE' }),
}
