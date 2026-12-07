export interface NetworkStatus {
  online: boolean
  checkedAt: string
  lastOfflineAt?: string
  lastOnlineAt?: string
  latencyMs: number
  activeTarget?: string
  consecutiveFails: number
  error?: string
}

export interface PlatformSpec {
  os: string
  arch: string
  assetName: string
  downloadUrl: string
  isTarGz: boolean
  binaryName: string
}

export interface CloudflaredInfo {
  found: boolean
  path: string
  version?: string
  error?: string
  platform?: PlatformSpec
}

export interface HealthConfig {
  enabled: boolean
  checkIntervalSec: number
  failureThreshold: number
  startupGraceSec: number
  reconnectBackoffSec: number
  maxBackoffSec: number
  autoReconnectOnNetRestore: boolean
  netRestoreWaitSec: number
  probeTargets: string[]
}

export interface Profile {
  id: string
  name: string
  apiTokenMasked: string
  hasToken: boolean
  accountId: string
  accountName?: string
  updatedAt: string
}

export interface Account {
  id: string
  name: string
  type?: string
}

export interface TunnelConnection {
  colo_name: string
  id: string
  is_pending_reconnect: boolean
  origin_ip: string
  opened_at: string
  client_version: string
}

export interface Tunnel {
  id: string
  name: string
  status: string
  created_at: string
  config_src: string
  connections?: TunnelConnection[]
  remote_config?: boolean
}

export interface OriginRequestConfig {
  noTLSVerify?: boolean
  httpHostHeader?: string
  originServerName?: string
  connectTimeout?: number
  http2Origin?: boolean
}

export interface IngressRule {
  hostname?: string
  path?: string
  service: string
  originRequest?: OriginRequestConfig
}

export interface SyncResult {
  hostname: string
  zoneName?: string
  action: 'created' | 'updated' | 'deleted' | 'skipped' | 'failed'
  message: string
}

export interface ServiceProbeResult {
  reachable: boolean
  protocol: string
  detectedScheme?: string
  suggestNoTLSVerify?: boolean
  target: string
  statusCode?: number
  latencyMs: number
  message: string
  tlsWarning?: boolean
}

export interface Zone {
  id: string
  name: string
  status: string
  name_servers?: string[]
}

export interface DNSRecord {
  id: string
  zone_id: string
  zone_name: string
  type: string
  name: string
  content: string
  proxied: boolean
  proxiable: boolean
  ttl: number
  priority?: number
  comment?: string
  modified_on?: string
}

export interface RunnerSnapshot {
  id: string
  name: string
  tunnelId?: string
  tokenMasked: string
  protocol: string
  autoStart: boolean
  extraArgs?: string[]
  metricsPort: number
  desiredRunning: boolean
  state: 'stopped' | 'starting' | 'healthy' | 'degraded' | 'offline' | 'reconnecting' | 'error'
  pid: number
  startedAt?: string
  lastHealthyAt?: string
  lastError?: string
  ready: boolean
  haConnections: number
  consecutiveHealthFails: number
  reconnectCount: number
  nextRetryAt?: string
}

export interface LogEntry {
  timestamp: string
  stream: 'stdout' | 'stderr' | 'system'
  level?: 'info' | 'warn' | 'error' | 'debug' | 'system'
  message: string
}

export interface HealthEvent {
  id: string
  timestamp: string
  level: 'info' | 'warn' | 'error' | 'success'
  type: string
  runnerId?: string
  runnerName?: string
  message: string
}

export interface OverviewResponse {
  network: NetworkStatus
  cloudflared: CloudflaredInfo
  runners: RunnerSnapshot[]
  health: HealthConfig
  activeProfile: Profile | null
  events: HealthEvent[]
}
