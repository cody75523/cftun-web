<script setup lang="ts">
import { onMounted, ref } from 'vue'
import {
  Activity,
  Check,
  Cloud,
  Copy,
  Laptop,
  Plus,
  RefreshCw,
  Route,
  Terminal,
  Trash2,
  X,
} from 'lucide-vue-next'
import { api } from '../api/client'
import { usePanel } from '../composables/usePanel'
import type { IngressRule, ServiceProbeResult, SyncResult, Tunnel } from '../types'

const emit = defineEmits<{ (e: 'navigate', tab: string): void }>()
const { state, notify, refreshOverview, formatTime } = usePanel()

const loading = ref(false)
const tunnels = ref<Tunnel[]>([])
const loadError = ref('')

// Create tunnel modal
const showCreateModal = ref(false)
const newTunnelName = ref('')
const creating = ref(false)

type ServiceScheme = 'http' | 'https' | 'tcp' | 'ssh' | 'rdp' | 'smb' | 'custom'

interface EditableIngressRule {
  hostname: string
  path: string
  scheme: ServiceScheme
  target: string
  noTLSVerify: boolean
}

const serviceSchemes: { value: ServiceScheme; label: string; placeholder: string }[] = [
  { value: 'http', label: 'HTTP', placeholder: '例如: 127.0.0.1:8080' },
  { value: 'https', label: 'HTTPS', placeholder: '例如: 127.0.0.1:8443' },
  { value: 'tcp', label: 'TCP', placeholder: '例如: 127.0.0.1:3306' },
  { value: 'ssh', label: 'SSH', placeholder: '例如: 127.0.0.1:22' },
  { value: 'rdp', label: 'RDP', placeholder: '例如: 127.0.0.1:3389' },
  { value: 'smb', label: 'SMB', placeholder: '例如: 127.0.0.1:445' },
  { value: 'custom', label: '自定义', placeholder: '例如: unix:/var/run/app.sock' },
]

const knownSchemes = new Set<ServiceScheme>(['http', 'https', 'tcp', 'ssh', 'rdp', 'smb'])

function parseServiceField(raw: string): { scheme: ServiceScheme; target: string } {
  const s = (raw || '').trim()
  if (!s) return { scheme: 'http', target: '' }
  const m = s.match(/^([a-zA-Z][a-zA-Z0-9+.-]*):\/\/(.*)$/)
  if (m) {
    const proto = m[1].toLowerCase() as ServiceScheme
    if (knownSchemes.has(proto)) {
      return { scheme: proto, target: m[2] }
    }
  }
  return { scheme: 'custom', target: s }
}

function composeServiceField(rule: EditableIngressRule): string {
  const t = rule.target.trim()
  if (!t) return ''
  if (rule.scheme === 'custom') return t
  return `${rule.scheme}://${t.replace(/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//, '')}`
}

function getSchemePlaceholder(scheme: ServiceScheme): string {
  return serviceSchemes.find((s) => s.value === scheme)?.placeholder || '例如: 127.0.0.1:8080'
}

function getClientAccessCmd(rule: EditableIngressRule): string {
  const host = rule.hostname.trim()
  if (!host) return ''
  if (rule.scheme === 'ssh') {
    return `cloudflared access ssh --hostname ${host}`
  }
  if (rule.scheme === 'tcp' || rule.scheme === 'rdp' || rule.scheme === 'smb') {
    const portMatch = rule.target.match(/:(\d+)$/)
    const fallbackPort = rule.scheme === 'rdp' ? '3389' : rule.scheme === 'smb' ? '445' : '13306'
    const localPort = portMatch ? portMatch[1] : fallbackPort
    return `cloudflared access tcp --hostname ${host} --url 127.0.0.1:${localPort}`
  }
  return ''
}

// Ingress config modal
const showIngressModal = ref(false)
const activeTunnel = ref<Tunnel | null>(null)
const ingressRules = ref<EditableIngressRule[]>([])
const syncDns = ref(true)
const savingIngress = ref(false)
const syncResults = ref<SyncResult[]>([])
const probingIdx = ref<number | null>(null)
const probeResults = ref<Record<number, ServiceProbeResult>>({})

// Command modal
const showCmdModal = ref(false)
const cmdLoading = ref(false)
const cmdData = ref<{ token: string; commands: { windows: string; linux: string; docker: string } } | null>(null)
const copiedKey = ref('')

