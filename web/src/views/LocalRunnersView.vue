<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import {
  Download,
  Edit3,
  HeartPulse,
  Play,
  Plus,
  RotateCw,
  Square,
  Terminal,
  Trash2,
  X,
} from 'lucide-vue-next'
import { api } from '../api/client'
import { usePanel } from '../composables/usePanel'
import type { RunnerSnapshot, Tunnel } from '../types'

const { state, notify, formatTime } = usePanel()

const selectedId = ref<string>('')
const logFilter = ref('')
const logLevelFilter = ref<'ALL' | 'error' | 'warn' | 'info' | 'system'>('ALL')
const autoScroll = ref(true)
const logBoxRef = ref<HTMLElement | null>(null)
const checking = ref(false)
const downloadingCf = ref(false)
const busyId = ref<string>('')

// Add/Edit modal
const showModal = ref(false)
const addMode = ref<'cloud' | 'create' | 'manual'>('cloud')
const cloudTunnels = ref<Tunnel[]>([])
const loadingCloudTunnels = ref(false)
const cloudLoadError = ref('')
const savingModal = ref(false)
const form = ref({
  id: '',
  name: '',
  tunnelId: '',
  token: '',
  protocol: 'http2',
  autoStart: true,
  startNow: true,
})

const selectedRunner = computed(() =>
  state.runners.find((r) => r.id === selectedId.value) || null,
)

function resolveLogLevel(entry: { stream: string; level?: string; message: string }): string {
  if (entry.level) return entry.level
  if (entry.stream === 'system') return 'system'
  if (/\s(ERR|FTL)\s/.test(entry.message)) return 'error'
  if (/\sWRN\s/.test(entry.message)) return 'warn'
  if (/\sDBG\s/.test(entry.message)) return 'debug'
  return 'info'
}

function logBadgeClass(level: string) {
  switch (level) {
    case 'error':
      return 'bg-rose-500/20 text-rose-300 border border-rose-500/30'
    case 'warn':
      return 'bg-amber-500/20 text-amber-300 border border-amber-500/30'
    case 'system':
      return 'bg-orange-500/20 text-orange-300 border border-orange-500/30'
    case 'debug':
      return 'bg-slate-800 text-slate-400 border border-slate-700'
    default:
      return 'bg-sky-500/15 text-sky-300 border border-sky-500/25'
  }
}

function logTextClass(level: string) {
  switch (level) {
    case 'error':
      return 'text-rose-300'
    case 'warn':
      return 'text-amber-200'
    case 'system':
      return 'text-orange-200'
    case 'debug':
      return 'text-slate-500'
    default:
      return 'text-slate-300'
  }
}

const filteredLogs = computed(() => {
  const list = selectedId.value ? state.logsByRunner[selectedId.value] || [] : []
  const kw = logFilter.value.trim().toLowerCase()
  return list.filter((l) => {
    const lvl = resolveLogLevel(l)
    if (logLevelFilter.value !== 'ALL' && lvl !== logLevelFilter.value) return false
    if (kw && !l.message.toLowerCase().includes(kw)) return false
    return true
  })
})

async function selectRunner(id: string) {
  selectedId.value = id
  try {
    const res = await api.getRunnerLogs(id)
    state.logsByRunner[id] = res.logs || []
    scrollLogs()
  } catch {}
}

function scrollLogs() {
  if (!autoScroll.value) return
  nextTick(() => {
    if (logBoxRef.value) {
      logBoxRef.value.scrollTop = logBoxRef.value.scrollHeight
    }
  })
}

watch(
  () => filteredLogs.value.length,
  () => scrollLogs(),
)

onMounted(() => {
  if (state.runners.length > 0 && !selectedId.value) {
    selectRunner(state.runners[0].id)
  }
})

async function fetchCloudTunnels() {
  loadingCloudTunnels.value = true
  cloudLoadError.value = ''
  try {
    const res = await api.listTunnels()
    cloudTunnels.value = res.tunnels || []
    if (cloudTunnels.value.length > 0 && !form.value.tunnelId) {
      form.value.tunnelId = cloudTunnels.value[0].id
      if (!form.value.name) {
        form.value.name = cloudTunnels.value[0].name
      }
    }
  } catch (err: any) {
    cloudLoadError.value = err.message || '无法拉取云端隧道列表'
  } finally {
    loadingCloudTunnels.value = false
  }
}

