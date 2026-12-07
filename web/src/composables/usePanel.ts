import { reactive, ref } from 'vue'
import { api, setUnauthorizedHandler } from '../api/client'
import type {
  CloudflaredInfo,
  HealthConfig,
  HealthEvent,
  LogEntry,
  NetworkStatus,
  Profile,
  RunnerSnapshot,
} from '../types'

export interface ToastItem {
  id: number
  type: 'success' | 'error' | 'info' | 'warn'
  message: string
}

const state = reactive({
  loading: false,
  sseConnected: false,
  auth: {
    checked: false,
    enabled: true,
    needsSetup: false,
    authenticated: false,
    username: '',
  },
  network: {
    online: true,
    checkedAt: '',
    latencyMs: 0,
    consecutiveFails: 0,
  } as NetworkStatus,
  cloudflared: {
    found: false,
    path: '',
  } as CloudflaredInfo,
  runners: [] as RunnerSnapshot[],
  health: {
    enabled: true,
    checkIntervalSec: 10,
    failureThreshold: 3,
    startupGraceSec: 15,
    reconnectBackoffSec: 3,
    maxBackoffSec: 30,
    autoReconnectOnNetRestore: true,
    netRestoreWaitSec: 8,
    probeTargets: ['1.1.1.1:443', 'api.cloudflare.com:443', '223.5.5.5:443'],
  } as HealthConfig,
  activeProfile: null as Profile | null,
  events: [] as HealthEvent[],
  logsByRunner: {} as Record<string, LogEntry[]>,
})

const toasts = ref<ToastItem[]>([])
let toastSeq = 0
let es: EventSource | null = null

export function notify(message: string, type: ToastItem['type'] = 'info') {
  const id = ++toastSeq
  toasts.value.push({ id, type, message })
  setTimeout(() => {
    toasts.value = toasts.value.filter((t) => t.id !== id)
  }, 4000)
}

export async function checkAuthStatus() {
  try {
    const res = await api.authStatus()
    state.auth.enabled = res.enabled
    state.auth.needsSetup = res.needsSetup
    state.auth.authenticated = res.authenticated
    state.auth.username = res.username || ''
  } catch (err: any) {
    notify(err.message || '检查登录状态失败', 'error')
  } finally {
    state.auth.checked = true
  }
}

export async function logout() {
  try {
    await api.authLogout()
  } catch {}
  disconnectSSE()
  state.auth.authenticated = false
  state.auth.username = ''
  notify('已退出登录', 'info')
}

setUnauthorizedHandler(() => {
  if (state.auth.authenticated) {
    disconnectSSE()
    state.auth.authenticated = false
    notify('登录状态已失效，请重新登录', 'warn')
  }
})

export async function refreshOverview() {
  state.loading = true
  try {
    const data = await api.getOverview()
    state.network = data.network
    state.cloudflared = data.cloudflared
    state.runners = data.runners || []
    state.health = data.health
    state.activeProfile = data.activeProfile
    state.events = data.events || []
  } catch (err: any) {
    notify(err.message || '加载系统概览失败', 'error')
  } finally {
    state.loading = false
  }
}

export function connectSSE() {
  if (es) {
    es.close()
  }
  es = new EventSource('/api/events/stream')
  es.onopen = () => {
    state.sseConnected = true
  }
  es.onerror = () => {
    state.sseConnected = false
  }
  es.addEventListener('network_status', (e: MessageEvent) => {
    try {
      state.network = JSON.parse(e.data)
    } catch {}
  })
  es.addEventListener('runner_status', (e: MessageEvent) => {
    try {
      const snap: RunnerSnapshot = JSON.parse(e.data)
      const idx = state.runners.findIndex((r) => r.id === snap.id)
      if (idx >= 0) {
        state.runners[idx] = snap
      } else {
        state.runners.push(snap)
      }
    } catch {}
  })
  es.addEventListener('health_event', (e: MessageEvent) => {
    try {
      const ev: HealthEvent = JSON.parse(e.data)
      state.events = [ev, ...state.events].slice(0, 120)
    } catch {}
  })
  es.addEventListener('runner_log', (e: MessageEvent) => {
    try {
      const payload: { runnerId: string; entry: LogEntry } = JSON.parse(e.data)
      if (!state.logsByRunner[payload.runnerId]) {
        state.logsByRunner[payload.runnerId] = []
      }
      state.logsByRunner[payload.runnerId].push(payload.entry)
      if (state.logsByRunner[payload.runnerId].length > 500) {
        state.logsByRunner[payload.runnerId] = state.logsByRunner[payload.runnerId].slice(-500)
      }
    } catch {}
  })
}

export function disconnectSSE() {
  if (es) {
    es.close()
    es = null
  }
}

export function formatTime(iso?: string) {
  if (!iso) return '-'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString('zh-CN', {
    hour12: false,
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  })
}

export function usePanel() {
  return {
    state,
    toasts,
    notify,
    checkAuthStatus,
    logout,
    refreshOverview,
    connectSSE,
    disconnectSSE,
    formatTime,
  }
}