// Adopt to local runner modal
const showAdoptModal = ref(false)
const adoptForm = ref({
  tunnelId: '',
  name: '',
  protocol: 'http2',
  autoStart: true,
  startNow: true,
})
const adopting = ref(false)

// Delete tunnel confirm modal
const showDeleteModal = ref(false)
const deleteTarget = ref<Tunnel | null>(null)
const deleteCleanupDns = ref(true)
const deleteCleanupLocal = ref(true)
const deletingTunnel = ref(false)

async function loadTunnels() {
  loading.value = true
  loadError.value = ''
  try {
    const res = await api.listTunnels()
    tunnels.value = res.tunnels || []
  } catch (err: any) {
    loadError.value = err.message
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  loadTunnels()
})

async function createTunnel() {
  if (!newTunnelName.value.trim()) return
  creating.value = true
  try {
    await api.createTunnel(newTunnelName.value.trim())
    showCreateModal.value = false
    newTunnelName.value = ''
    notify('Cloudflare Tunnel 创建成功', 'success')
    await loadTunnels()
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    creating.value = false
  }
}

function openDeleteModal(t: Tunnel) {
  deleteTarget.value = t
  deleteCleanupDns.value = true
  deleteCleanupLocal.value = true
  showDeleteModal.value = true
}

async function confirmDeleteTunnel() {
  if (!deleteTarget.value) return
  deletingTunnel.value = true
  try {
    const res = await api.deleteTunnel(deleteTarget.value.id, {
      clean: true,
      cleanupDns: deleteCleanupDns.value,
      cleanupLocal: deleteCleanupLocal.value,
    })
    showDeleteModal.value = false
    const deletedDns = (res.dnsCleanupResults || []).filter((r) => r.action === 'deleted').length
    const failedDns = (res.dnsCleanupResults || []).filter((r) => r.action === 'failed').length
    const parts = [`隧道「${deleteTarget.value.name}」已删除`]
    if (deleteCleanupDns.value) {
      parts.push(`清理关联 DNS ${deletedDns} 条`)
      if (failedDns > 0) parts.push(`${failedDns} 条 DNS 清理失败`)
    }
    if (res.removedLocalRunners > 0) {
      parts.push(`移除本机托管 ${res.removedLocalRunners} 个`)
    }
    notify(parts.join('，'), failedDns > 0 ? 'warn' : 'success')
    await Promise.all([loadTunnels(), refreshOverview()])
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    deletingTunnel.value = false
  }
}

async function openIngress(t: Tunnel) {
  activeTunnel.value = t
  syncResults.value = []
  probeResults.value = {}
  probingIdx.value = null
  showIngressModal.value = true
  try {
    const res = await api.getTunnelConfig(t.id)
    const raw = res.config?.ingress || []
    // Exclude trailing catch-all rule from editable rows
    ingressRules.value = raw
      .filter((r) => Boolean(r.hostname || r.path))
      .map((r) => {
        const parsed = parseServiceField(r.service || '')
        return {
          hostname: r.hostname || '',
          path: r.path || '',
          scheme: parsed.scheme,
          target: parsed.target,
          noTLSVerify: r.originRequest?.noTLSVerify || false,
        }
      })
    if (ingressRules.value.length === 0) {
      addIngressRow()
    }
  } catch (err: any) {
    ingressRules.value = []
    addIngressRow()
    notify('读取当前配置提示: ' + err.message, 'warn')
  }
}

function addIngressRow() {
  ingressRules.value.push({
    hostname: '',
    path: '',
    scheme: 'http',
    target: '',
    noTLSVerify: false,
  })
}

function onTargetInput(idx: number) {
  clearProbeResult(idx)
  const rule = ingressRules.value[idx]
  if (!rule || rule.scheme === 'custom') return
  const m = rule.target.trim().match(/^([a-zA-Z][a-zA-Z0-9+.-]*):\/\/(.*)$/)
  if (m) {
    const proto = m[1].toLowerCase() as ServiceScheme
    if (knownSchemes.has(proto)) {
      rule.scheme = proto
      rule.target = m[2]
    }
  }
}

function removeIngressRow(idx: number) {
  ingressRules.value.splice(idx, 1)
  probeResults.value = {}
}

function clearProbeResult(idx: number) {
  if (probeResults.value[idx]) {
    const next = { ...probeResults.value }
    delete next[idx]
    probeResults.value = next
  }
}

