<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  Cloud,
  Globe,
  HeartPulse,
  RefreshCw,
  Server,
  ShieldCheck,
  Wifi,
  WifiOff,
} from 'lucide-vue-next'
import { api } from '../api/client'
import { usePanel } from '../composables/usePanel'

const emit = defineEmits<{ (e: 'navigate', tab: string): void }>()
const { state, notify, refreshOverview, formatTime } = usePanel()
const checking = ref(false)

const healthyCount = computed(() => state.runners.filter((r) => r.state === 'healthy').length)
const runningDesiredCount = computed(() => state.runners.filter((r) => r.desiredRunning).length)
const totalReconnects = computed(() =>
  state.runners.reduce((acc, r) => acc + (r.reconnectCount || 0), 0),
)

async function triggerHealthCheck() {
  checking.value = true
  try {
    const res = await api.checkHealthNow()
    state.network = res.network
    state.runners = res.runners
    notify(
      res.network.online
        ? `体检完成：网络在线 (${res.network.latencyMs}ms)`
        : '体检完成：当前处于断网状态',
      res.network.online ? 'success' : 'warn',
    )
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    checking.value = false
  }
}

function stateBadge(s: string) {
  switch (s) {
    case 'healthy':
      return { text: '健康运行', cls: 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30' }
    case 'starting':
      return { text: '启动中', cls: 'bg-sky-500/15 text-sky-400 border-sky-500/30' }
    case 'degraded':
      return { text: '降级/异常', cls: 'bg-amber-500/15 text-amber-400 border-amber-500/30' }
    case 'offline':
      return { text: '断网待重连', cls: 'bg-rose-500/15 text-rose-400 border-rose-500/30' }
    case 'reconnecting':
      return { text: '自动重连中', cls: 'bg-orange-500/15 text-orange-400 border-orange-500/30' }
    case 'error':
      return { text: '启动失败', cls: 'bg-rose-500/15 text-rose-400 border-rose-500/30' }
    default:
      return { text: '已停止', cls: 'bg-slate-700/40 text-slate-400 border-slate-600/40' }
  }
}

function eventColor(level: string) {
  if (level === 'success') return 'text-emerald-400'
  if (level === 'warn') return 'text-amber-400'
  if (level === 'error') return 'text-rose-400'
  return 'text-sky-400'
}
</script>

<template>
  <div class="space-y-6">
    <!-- Header -->
    <div class="flex flex-wrap items-center justify-between gap-4">
      <div>
        <h1 class="text-2xl font-semibold text-white">运行总览</h1>
        <p class="mt-1 text-sm text-slate-400">
          实时监测网络连通性、本机 Tunnel 健康状态与断网自愈记录
        </p>
      </div>
      <div class="flex items-center gap-2">
        <button
          @click="triggerHealthCheck"
          :disabled="checking"
          class="inline-flex items-center gap-2 rounded-lg bg-orange-500 px-4 py-2 text-sm font-medium text-white shadow-sm hover:bg-orange-600 disabled:opacity-50 transition"
        >
          <HeartPulse class="h-4 w-4" :class="{ 'animate-pulse': checking }" />
          {{ checking ? '体检中...' : '立即健康检查' }}
        </button>
        <button
          @click="refreshOverview"
          class="inline-flex items-center gap-2 rounded-lg border border-slate-700 bg-slate-800/80 px-3 py-2 text-sm text-slate-200 hover:bg-slate-700/80 transition"
        >
          <RefreshCw class="h-4 w-4" />
          刷新
        </button>
      </div>
    </div>

    <!-- Setup Reminder Banner -->
    <div
      v-if="!state.activeProfile || !state.cloudflared.found"
      class="rounded-xl border border-amber-500/30 bg-amber-500/10 p-4 text-sm text-amber-200 flex flex-wrap items-center justify-between gap-3"
    >
      <div class="flex items-start gap-3">
        <AlertTriangle class="h-5 w-5 text-amber-400 shrink-0 mt-0.5" />
        <div class="space-y-1">
          <div class="font-medium text-amber-100">首次使用引导</div>
          <div class="text-amber-200/80 space-x-3">
            <span v-if="!state.activeProfile">• 尚未配置 Cloudflare API Token（用于管理云端 Tunnel 与 DNS）</span>
            <span v-if="!state.cloudflared.found">• 本机未检测到 cloudflared（如需在本机一键运行隧道，请安装或在设置中指定路径）</span>
          </div>
        </div>
      </div>
      <button
        @click="emit('navigate', 'settings')"
        class="rounded-lg bg-amber-500/20 border border-amber-400/40 px-3 py-1.5 text-xs font-medium text-amber-100 hover:bg-amber-500/30 transition"
      >
        前往系统设置
      </button>
    </div>

    <!-- KPI Cards -->
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
      <!-- Network -->
      <div class="rounded-xl border border-slate-800 bg-slate-900/70 p-5">
        <div class="flex items-center justify-between">
          <span class="text-xs font-medium uppercase tracking-wider text-slate-400">网络连通状态</span>
          <Wifi v-if="state.network.online" class="h-5 w-5 text-emerald-400" />
          <WifiOff v-else class="h-5 w-5 text-rose-400" />
        </div>
        <div class="mt-3 flex items-baseline gap-2">
          <span
            class="text-2xl font-bold"
            :class="state.network.online ? 'text-emerald-400' : 'text-rose-400'"
          >
            {{ state.network.online ? '在线' : '已断网' }}
          </span>
          <span v-if="state.network.online" class="text-xs text-slate-400">
            {{ state.network.latencyMs }} ms
          </span>
        </div>
        <p class="mt-2 truncate text-xs text-slate-500">
          {{ state.network.online ? `探针: ${state.network.activeTarget || 'Cloudflare'}` : state.network.error || '等待网络恢复...' }}
        </p>
      </div>

      <!-- Local Runners -->
      <div
        @click="emit('navigate', 'runners')"
        class="cursor-pointer rounded-xl border border-slate-800 bg-slate-900/70 p-5 hover:border-slate-700 transition"
      >
        <div class="flex items-center justify-between">
          <span class="text-xs font-medium uppercase tracking-wider text-slate-400">本机健康隧道</span>
          <Server class="h-5 w-5 text-orange-400" />
        </div>
        <div class="mt-3 flex items-baseline gap-2">
          <span class="text-2xl font-bold text-white">{{ healthyCount }}</span>
          <span class="text-sm text-slate-400">/ {{ runningDesiredCount }} 运行中（共 {{ state.runners.length }}）</span>
        </div>
        <p class="mt-2 text-xs text-slate-500">
          累计自愈重连 {{ totalReconnects }} 次
        </p>
      </div>

      <!-- Health Supervisor -->
      <div
        @click="emit('navigate', 'settings')"
        class="cursor-pointer rounded-xl border border-slate-800 bg-slate-900/70 p-5 hover:border-slate-700 transition"
      >
        <div class="flex items-center justify-between">
          <span class="text-xs font-medium uppercase tracking-wider text-slate-400">断网自动重连</span>
          <ShieldCheck
            class="h-5 w-5"
            :class="state.health.enabled ? 'text-emerald-400' : 'text-slate-500'"
          />
        </div>
        <div class="mt-3 flex items-baseline gap-2">
          <span class="text-2xl font-bold text-white">
            {{ state.health.enabled ? '已开启' : '已暂停' }}
          </span>
        </div>
        <p class="mt-2 text-xs text-slate-500">
          每 {{ state.health.checkIntervalSec }}s 检查 · 连续 {{ state.health.failureThreshold }} 次异常自愈
        </p>
      </div>

      <!-- Cloudflared & Profile -->
      <div
        @click="emit('navigate', 'settings')"
        class="cursor-pointer rounded-xl border border-slate-800 bg-slate-900/70 p-5 hover:border-slate-700 transition"
      >
        <div class="flex items-center justify-between">
          <span class="text-xs font-medium uppercase tracking-wider text-slate-400">当前 API 账号</span>
          <Cloud class="h-5 w-5 text-sky-400" />
        </div>
        <div class="mt-3 truncate text-lg font-semibold text-white">
          {{ state.activeProfile?.name || '未配置' }}
        </div>
        <p class="mt-2 truncate text-xs text-slate-500">
          cloudflared: {{ state.cloudflared.found ? (state.cloudflared.version || '已就绪') : '未检测到' }}
        </p>
      </div>
    </div>

    <!-- Main 2-column grid -->
    <div class="grid grid-cols-1 gap-6 lg:grid-cols-5">
      <!-- Local Runners Snapshot -->
      <div class="lg:col-span-3 rounded-xl border border-slate-800 bg-slate-900/70 p-5">
        <div class="flex items-center justify-between mb-4">
          <h2 class="text-base font-semibold text-white flex items-center gap-2">
            <Activity class="h-4 w-4 text-orange-400" />
            本机托管隧道状态
          </h2>
          <button
            @click="emit('navigate', 'runners')"
            class="text-xs text-orange-400 hover:text-orange-300"
          >
            管理本机隧道 →
          </button>
        </div>

        <div v-if="state.runners.length === 0" class="py-10 text-center text-sm text-slate-500">
          还没有托管的本机隧道。你可以去
          <button @click="emit('navigate', 'tunnels')" class="text-orange-400 hover:underline">
            Cloudflare Tunnel
          </button>
          一键托管，或在
          <button @click="emit('navigate', 'runners')" class="text-orange-400 hover:underline">
            本机运行
          </button>
          中手动添加 Token。
        </div>

        <div v-else class="space-y-3">
          <div
            v-for="r in state.runners"
            :key="r.id"
            class="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-slate-800 bg-slate-950/60 p-3.5"
          >
            <div class="min-w-0">
              <div class="flex items-center gap-2">
                <span class="font-medium text-white truncate">{{ r.name }}</span>
                <span
                  class="rounded-full border px-2 py-0.5 text-[11px] font-medium"
                  :class="stateBadge(r.state).cls"
                >
                  {{ stateBadge(r.state).text }}
                </span>
              </div>
              <div class="mt-1 flex flex-wrap items-center gap-3 text-xs text-slate-400">
                <span>协议: {{ r.protocol }}</span>
                <span v-if="r.pid">PID: {{ r.pid }}</span>
                <span>HA 连接: {{ r.haConnections }}</span>
                <span>自愈重连: {{ r.reconnectCount }} 次</span>
              </div>
              <p v-if="r.lastError" class="mt-1 text-xs text-rose-400 truncate max-w-md">
                {{ r.lastError }}
              </p>
            </div>
            <button
              @click="emit('navigate', 'runners')"
              class="rounded-lg border border-slate-700 px-3 py-1.5 text-xs text-slate-300 hover:bg-slate-800"
            >
              详情与日志
            </button>
          </div>
        </div>

        <!-- Quick Shortcuts -->
        <div class="mt-5 pt-4 border-t border-slate-800 grid grid-cols-2 gap-3">
          <button
            @click="emit('navigate', 'tunnels')"
            class="flex items-center gap-2.5 rounded-lg border border-slate-800 bg-slate-950/50 p-3 text-left hover:border-orange-500/40 transition"
          >
            <Cloud class="h-5 w-5 text-orange-400 shrink-0" />
            <div>
              <div class="text-sm font-medium text-white">管理云端 Tunnel</div>
              <div class="text-xs text-slate-400">配置域名映射并自动同步 DNS</div>
            </div>
          </button>
          <button
            @click="emit('navigate', 'dns')"
            class="flex items-center gap-2.5 rounded-lg border border-slate-800 bg-slate-950/50 p-3 text-left hover:border-sky-500/40 transition"
          >
            <Globe class="h-5 w-5 text-sky-400 shrink-0" />
            <div>
              <div class="text-sm font-medium text-white">管理 DNS 记录</div>
              <div class="text-xs text-slate-400">快速增删改查解析与橙云代理</div>
            </div>
          </button>
        </div>
      </div>

      <!-- Health & Auto-Reconnect Events Timeline -->
      <div class="lg:col-span-2 rounded-xl border border-slate-800 bg-slate-900/70 p-5 flex flex-col">
        <div class="flex items-center justify-between mb-4">
          <h2 class="text-base font-semibold text-white flex items-center gap-2">
            <CheckCircle2 class="h-4 w-4 text-emerald-400" />
            健康与自愈事件流
          </h2>
          <span class="text-xs text-slate-500">实时推送</span>
        </div>

        <div v-if="state.events.length === 0" class="py-10 text-center text-sm text-slate-500">
          暂无事件记录，系统正在后台持续监控网络与隧道健康。
        </div>

        <div v-else class="space-y-2.5 max-h-[380px] overflow-y-auto pr-1">
          <div
            v-for="ev in state.events.slice(0, 25)"
            :key="ev.id"
            class="rounded-lg border border-slate-800/80 bg-slate-950/50 p-2.5 text-xs"
          >
            <div class="flex items-center justify-between gap-2">
              <span class="font-medium" :class="eventColor(ev.level)">
                {{ ev.runnerName ? `[${ev.runnerName}]` : '[网络监控]' }}
              </span>
              <span class="text-[11px] text-slate-500">{{ formatTime(ev.timestamp) }}</span>
            </div>
            <p class="mt-1 text-slate-300 leading-relaxed">{{ ev.message }}</p>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