function onSelectCloudTunnel() {
  const matched = cloudTunnels.value.find((t) => t.id === form.value.tunnelId)
  if (matched) {
    form.value.name = matched.name
  }
}

function openCreate() {
  addMode.value = state.activeProfile ? 'cloud' : 'manual'
  form.value = {
    id: '',
    name: '',
    tunnelId: '',
    token: '',
    protocol: 'http2',
    autoStart: true,
    startNow: true,
  }
  showModal.value = true
  if (state.activeProfile) {
    fetchCloudTunnels()
  }
}

function openEdit(r: RunnerSnapshot) {
  addMode.value = 'manual'
  form.value = {
    id: r.id,
    name: r.name,
    tunnelId: r.tunnelId || '',
    token: '',
    protocol: r.protocol || 'auto',
    autoStart: r.autoStart,
    startNow: false,
  }
  showModal.value = true
}

async function saveRunner() {
  savingModal.value = true
  try {
    // Mode 1: Select existing cloud tunnel -> backend automatically fetches its Tunnel Token
    if (!form.value.id && addMode.value === 'cloud') {
      if (!form.value.tunnelId) {
        notify('请先选择一个云端 Tunnel', 'warn')
        return
      }
      const res = await api.adoptTunnel(form.value.tunnelId, {
        name: form.value.name.trim(),
        protocol: form.value.protocol,
        autoStart: form.value.autoStart,
        startNow: form.value.startNow,
      })
      const idx = state.runners.findIndex((r) => r.id === res.runner.id)
      if (idx >= 0) state.runners[idx] = res.runner
      else state.runners.push(res.runner)
      showModal.value = false
      if (res.startError) {
        notify(`已自动拉取 Token 并托管，但启动失败：${res.startError}`, 'warn')
      } else {
        notify('已自动拉取 Token 并托管到本机运行！', 'success')
      }
      selectRunner(res.runner.id)
      return
    }

    // Mode 2: Create a brand new cloud tunnel + auto adopt & run locally
    if (!form.value.id && addMode.value === 'create') {
      const tName = form.value.name.trim()
      if (!tName) {
        notify('请输入新隧道名称', 'warn')
        return
      }
      const created = await api.createTunnel(tName)
      const res = await api.adoptTunnel(created.id, {
        name: created.name,
        protocol: form.value.protocol,
        autoStart: form.value.autoStart,
        startNow: form.value.startNow,
      })
      const idx = state.runners.findIndex((r) => r.id === res.runner.id)
      if (idx >= 0) state.runners[idx] = res.runner
      else state.runners.push(res.runner)
      showModal.value = false
      if (res.startError) {
        notify(`已创建云端隧道并托管，但启动失败：${res.startError}`, 'warn')
      } else {
        notify(`已新建隧道「${created.name}」并自动在本机托管运行！`, 'success')
      }
      selectRunner(res.runner.id)
      return
    }

    // Mode 3: Manual token or editing existing runner
    const saved = await api.upsertRunner({
      id: form.value.id || undefined,
      name: form.value.name.trim(),
      tunnelId: form.value.tunnelId.trim() || undefined,
      token: form.value.token.trim(),
      protocol: form.value.protocol,
      autoStart: form.value.autoStart,
    })
    const idx = state.runners.findIndex((r) => r.id === saved.id)
    if (idx >= 0) state.runners[idx] = saved
    else state.runners.push(saved)
    showModal.value = false
    notify('本机隧道配置已保存', 'success')
    if (!form.value.id && form.value.startNow) {
      await handleAction(saved.id, 'start')
    } else if (!selectedId.value) {
      selectRunner(saved.id)
    }
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    savingModal.value = false
  }
}