async function testIngressService(idx: number, autoDetect = true) {
  const rule = ingressRules.value[idx]
  const fullService = rule ? composeServiceField(rule) : ''
  if (!fullService) {
    notify('请先填写内网服务地址再测试', 'warn')
    return
  }
  probingIdx.value = idx
  try {
    const res = await api.probeService(
      fullService,
      rule.scheme === 'https' && Boolean(rule.noTLSVerify),
      autoDetect && rule.scheme !== 'custom',
    )
    if (res.reachable && res.detectedScheme && knownSchemes.has(res.detectedScheme as ServiceScheme)) {
      rule.scheme = res.detectedScheme as ServiceScheme
      if (res.detectedScheme === 'https' && res.suggestNoTLSVerify) {
        rule.noTLSVerify = true
      }
    }
    probeResults.value = {
      ...probeResults.value,
      [idx]: res,
    }
  } catch (err: any) {
    probeResults.value = {
      ...probeResults.value,
      [idx]: {
        reachable: false,
        protocol: rule.scheme,
        target: fullService,
        latencyMs: 0,
        message: err.message || '检测失败',
      },
    }
  } finally {
    probingIdx.value = null
  }
}

function onTargetBlur(idx: number) {
  const rule = ingressRules.value[idx]
  if (!rule || rule.scheme === 'custom' || probeResults.value[idx]) return
  const t = rule.target.trim()
  // Automatically detect protocol when user finishes typing a host:port
  if (t.includes(':') && /:\d+$/.test(t)) {
    testIngressService(idx, true)
  }
}

async function saveIngress() {
  if (!activeTunnel.value) return
  savingIngress.value = true
  syncResults.value = []
  try {
    const payload: IngressRule[] = ingressRules.value
      .map((r) => ({
        hostname: r.hostname.trim(),
        path: r.path.trim() || undefined,
        service: composeServiceField(r),
        originRequest: r.scheme === 'https' && r.noTLSVerify ? { noTLSVerify: true } : undefined,
      }))
      .filter((r) => Boolean(r.hostname && r.service))
    const res = await api.updateTunnelConfig(activeTunnel.value.id, payload, syncDns.value)
    syncResults.value = res.syncResults || []
    notify('Tunnel 路由规则已保存并下发至 Cloudflare', 'success')
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    savingIngress.value = false
  }
}

async function openCommands(t: Tunnel) {
  activeTunnel.value = t
  cmdData.value = null
  cmdLoading.value = true
  showCmdModal.value = true
  try {
    cmdData.value = await api.getTunnelToken(t.id)
  } catch (err: any) {
    notify(err.message, 'error')
    showCmdModal.value = false
  } finally {
    cmdLoading.value = false
  }
}

function openAdopt(t: Tunnel) {
  adoptForm.value = {
    tunnelId: t.id,
    name: t.name,
    protocol: 'http2',
    autoStart: true,
    startNow: true,
  }
  showAdoptModal.value = true
}

async function submitAdopt() {
  adopting.value = true
  try {
    const res = await api.adoptTunnel(adoptForm.value.tunnelId, {
      name: adoptForm.value.name,
      protocol: adoptForm.value.protocol,
      autoStart: adoptForm.value.autoStart,
      startNow: adoptForm.value.startNow,
    })
    showAdoptModal.value = false
    if (res.startError) {
      notify(`已添加到本机托管，但启动失败：${res.startError}`, 'warn')
    } else {
      notify('已一键托管到本机运行并开启断网自愈监控！', 'success')
    }
    emit('navigate', 'runners')
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    adopting.value = false
  }
}

async function copyText(key: string, text: string) {
  try {
    await navigator.clipboard.writeText(text)
    copiedKey.value = key
    setTimeout(() => (copiedKey.value = ''), 2000)
  } catch {
    notify('复制失败，请手动复制', 'warn')
  }
}

function tunnelStatusBadge(status: string) {
  switch (status) {
    case 'healthy':
      return 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30'
    case 'degraded':
      return 'bg-amber-500/15 text-amber-400 border-amber-500/30'
    case 'down':
      return 'bg-rose-500/15 text-rose-400 border-rose-500/30'
    default:
      return 'bg-slate-700/40 text-slate-400 border-slate-600/40'
  }
}
</script>

<template>
  <div class="space-y-6">
    <!-- Header -->
    <div class="flex flex-wrap items-center justify-between gap-4">
      <div>
        <h1 class="text-2xl font-semibold text-white">Cloudflare Tunnel 管理</h1>
        <p class="mt-1 text-sm text-slate-400">
          管理云端隧道、配置公共主机名（自动同步 DNS CNAME），并可一键托管到本机运行
        </p>
      </div>
      <div class="flex items-center gap-2">
        <button
          @click="loadTunnels"
          :disabled="loading"
          class="inline-flex items-center gap-2 rounded-lg border border-slate-700 bg-slate-800 px-3 py-2 text-sm text-slate-200 hover:bg-slate-700"
        >
          <RefreshCw class="h-4 w-4" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <button
          @click="showCreateModal = true"
          class="inline-flex items-center gap-2 rounded-lg bg-orange-500 px-4 py-2 text-sm font-medium text-white hover:bg-orange-600"
        >
          <Plus class="h-4 w-4" />
          新建 Tunnel
        </button>
      </div>
    </div>

    <!-- Error Notice -->
    <div
      v-if="loadError"
      class="rounded-xl border border-rose-500/30 bg-rose-500/10 p-4 text-sm text-rose-300 flex items-center justify-between gap-4"
    >
      <span>{{ loadError }}</span>
      <button
        @click="emit('navigate', 'settings')"
        class="rounded-lg bg-rose-500/20 px-3 py-1.5 text-xs text-rose-100 hover:bg-rose-500/30 shrink-0"
      >
        检查 API 设置
      </button>
    </div>

    <!-- Tunnel List -->
    <div v-else-if="loading && tunnels.length === 0" class="py-16 text-center text-sm text-slate-500">
      正在从 Cloudflare 拉取 Tunnel 列表...
    </div>

    <div
      v-else-if="tunnels.length === 0"
      class="rounded-xl border border-dashed border-slate-700 bg-slate-900/40 p-12 text-center"
    >
      <Cloud class="mx-auto h-10 w-10 text-slate-600" />
      <p class="mt-3 text-sm text-slate-300">当前账户下还没有 Cloudflare Tunnel</p>
      <button
        @click="showCreateModal = true"
        class="mt-4 rounded-lg bg-orange-500 px-4 py-2 text-sm font-medium text-white hover:bg-orange-600"
      >
        创建第一个 Tunnel
      </button>
    </div>

    <div v-else class="grid grid-cols-1 gap-4">
      <div
        v-for="t in tunnels"
        :key="t.id"
        class="rounded-xl border border-slate-800 bg-slate-900/70 p-5 flex flex-wrap items-center justify-between gap-4"
      >
        <div class="space-y-1.5 min-w-0">
          <div class="flex items-center gap-2.5 flex-wrap">
            <h3 class="text-base font-semibold text-white">{{ t.name }}</h3>
            <span
              class="rounded-full border px-2.5 py-0.5 text-xs font-medium uppercase"
              :class="tunnelStatusBadge(t.status)"
            >
              {{ t.status || 'inactive' }}
            </span>
            <span class="rounded bg-slate-800 px-2 py-0.5 text-[11px] text-slate-400">
              {{ t.config_src === 'cloudflare' ? '云端托管路由' : '本地配置' }}
            </span>
          </div>
          <div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-slate-400">
            <span class="font-mono text-slate-500">ID: {{ t.id }}</span>
            <span>活跃边缘连接: <strong class="text-slate-200">{{ t.connections?.length || 0 }}</strong></span>
            <span>创建时间: {{ formatTime(t.created_at) }}</span>
          </div>
          <div v-if="t.connections && t.connections.length > 0" class="flex flex-wrap gap-1.5 pt-1">
            <span
              v-for="c in t.connections"
              :key="c.id"
              class="rounded bg-emerald-500/10 border border-emerald-500/20 px-2 py-0.5 text-[11px] text-emerald-300"
            >
              {{ c.colo_name }} · {{ c.origin_ip }}
            </span>
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <button
            @click="openIngress(t)"
            class="inline-flex items-center gap-1.5 rounded-lg bg-orange-500/15 border border-orange-500/30 px-3 py-1.5 text-xs font-medium text-orange-300 hover:bg-orange-500/25"
          >
            <Route class="h-3.5 w-3.5" />
            域名映射 / 路由
          </button>
          <button
            @click="openAdopt(t)"
            class="inline-flex items-center gap-1.5 rounded-lg bg-emerald-500/15 border border-emerald-500/30 px-3 py-1.5 text-xs font-medium text-emerald-300 hover:bg-emerald-500/25"
          >
            <Laptop class="h-3.5 w-3.5" />
            托管到本机运行
          </button>
          <button
            @click="openCommands(t)"
            class="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800 px-3 py-1.5 text-xs text-slate-200 hover:bg-slate-700"
          >
            <Terminal class="h-3.5 w-3.5" />
            运行命令
          </button>
          <button
            @click="openDeleteModal(t)"
            class="rounded-lg border border-slate-700 bg-slate-800 p-1.5 text-rose-400 hover:bg-rose-500/20"
            title="删除隧道"
          >
            <Trash2 class="h-4 w-4" />
          </button>
        </div>
      </div>
    </div>

    <!-- Modal: Create Tunnel -->
    <div
      v-if="showCreateModal"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-xs"
    >
      <div class="w-full max-w-md rounded-xl border border-slate-700 bg-slate-900 shadow-2xl">
        <div class="flex items-center justify-between border-b border-slate-800 px-5 py-4">
          <h3 class="text-base font-semibold text-white">新建 Cloudflare Tunnel</h3>
          <button @click="showCreateModal = false" class="text-slate-400 hover:text-white">
            <X class="h-5 w-5" />
          </button>
        </div>
        <form @submit.prevent="createTunnel" class="p-5 space-y-4">
          <div>
            <label class="block text-xs font-medium text-slate-300 mb-1.5">隧道名称 *</label>
            <input
              v-model="newTunnelName"
              required
              placeholder="例如：home-server"
              class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
            />
            <p class="mt-1.5 text-xs text-slate-500">
              默认创建为云端托管模式（config_src: cloudflare），可直接在网页管理域名路由。
            </p>
          </div>
          <div class="flex justify-end gap-2">
            <button
              type="button"
              @click="showCreateModal = false"
              class="rounded-lg border border-slate-700 px-4 py-2 text-sm text-slate-300 hover:bg-slate-800"
            >
              取消
            </button>
            <button
              type="submit"
              :disabled="creating"
              class="rounded-lg bg-orange-500 px-4 py-2 text-sm font-medium text-white hover:bg-orange-600 disabled:opacity-50"
            >
              {{ creating ? '创建中...' : '确认创建' }}
            </button>
          </div>
        </form>
      </div>
    </div>

    <!-- Modal: Ingress / Public Hostname Config -->
    <div
      v-if="showIngressModal && activeTunnel"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-xs"
    >
      <div class="w-full max-w-5xl max-h-[90vh] flex flex-col rounded-xl border border-slate-700 bg-slate-900 shadow-2xl">
        <div class="flex items-center justify-between border-b border-slate-800 px-5 py-4">
          <div>
            <h3 class="text-base font-semibold text-white">
              域名映射（Public Hostname） · {{ activeTunnel.name }}
            </h3>
            <p class="text-xs text-slate-400 mt-0.5">
              配置外网域名到内网服务的转发规则，底部自动保留 http_status:404 兜底规则
            </p>
          </div>
          <button @click="showIngressModal = false" class="text-slate-400 hover:text-white">
            <X class="h-5 w-5" />
          </button>
        </div>

        <div class="p-5 overflow-y-auto space-y-3 flex-1">
          <div
            v-for="(rule, idx) in ingressRules"
            :key="idx"
            class="grid grid-cols-1 md:grid-cols-12 gap-2.5 items-center rounded-lg border border-slate-800 bg-slate-950/60 p-3"
          >
            <div class="md:col-span-3">
              <label class="block text-[11px] text-slate-500 mb-1">公网域名 (Hostname)</label>
              <input
                v-model="rule.hostname"
                placeholder="例如: app.example.com"
                class="w-full rounded-md border border-slate-700 bg-slate-900 px-2.5 py-1.5 text-xs text-white placeholder-slate-500 focus:border-orange-500 focus:outline-none"
              />
            </div>
            <div class="md:col-span-2">
              <label class="block text-[11px] text-slate-500 mb-1">路径 (可选)</label>
              <input
                v-model="rule.path"
                :disabled="rule.scheme !== 'http' && rule.scheme !== 'https' && rule.scheme !== 'custom'"
                placeholder="例如: /api"
                class="w-full rounded-md border border-slate-700 bg-slate-900 px-2.5 py-1.5 text-xs text-white placeholder-slate-500 disabled:opacity-40 focus:border-orange-500 focus:outline-none"
              />
            </div>
            <div class="md:col-span-5">
              <label class="block text-[11px] text-slate-500 mb-1">协议与内网服务地址 (Service)</label>
              <div class="flex items-center gap-1.5">
                <select
                  v-model="rule.scheme"
                  @change="clearProbeResult(idx)"
                  class="rounded-md border border-slate-700 bg-slate-900 px-2 py-1.5 text-xs font-medium text-orange-300 focus:border-orange-500 focus:outline-none shrink-0"
                >
                  <option v-for="s in serviceSchemes" :key="s.value" :value="s.value">
                    {{ s.label }}
                  </option>
                </select>
                <input
                  v-model="rule.target"
                  @input="onTargetInput(idx)"
                  @blur="onTargetBlur(idx)"
                  :placeholder="getSchemePlaceholder(rule.scheme)"
                  class="flex-1 min-w-0 rounded-md border border-slate-700 bg-slate-900 px-2.5 py-1.5 font-mono text-xs text-white placeholder-slate-500 focus:border-orange-500 focus:outline-none"
                />
                <button
                  type="button"
                  @click="testIngressService(idx, true)"
                  :disabled="probingIdx === idx"
                  title="自动识别后台端口协议并检测连通性"
                  class="inline-flex items-center gap-1 rounded-md border border-slate-700 bg-slate-800 px-2 py-1.5 text-[11px] text-slate-200 hover:border-sky-500/50 hover:text-sky-300 disabled:opacity-50 shrink-0 transition"
                >
                  <Activity class="h-3.5 w-3.5" :class="{ 'animate-pulse text-sky-400': probingIdx === idx }" />
                  {{ probingIdx === idx ? '识别中' : '智能测通' }}
                </button>
              </div>
            </div>
            <div class="md:col-span-2 flex items-center justify-between md:justify-end gap-2 pt-4 md:pt-4">
              <label
                v-if="rule.scheme === 'https'"
                class="flex items-center gap-1 text-[11px] text-slate-400 cursor-pointer"
                title="跳过源站 HTTPS 证书校验"
              >
                <input
                  v-model="rule.noTLSVerify"
                  type="checkbox"
                  @change="clearProbeResult(idx)"
                  class="accent-orange-500"
                />
                忽略TLS
              </label>
              <span v-else class="text-[11px] text-slate-600 uppercase font-mono">{{ rule.scheme }}</span>
              <button
                @click="removeIngressRow(idx)"
                class="rounded p-1 text-rose-400 hover:bg-rose-500/15"
                title="移除规则"
              >
                <Trash2 class="h-4 w-4" />
              </button>
            </div>
            <!-- Non-HTTP client connect helper -->
            <div
              v-if="getClientAccessCmd(rule)"
              class="md:col-span-12 rounded-md border border-slate-800 bg-slate-900/70 px-2.5 py-1.5 text-[11px] text-slate-400 flex flex-wrap items-center justify-between gap-2"
            >
              <span class="truncate">
                客户端连接命令：<code class="text-sky-300">{{ getClientAccessCmd(rule) }}</code>
              </span>
              <button
                type="button"
                @click="copyText(`access-${idx}`, getClientAccessCmd(rule))"
                class="inline-flex items-center gap-1 text-orange-400 hover:text-orange-300 shrink-0"
              >
                <Check v-if="copiedKey === `access-${idx}`" class="h-3 w-3" />
                <Copy v-else class="h-3 w-3" />
                {{ copiedKey === `access-${idx}` ? '已复制' : '复制命令' }}
              </button>
            </div>
            <div
              v-if="probeResults[idx]"
              class="md:col-span-12 rounded-md px-2.5 py-1.5 text-xs border flex items-center justify-between gap-2"
              :class="
                probeResults[idx].reachable
                  ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-300'
                  : probeResults[idx].tlsWarning
                    ? 'border-amber-500/30 bg-amber-500/10 text-amber-200'
                    : 'border-rose-500/30 bg-rose-500/10 text-rose-300'
              "
            >
              <span>
                {{ probeResults[idx].reachable ? '✓' : '✗' }}
                {{ probeResults[idx].message }}
              </span>
              <span v-if="probeResults[idx].target" class="font-mono text-[11px] opacity-75">
                {{ probeResults[idx].target }}
              </span>
            </div>
          </div>

          <button
            @click="addIngressRow"
            class="w-full rounded-lg border border-dashed border-slate-700 py-2 text-xs text-slate-300 hover:border-orange-500/50 hover:text-orange-300 transition"
          >
            + 添加一条域名映射规则
          </button>

          <!-- DNS Sync Feedback -->
          <div
            v-if="syncResults.length > 0"
            class="rounded-lg border border-slate-800 bg-slate-950 p-3 space-y-1.5"
          >
            <div class="text-xs font-medium text-slate-300">DNS 自动同步结果：</div>
            <div
              v-for="sr in syncResults"
              :key="sr.hostname"
              class="flex items-center justify-between text-xs"
            >
              <span class="font-mono text-slate-200">{{ sr.hostname }}</span>
              <span
                :class="
                  sr.action === 'failed'
                    ? 'text-rose-400'
                    : sr.action === 'deleted'
                      ? 'text-amber-300'
                      : sr.action === 'skipped'
                        ? 'text-slate-400'
                        : 'text-emerald-400'
                "
              >
                {{ sr.message }}
              </span>
            </div>
          </div>
        </div>

        <div class="flex flex-wrap items-center justify-between gap-3 border-t border-slate-800 px-5 py-4">
          <label class="flex items-center gap-2 text-xs text-slate-200 cursor-pointer">
            <input v-model="syncDns" type="checkbox" class="h-4 w-4 accent-orange-500" />
            保存时自动同步 Cloudflare DNS CNAME 记录（新增/更新并清理已移除域名的隧道记录）
          </label>
          <div class="flex items-center gap-2">
            <button
              @click="showIngressModal = false"
              class="rounded-lg border border-slate-700 px-4 py-2 text-sm text-slate-300 hover:bg-slate-800"
            >
              关闭
            </button>
            <button
              @click="saveIngress"
              :disabled="savingIngress"
              class="rounded-lg bg-orange-500 px-4 py-2 text-sm font-medium text-white hover:bg-orange-600 disabled:opacity-50"
            >
              {{ savingIngress ? '保存同步中...' : '保存并同步' }}
            </button>
          </div>
        </div>
      </div>
    </div>

    <!-- Modal: Run Commands -->
    <div
      v-if="showCmdModal && activeTunnel"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-xs"
    >
      <div class="w-full max-w-2xl rounded-xl border border-slate-700 bg-slate-900 shadow-2xl">
        <div class="flex items-center justify-between border-b border-slate-800 px-5 py-4">
          <h3 class="text-base font-semibold text-white">运行命令 · {{ activeTunnel.name }}</h3>
          <button @click="showCmdModal = false" class="text-slate-400 hover:text-white">
            <X class="h-5 w-5" />
          </button>
        </div>
        <div class="p-5 space-y-4">
          <div v-if="cmdLoading" class="py-8 text-center text-sm text-slate-400">正在获取 Token...</div>
          <template v-else-if="cmdData">
            <div v-for="(label, key) in { windows: 'Windows', linux: 'Linux / macOS', docker: 'Docker' }" :key="key">
              <div class="flex items-center justify-between mb-1">
                <span class="text-xs font-medium text-slate-300">{{ label }}</span>
                <button
                  @click="copyText(key, cmdData.commands[key as 'windows' | 'linux' | 'docker'])"
                  class="inline-flex items-center gap-1 text-xs text-orange-400 hover:text-orange-300"
                >
                  <Check v-if="copiedKey === key" class="h-3.5 w-3.5" />
                  <Copy v-else class="h-3.5 w-3.5" />
                  {{ copiedKey === key ? '已复制' : '复制' }}
                </button>
              </div>
              <pre class="overflow-x-auto rounded-lg border border-slate-800 bg-slate-950 p-3 font-mono text-xs text-slate-300">{{ cmdData.commands[key as 'windows' | 'linux' | 'docker'] }}</pre>
            </div>
          </template>
        </div>
      </div>
    </div>

    <!-- Modal: Adopt to Local Runner -->
    <div
      v-if="showAdoptModal"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-xs"
    >
      <div class="w-full max-w-md rounded-xl border border-slate-700 bg-slate-900 shadow-2xl">
        <div class="flex items-center justify-between border-b border-slate-800 px-5 py-4">
          <h3 class="text-base font-semibold text-white">一键托管到本机运行</h3>
          <button @click="showAdoptModal = false" class="text-slate-400 hover:text-white">
            <X class="h-5 w-5" />
          </button>
        </div>
        <form @submit.prevent="submitAdopt" class="p-5 space-y-4">
          <p class="text-xs text-slate-400">
            将自动拉取该隧道的 Token 并交给本机面板托管，开启健康检查与断网恢复自动重连。
          </p>
          <div>
            <label class="block text-xs font-medium text-slate-300 mb-1.5">本机实例名称</label>
            <input
              v-model="adoptForm.name"
              required
              class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
            />
          </div>
          <div>
            <label class="block text-xs font-medium text-slate-300 mb-1.5">传输协议</label>
            <select
              v-model="adoptForm.protocol"
              class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
            >
              <option value="http2">http2（推荐，国内网络更稳定）</option>
              <option value="auto">auto（自动）</option>
              <option value="quic">quic（UDP）</option>
            </select>
          </div>
          <div class="space-y-2">
            <label class="flex items-center gap-2 text-sm text-slate-200 cursor-pointer">
              <input v-model="adoptForm.autoStart" type="checkbox" class="h-4 w-4 accent-orange-500" />
              面板启动时自动运行
            </label>
            <label class="flex items-center gap-2 text-sm text-slate-200 cursor-pointer">
              <input v-model="adoptForm.startNow" type="checkbox" class="h-4 w-4 accent-orange-500" />
              托管后立即启动
            </label>
          </div>
          <div class="flex justify-end gap-2 pt-2">
            <button
              type="button"
              @click="showAdoptModal = false"
              class="rounded-lg border border-slate-700 px-4 py-2 text-sm text-slate-300 hover:bg-slate-800"
            >
              取消
            </button>
            <button
              type="submit"
              :disabled="adopting"
              class="rounded-lg bg-emerald-600 px-4 py-2 text-sm font-medium text-white hover:bg-emerald-500 disabled:opacity-50"
            >
              {{ adopting ? '托管中...' : '确认托管' }}
            </button>
          </div>
        </form>
      </div>
    </div>

    <!-- Modal: Confirm Delete Tunnel -->
    <div
      v-if="showDeleteModal && deleteTarget"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-xs"
    >
      <div class="w-full max-w-md rounded-xl border border-slate-700 bg-slate-900 shadow-2xl">
        <div class="flex items-center justify-between border-b border-slate-800 px-5 py-4">
          <h3 class="text-base font-semibold text-white">删除 Cloudflare Tunnel</h3>
          <button @click="showDeleteModal = false" class="text-slate-400 hover:text-white">
            <X class="h-5 w-5" />
          </button>
        </div>
        <div class="p-5 space-y-4">
          <p class="text-sm text-slate-300">
            确定要删除云端隧道 <strong class="text-white">{{ deleteTarget.name }}</strong> 吗？该操作会同步删除 Cloudflare 后台中的此隧道并断开其所有连接。
          </p>
          <div class="rounded-lg border border-slate-800 bg-slate-950/60 p-3.5 space-y-2.5 text-xs text-slate-200">
            <label class="flex items-start gap-2 cursor-pointer">
              <input v-model="deleteCleanupDns" type="checkbox" class="mt-0.5 h-4 w-4 accent-orange-500" />
              <span>
                <strong>同时清理关联的 Cloudflare DNS 记录</strong>
                <span class="block text-slate-500 mt-0.5">
                  仅精准删除指向 <code>{{ deleteTarget.id.slice(0, 8) }}….cfargotunnel.com</code> 的 CNAME 记录
                </span>
              </span>
            </label>
            <label class="flex items-start gap-2 cursor-pointer">
              <input v-model="deleteCleanupLocal" type="checkbox" class="mt-0.5 h-4 w-4 accent-orange-500" />
              <span>
                <strong>同时停止并移除本机关联的托管实例</strong>
              </span>
            </label>
          </div>
          <div class="flex justify-end gap-2 pt-1">
            <button
              type="button"
              @click="showDeleteModal = false"
              class="rounded-lg border border-slate-700 px-4 py-2 text-sm text-slate-300 hover:bg-slate-800"
            >
              取消
            </button>
            <button
              type="button"
              @click="confirmDeleteTunnel"
              :disabled="deletingTunnel"
              class="rounded-lg bg-rose-600 px-4 py-2 text-sm font-medium text-white hover:bg-rose-500 disabled:opacity-50"
            >
              {{ deletingTunnel ? '删除清理中...' : '确认删除' }}
            </button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