async function handleAction(id: string, action: 'start' | 'stop' | 'restart') {
  busyId.value = id
  try {
    if (action === 'start') {
      await api.startRunner(id)
      notify('已下发启动指令', 'success')
    } else if (action === 'stop') {
      await api.stopRunner(id)
      notify('已停止本地隧道', 'info')
    } else {
      await api.restartRunner(id)
      notify('正在重启隧道...', 'info')
    }
    if (selectedId.value !== id) {
      await selectRunner(id)
    }
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    busyId.value = ''
  }
}

async function handleDelete(r: RunnerSnapshot) {
  if (!confirm(`确定删除本机托管实例「${r.name}」吗？（不会删除 Cloudflare 云端隧道）`)) return
  try {
    await api.deleteRunner(r.id)
    state.runners = state.runners.filter((item) => item.id !== r.id)
    if (selectedId.value === r.id) {
      selectedId.value = state.runners[0]?.id || ''
    }
    notify('已移除本机托管实例', 'success')
  } catch (err: any) {
    notify(err.message, 'error')
  }
}

async function clearLogs() {
  if (!selectedId.value) return
  try {
    await api.clearRunnerLogs(selectedId.value)
    state.logsByRunner[selectedId.value] = []
  } catch (err: any) {
    notify(err.message, 'error')
  }
}

async function quickDownloadCloudflared() {
  downloadingCf.value = true
  try {
    const res = await api.downloadCloudflared()
    state.cloudflared = res.cloudflaredInfo
    notify(`已自动下载适配当前平台的 cloudflared：${res.cloudflaredInfo.version || ''}`, 'success')
  } catch (err: any) {
    notify(err.message + '（如国内访问 GitHub 较慢，可在「系统设置」填入镜像加速前缀重试）', 'error')
  } finally {
    downloadingCf.value = false
  }
}

async function triggerCheck() {
  checking.value = true
  try {
    const res = await api.checkHealthNow()
    state.network = res.network
    state.runners = res.runners
    notify('健康体检已完成', 'success')
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    checking.value = false
  }
}

function badge(s: string) {
  switch (s) {
    case 'healthy':
      return { label: '健康运行', cls: 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30' }
    case 'starting':
      return { label: '启动中', cls: 'bg-sky-500/15 text-sky-400 border-sky-500/30' }
    case 'degraded':
      return { label: '健康异常', cls: 'bg-amber-500/15 text-amber-400 border-amber-500/30' }
    case 'offline':
      return { label: '断网待恢复', cls: 'bg-rose-500/15 text-rose-400 border-rose-500/30' }
    case 'reconnecting':
      return { label: '自动重连中', cls: 'bg-orange-500/15 text-orange-400 border-orange-500/30' }
    case 'error':
      return { label: '运行错误', cls: 'bg-rose-500/15 text-rose-400 border-rose-500/30' }
    default:
      return { label: '已停止', cls: 'bg-slate-700/40 text-slate-400 border-slate-600/40' }
  }
}
</script>

<template>
  <div class="space-y-6">
    <!-- Header -->
    <div class="flex flex-wrap items-center justify-between gap-4">
      <div>
        <h1 class="text-2xl font-semibold text-white">本机隧道运行与自愈</h1>
        <p class="mt-1 text-sm text-slate-400">
          托管本机 <code class="text-orange-300">cloudflared</code> 进程，实时探测 <code class="text-slate-300">/ready</code> 与网络状态，断网恢复后自动重连
        </p>
      </div>
      <div class="flex items-center gap-2">
        <button
          @click="triggerCheck"
          :disabled="checking"
          class="inline-flex items-center gap-2 rounded-lg border border-slate-700 bg-slate-800 px-3.5 py-2 text-sm text-slate-200 hover:bg-slate-700 disabled:opacity-50 transition"
        >
          <HeartPulse class="h-4 w-4 text-emerald-400" :class="{ 'animate-pulse': checking }" />
          立即健康检测
        </button>
        <button
          @click="openCreate"
          class="inline-flex items-center gap-2 rounded-lg bg-orange-500 px-4 py-2 text-sm font-medium text-white hover:bg-orange-600 transition"
        >
          <Plus class="h-4 w-4" />
          添加本机隧道
        </button>
      </div>
    </div>

    <!-- Missing cloudflared Banner with 1-click Auto Download -->
    <div
      v-if="!state.cloudflared.found"
      class="rounded-xl border border-amber-500/30 bg-amber-500/10 p-4 flex flex-wrap items-center justify-between gap-3"
    >
      <div class="text-sm text-amber-100">
        <div class="font-medium">
          本机尚未检测到 cloudflared 客户端
          <span v-if="state.cloudflared.platform" class="ml-1.5 font-mono text-xs text-amber-300/90">
            ({{ state.cloudflared.platform.os }}/{{ state.cloudflared.platform.arch }})
          </span>
        </div>
        <p class="mt-0.5 text-xs text-amber-200/80">
          运行本机隧道需要对应架构的 <code class="text-amber-100">{{ state.cloudflared.platform?.assetName || 'cloudflared' }}</code>，点击右侧即可自动下载到 <code class="text-amber-100">data/bin/</code>，免手动安装。
        </p>
      </div>
      <button
        @click="quickDownloadCloudflared"
        :disabled="downloadingCf"
        class="inline-flex items-center gap-2 rounded-lg bg-orange-500 px-4 py-2 text-xs font-medium text-white hover:bg-orange-600 disabled:opacity-50 shrink-0 transition"
      >
        <Download class="h-4 w-4" :class="{ 'animate-bounce': downloadingCf }" />
        {{ downloadingCf ? '正在自动下载...' : '一键自动下载 cloudflared' }}
      </button>
    </div>

    <!-- Runners Cards -->
    <div v-if="state.runners.length === 0" class="rounded-xl border border-dashed border-slate-700 bg-slate-900/40 p-12 text-center">
      <Terminal class="mx-auto h-10 w-10 text-slate-600" />
      <p class="mt-3 text-sm text-slate-300">暂无本机托管隧道</p>
      <p class="mt-1 text-xs text-slate-500">
        点击右上角「添加本机隧道」可直接选择或新建云端 Tunnel（自动拉取 Token，无需手动复制）
      </p>
    </div>

    <div v-else class="grid grid-cols-1 gap-4 xl:grid-cols-2">
      <div
        v-for="r in state.runners"
        :key="r.id"
        @click="selectRunner(r.id)"
        class="cursor-pointer rounded-xl border p-4 transition"
        :class="
          selectedId === r.id
            ? 'border-orange-500/60 bg-slate-900 shadow-lg shadow-orange-500/5'
            : 'border-slate-800 bg-slate-900/60 hover:border-slate-700'
        "
      >
        <div class="flex flex-wrap items-start justify-between gap-3">
          <div class="min-w-0">
            <div class="flex items-center gap-2.5">
              <h3 class="text-base font-semibold text-white truncate">{{ r.name }}</h3>
              <span
                class="rounded-full border px-2.5 py-0.5 text-xs font-medium"
                :class="badge(r.state).cls"
              >
                {{ badge(r.state).label }}
              </span>
              <span
                v-if="r.autoStart"
                class="rounded bg-slate-800 px-1.5 py-0.5 text-[11px] text-slate-400"
              >
                自启
              </span>
            </div>
            <div class="mt-1.5 flex flex-wrap gap-x-4 gap-y-1 text-xs text-slate-400">
              <span>协议: <strong class="text-slate-200">{{ r.protocol }}</strong></span>
              <span>HA 连接: <strong :class="r.haConnections > 0 ? 'text-emerald-400' : 'text-slate-400'">{{ r.haConnections }}</strong></span>
              <span>/ready: <strong :class="r.ready ? 'text-emerald-400' : 'text-slate-400'">{{ r.ready ? 'OK' : '未就绪' }}</strong></span>
              <span v-if="r.pid">PID: {{ r.pid }}</span>
              <span v-if="r.metricsPort">Metrics: :{{ r.metricsPort }}</span>
            </div>
          </div>

          <div class="flex items-center gap-1.5" @click.stop>
            <button
              v-if="!r.desiredRunning"
              @click="handleAction(r.id, 'start')"
              :disabled="busyId === r.id"
              title="启动"
              class="inline-flex items-center gap-1 rounded-lg bg-emerald-600 px-2.5 py-1.5 text-xs font-medium text-white hover:bg-emerald-500 disabled:opacity-50"
            >
              <Play class="h-3.5 w-3.5" />
              启动
            </button>
            <button
              v-else
              @click="handleAction(r.id, 'stop')"
              :disabled="busyId === r.id"
              title="停止"
              class="inline-flex items-center gap-1 rounded-lg bg-rose-600/90 px-2.5 py-1.5 text-xs font-medium text-white hover:bg-rose-500 disabled:opacity-50"
            >
              <Square class="h-3.5 w-3.5" />
              停止
            </button>
            <button
              @click="handleAction(r.id, 'restart')"
              :disabled="busyId === r.id"
              title="重启"
              class="rounded-lg border border-slate-700 bg-slate-800 p-1.5 text-slate-300 hover:bg-slate-700"
            >
              <RotateCw class="h-3.5 w-3.5" />
            </button>
            <button
              @click="openEdit(r)"
              title="编辑"
              class="rounded-lg border border-slate-700 bg-slate-800 p-1.5 text-slate-300 hover:bg-slate-700"
            >
              <Edit3 class="h-3.5 w-3.5" />
            </button>
            <button
              @click="handleDelete(r)"
              title="删除"
              class="rounded-lg border border-slate-700 bg-slate-800 p-1.5 text-rose-400 hover:bg-rose-500/20"
            >
              <Trash2 class="h-3.5 w-3.5" />
            </button>
          </div>
        </div>

        <!-- Extra Health Meta -->
        <div class="mt-3 pt-2.5 border-t border-slate-800/80 flex flex-wrap items-center justify-between gap-2 text-[11px] text-slate-500">
          <div class="flex flex-wrap gap-3">
            <span>累计自愈重连: <strong class="text-slate-300">{{ r.reconnectCount }}</strong> 次</span>
            <span v-if="r.consecutiveHealthFails > 0" class="text-amber-400">
              连续异常: {{ r.consecutiveHealthFails }} / {{ state.health.failureThreshold }}
            </span>
            <span v-if="r.lastHealthyAt">最近健康: {{ formatTime(r.lastHealthyAt) }}</span>
          </div>
          <span v-if="r.nextRetryAt" class="text-orange-400">
            下次重试: {{ formatTime(r.nextRetryAt) }}
          </span>
        </div>

        <div
          v-if="r.lastError"
          class="mt-2 rounded-md bg-rose-500/10 border border-rose-500/20 px-2.5 py-1.5 text-xs text-rose-300"
        >
          {{ r.lastError }}
        </div>
      </div>
    </div>

    <!-- Real-time Terminal Logs -->
    <div v-if="selectedRunner" class="rounded-xl border border-slate-800 bg-slate-900/80 overflow-hidden">
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-slate-800 px-4 py-3 bg-slate-900">
        <div class="flex items-center gap-2">
          <Terminal class="h-4 w-4 text-orange-400" />
          <span class="text-sm font-medium text-white">实时运行日志 · {{ selectedRunner.name }}</span>
          <span class="rounded bg-slate-800 px-2 py-0.5 text-[11px] text-slate-400">
            {{ filteredLogs.length }} 行
          </span>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <div class="flex items-center gap-1 rounded-lg bg-slate-950 p-0.5 border border-slate-800">
            <button
              v-for="item in [
                { key: 'ALL', label: '全部' },
                { key: 'error', label: 'ERROR' },
                { key: 'warn', label: 'WARN' },
                { key: 'info', label: 'INFO' },
                { key: 'system', label: 'SYSTEM' },
              ]"
              :key="item.key"
              @click="logLevelFilter = item.key as any"
              class="rounded px-2 py-0.5 text-[11px] font-medium transition"
              :class="
                logLevelFilter === item.key
                  ? 'bg-slate-700 text-white'
                  : 'text-slate-400 hover:text-slate-200'
              "
            >
              {{ item.label }}
            </button>
          </div>
          <input
            v-model="logFilter"
            type="text"
            placeholder="过滤日志关键词..."
            class="rounded-lg border border-slate-700 bg-slate-950 px-2.5 py-1 text-xs text-slate-200 placeholder-slate-500 focus:border-orange-500 focus:outline-none"
          />
          <label class="flex items-center gap-1.5 text-xs text-slate-400 cursor-pointer select-none">
            <input v-model="autoScroll" type="checkbox" class="accent-orange-500" />
            自动滚底
          </label>
          <button
            @click="clearLogs"
            class="rounded-lg border border-slate-700 px-2.5 py-1 text-xs text-slate-300 hover:bg-slate-800"
          >
            清空
          </button>
        </div>
      </div>

      <div
        ref="logBoxRef"
        class="h-80 overflow-y-auto bg-slate-950 p-4 font-mono text-xs leading-relaxed space-y-1"
      >
        <div v-if="filteredLogs.length === 0" class="text-slate-600 text-center py-12">
          暂无日志输出。点击上方「启动」后将实时显示 cloudflared 连接与自愈日志。
        </div>
        <div
          v-for="(entry, idx) in filteredLogs"
          :key="idx"
          class="flex gap-2 break-all"
        >
          <span class="text-slate-600 shrink-0">{{ formatTime(entry.timestamp) }}</span>
          <span
            class="shrink-0 uppercase text-[10px] font-semibold px-1.5 py-0.2 rounded self-start mt-0.5 w-14 text-center"
            :class="logBadgeClass(resolveLogLevel(entry))"
          >
            {{ resolveLogLevel(entry) }}
          </span>
          <span :class="logTextClass(resolveLogLevel(entry))">
            {{ entry.message }}
          </span>
        </div>
      </div>
    </div>

    <!-- Modal: Add / Edit Local Runner -->
    <div
      v-if="showModal"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-xs"
    >
      <div class="w-full max-w-lg rounded-xl border border-slate-700 bg-slate-900 shadow-2xl">
        <div class="flex items-center justify-between border-b border-slate-800 px-5 py-4">
          <h3 class="text-base font-semibold text-white">
            {{ form.id ? '编辑本机隧道' : '添加本机托管隧道' }}
          </h3>
          <button @click="showModal = false" class="text-slate-400 hover:text-white">
            <X class="h-5 w-5" />
          </button>
        </div>
        <form @submit.prevent="saveRunner" class="p-5 space-y-4">
          <!-- Mode Tabs when creating -->
          <div v-if="!form.id" class="grid grid-cols-3 gap-1.5 rounded-lg bg-slate-950 p-1 border border-slate-800">
            <button
              type="button"
              @click="addMode = 'cloud'; fetchCloudTunnels()"
              class="rounded-md py-1.5 text-xs font-medium transition"
              :class="addMode === 'cloud' ? 'bg-orange-500 text-white' : 'text-slate-400 hover:text-slate-200'"
            >
              从云端选择
            </button>
            <button
              type="button"
              @click="addMode = 'create'"
              class="rounded-md py-1.5 text-xs font-medium transition"
              :class="addMode === 'create' ? 'bg-orange-500 text-white' : 'text-slate-400 hover:text-slate-200'"
            >
              新建并托管
            </button>
            <button
              type="button"
              @click="addMode = 'manual'"
              class="rounded-md py-1.5 text-xs font-medium transition"
              :class="addMode === 'manual' ? 'bg-orange-500 text-white' : 'text-slate-400 hover:text-slate-200'"
            >
              手动填 Token
            </button>
          </div>

          <!-- Mode 1: Pick Cloud Tunnel -->
          <template v-if="!form.id && addMode === 'cloud'">
            <div>
              <label class="block text-xs font-medium text-slate-300 mb-1.5">选择云端 Cloudflare Tunnel *</label>
              <div v-if="loadingCloudTunnels" class="text-xs text-slate-400 py-2">
                正在从 Cloudflare 拉取隧道列表...
              </div>
              <div
                v-else-if="cloudLoadError"
                class="rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-xs text-amber-200"
              >
                {{ cloudLoadError }}（请先在「系统设置」配置 API Token 和 Account ID，或切换到「手动填 Token」）
              </div>
              <div
                v-else-if="cloudTunnels.length === 0"
                class="rounded-lg border border-slate-700 bg-slate-950 p-3 text-xs text-slate-400"
              >
                当前账户下暂无云端隧道，可以直接点上方「新建并托管」一键创建！
              </div>
              <select
                v-else
                v-model="form.tunnelId"
                @change="onSelectCloudTunnel"
                required
                class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
              >
                <option v-for="t in cloudTunnels" :key="t.id" :value="t.id">
                  {{ t.name }} ({{ t.status || 'inactive' }})
                </option>
              </select>
              <p class="mt-1.5 text-[11px] text-slate-500">
                无需手动填写 Tunnel Token，提交时自动通过 API 获取并安全保存。
              </p>
            </div>
            <div>
              <label class="block text-xs font-medium text-slate-300 mb-1.5">本机显示名称 *</label>
              <input
                v-model="form.name"
                required
                placeholder="默认与云端隧道同名"
                class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
              />
            </div>
          </template>

          <!-- Mode 2: Create New Cloud Tunnel & Adopt -->
          <template v-else-if="!form.id && addMode === 'create'">
            <div>
              <label class="block text-xs font-medium text-slate-300 mb-1.5">新隧道名称 *</label>
              <input
                v-model="form.name"
                required
                placeholder="例如：my-pc-tunnel"
                class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
              />
              <p class="mt-1.5 text-[11px] text-slate-500">
                将在 Cloudflare 自动新建云端隧道、拉取 Token 并直接托管到本机运行，之后去「Cloudflare Tunnel」添加域名映射即可。
              </p>
            </div>
          </template>

          <!-- Mode 3: Manual Token or Edit -->
          <template v-else>
            <div>
              <label class="block text-xs font-medium text-slate-300 mb-1.5">实例名称 *</label>
              <input
                v-model="form.name"
                required
                placeholder="例如：家里 NAS 穿透"
                class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
              />
            </div>
            <div>
              <label class="block text-xs font-medium text-slate-300 mb-1.5">
                Tunnel Token {{ form.id ? '（留空则保持不变）' : '*' }}
              </label>
              <textarea
                v-model="form.token"
                :required="!form.id"
                rows="3"
                placeholder="eyJhIjoi...（仅在未配置 API 或运行外部隧道时需要手动粘贴）"
                class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-xs text-white focus:border-orange-500 focus:outline-none"
              />
            </div>
          </template>

          <div class="grid grid-cols-2 gap-4">
            <div>
              <label class="block text-xs font-medium text-slate-300 mb-1.5">传输协议</label>
              <select
                v-model="form.protocol"
                class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
              >
                <option value="http2">http2（弱网/防断流推荐）</option>
                <option value="auto">auto（自动）</option>
                <option value="quic">quic（UDP 低延迟）</option>
              </select>
            </div>
            <div class="flex flex-col justify-end gap-1.5 pb-1">
              <label class="flex items-center gap-2 text-xs text-slate-200 cursor-pointer">
                <input v-model="form.autoStart" type="checkbox" class="h-4 w-4 accent-orange-500" />
                面板启动时自动运行
              </label>
              <label v-if="!form.id" class="flex items-center gap-2 text-xs text-slate-200 cursor-pointer">
                <input v-model="form.startNow" type="checkbox" class="h-4 w-4 accent-emerald-500" />
                添加后立即启动隧道
              </label>
            </div>
          </div>
          <div class="flex justify-end gap-2 pt-2">
            <button
              type="button"
              @click="showModal = false"
              class="rounded-lg border border-slate-700 px-4 py-2 text-sm text-slate-300 hover:bg-slate-800"
            >
              取消
            </button>
            <button
              type="submit"
              :disabled="savingModal"
              class="rounded-lg bg-orange-500 px-4 py-2 text-sm font-medium text-white hover:bg-orange-600 disabled:opacity-50"
            >
              {{ savingModal ? '处理中...' : form.id ? '保存修改' : '确认托管' }}
            </button>
          </div>
        </form>
      </div>
    </div>
  </div>
</template>
