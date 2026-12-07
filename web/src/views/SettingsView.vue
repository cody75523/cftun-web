<script setup lang="ts">
import { onMounted, ref } from 'vue'
import {
  CheckCircle2,
  Download,
  KeyRound,
  Lock,
  Plus,
  RefreshCw,
  Save,
  ShieldCheck,
  Terminal,
  Trash2,
  XCircle,
} from 'lucide-vue-next'
import { api } from '../api/client'
import { usePanel } from '../composables/usePanel'
import type { Account, CloudflaredInfo, HealthConfig, Profile } from '../types'

const { state, notify, refreshOverview } = usePanel()

const profiles = ref<Profile[]>([])
const activeProfileId = ref('')
const cloudflaredPath = ref('')
const cloudflaredInfo = ref<CloudflaredInfo>({ found: false, path: '' })

const profileForm = ref({
  id: '',
  name: '默认 Cloudflare 账号',
  apiToken: '',
  accountId: '',
  accountName: '',
})
const discoveredAccounts = ref<Account[]>([])
const accountWarning = ref('')
const verifying = ref(false)
const savingProfile = ref(false)
const savingCfPath = ref(false)
const downloadingCf = ref(false)
const downloadMirror = ref('')
const savingHealth = ref(false)

const healthForm = ref<HealthConfig>({ ...state.health })
const probeTargetsText = ref('')

// Panel Auth Security Form
const authForm = ref({
  currentPassword: '',
  newUsername: state.auth.username || 'admin',
  newPassword: '',
  confirmPassword: '',
})
const savingAuth = ref(false)
const togglingAuth = ref(false)

async function loadSettings() {
  try {
    const res = await api.getSettings()
    profiles.value = res.profiles || []
    activeProfileId.value = res.activeProfileId || ''
    cloudflaredPath.value = res.cloudflaredPath || ''
    cloudflaredInfo.value = res.cloudflaredInfo
    healthForm.value = { ...res.health }
    probeTargetsText.value = (res.health.probeTargets || []).join(', ')
  } catch (err: any) {
    notify(err.message, 'error')
  }
}

onMounted(() => {
  loadSettings()
})

async function verifyAndFetchAccounts() {
  verifying.value = true
  accountWarning.value = ''
  try {
    const res = await api.verifyToken({
      apiToken: profileForm.value.apiToken.trim() || undefined,
      profileId: profileForm.value.id || undefined,
    })
    discoveredAccounts.value = res.accounts || []
    if (discoveredAccounts.value.length > 0 && !profileForm.value.accountId) {
      profileForm.value.accountId = discoveredAccounts.value[0].id
      profileForm.value.accountName = discoveredAccounts.value[0].name
    }
    if (discoveredAccounts.value.length > 0) {
      const via = res.source === 'zones' ? '（通过域名列表自动提取）' : ''
      notify(
        `Token 验证通过（${res.token.status}），已自动获取 ${discoveredAccounts.value.length} 个账户${via}`,
        'success',
      )
    } else {
      accountWarning.value =
        res.warning || 'Token 有效，但未能自动读取 Account ID，请手动填写或补充权限。'
      notify('Token 有效，但未能自动获取到 Account ID，请查看下方提示', 'warn')
    }
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    verifying.value = false
  }
}

function selectAccount(acc: Account) {
  profileForm.value.accountId = acc.id
  profileForm.value.accountName = acc.name
}

function editProfile(p: Profile) {
  profileForm.value = {
    id: p.id,
    name: p.name,
    apiToken: '',
    accountId: p.accountId,
    accountName: p.accountName || '',
  }
  discoveredAccounts.value = []
}

function resetProfileForm() {
  profileForm.value = {
    id: '',
    name: '新 Cloudflare 账号',
    apiToken: '',
    accountId: '',
    accountName: '',
  }
  discoveredAccounts.value = []
}

async function saveProfile() {
  savingProfile.value = true
  try {
    await api.upsertProfile(profileForm.value)
    notify('API 账号配置已保存', 'success')
    resetProfileForm()
    await loadSettings()
    await refreshOverview()
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    savingProfile.value = false
  }
}

async function activateProfile(id: string) {
  try {
    await api.activateProfile(id)
    activeProfileId.value = id
    notify('已切换当前激活账号', 'success')
    await refreshOverview()
  } catch (err: any) {
    notify(err.message, 'error')
  }
}

async function deleteProfile(p: Profile) {
  if (!confirm(`确定删除账号配置「${p.name}」吗？`)) return
  try {
    await api.deleteProfile(p.id)
    notify('账号配置已删除', 'success')
    await loadSettings()
    await refreshOverview()
  } catch (err: any) {
    notify(err.message, 'error')
  }
}

async function saveCloudflaredPath() {
  savingCfPath.value = true
  try {
    const res = await api.updateCloudflaredPath(cloudflaredPath.value)
    cloudflaredInfo.value = res.cloudflaredInfo
    state.cloudflared = res.cloudflaredInfo
    notify(
      res.cloudflaredInfo.found
        ? `检测成功: ${res.cloudflaredInfo.version || res.cloudflaredInfo.path}`
        : '已保存，但未在该路径检测到 cloudflared',
      res.cloudflaredInfo.found ? 'success' : 'warn',
    )
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    savingCfPath.value = false
  }
}

async function autoDownloadCloudflared() {
  downloadingCf.value = true
  try {
    const res = await api.downloadCloudflared(downloadMirror.value.trim())
    cloudflaredPath.value = res.cloudflaredPath
    cloudflaredInfo.value = res.cloudflaredInfo
    state.cloudflared = res.cloudflaredInfo
    notify(
      `已自动下载并就绪：${res.cloudflaredInfo.version || res.cloudflaredPath}`,
      'success',
    )
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    downloadingCf.value = false
  }
}

async function saveHealthConfig() {
  savingHealth.value = true
  try {
    const targets = probeTargetsText.value
      .split(/[,，\n]/)
      .map((s) => s.trim())
      .filter(Boolean)
    const saved = await api.updateHealthConfig({
      ...healthForm.value,
      probeTargets: targets,
    })
    healthForm.value = { ...saved }
    state.health = { ...saved }
    notify('健康检查与断网自愈策略已更新', 'success')
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    savingHealth.value = false
  }
}

async function saveAuthCredentials() {
  if (authForm.value.newPassword && authForm.value.newPassword !== authForm.value.confirmPassword) {
    notify('两次输入的新密码不一致', 'error')
    return
  }
  savingAuth.value = true
  try {
    const res = await api.authUpdatePassword({
      currentPassword: authForm.value.currentPassword,
      newUsername: authForm.value.newUsername.trim(),
      newPassword: authForm.value.newPassword,
    })
    state.auth.username = res.username
    authForm.value.currentPassword = ''
    authForm.value.newPassword = ''
    authForm.value.confirmPassword = ''
    notify('管理员账号/密码已更新，其他设备会话已自动注销', 'success')
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    savingAuth.value = false
  }
}

async function toggleAuthEnabled(nextEnabled: boolean) {
  if (!authForm.value.currentPassword) {
    notify('请先在下方填写「当前密码」后再切换登录验证开关', 'warn')
    return
  }
  togglingAuth.value = true
  try {
    const res = await api.authToggle(nextEnabled, authForm.value.currentPassword)
    state.auth.enabled = res.enabled
    authForm.value.currentPassword = ''
    notify(res.enabled ? '已开启面板登录验证' : '已关闭面板登录验证', 'success')
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    togglingAuth.value = false
  }
}
</script>

<template>
  <div class="space-y-6 max-w-5xl">
    <div>
      <h1 class="text-2xl font-semibold text-white">系统设置</h1>
      <p class="mt-1 text-sm text-slate-400">
        配置 Cloudflare API Token、本机 cloudflared 路径以及断网恢复自动重连策略
      </p>
    </div>

    <!-- Section 1: Cloudflare API Profiles -->
    <div class="rounded-xl border border-slate-800 bg-slate-900/70 p-5 space-y-5">
      <div class="flex items-center justify-between">
        <h2 class="text-base font-semibold text-white flex items-center gap-2">
          <KeyRound class="h-4 w-4 text-orange-400" />
          Cloudflare API 账号配置
        </h2>
        <button
          v-if="profileForm.id"
          @click="resetProfileForm"
          class="inline-flex items-center gap-1 text-xs text-orange-400 hover:underline"
        >
          <Plus class="h-3.5 w-3.5" />
          新增账号
        </button>
      </div>

      <!-- Existing Profiles -->
      <div v-if="profiles.length > 0" class="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <div
          v-for="p in profiles"
          :key="p.id"
          class="rounded-lg border p-3.5 flex items-center justify-between gap-3"
          :class="
            activeProfileId === p.id
              ? 'border-orange-500/60 bg-orange-500/5'
              : 'border-slate-800 bg-slate-950/60'
          "
        >
          <div class="min-w-0">
            <div class="flex items-center gap-2">
              <span class="font-medium text-white truncate">{{ p.name }}</span>
              <span
                v-if="activeProfileId === p.id"
                class="rounded bg-orange-500/20 px-1.5 py-0.5 text-[10px] font-medium text-orange-300"
              >
                当前使用
              </span>
            </div>
            <div class="mt-1 text-xs text-slate-400 font-mono truncate">
              Token: {{ p.apiTokenMasked || '未填写' }}
            </div>
            <div class="text-xs text-slate-500 font-mono truncate">
              Account: {{ p.accountName ? `${p.accountName} (${p.accountId})` : p.accountId || '未设置' }}
            </div>
          </div>
          <div class="flex items-center gap-1.5 shrink-0">
            <button
              v-if="activeProfileId !== p.id"
              @click="activateProfile(p.id)"
              class="rounded-md bg-slate-800 px-2.5 py-1 text-xs text-slate-200 hover:bg-slate-700"
            >
              切换
            </button>
            <button
              @click="editProfile(p)"
              class="rounded-md border border-slate-700 px-2.5 py-1 text-xs text-slate-300 hover:bg-slate-800"
            >
              编辑
            </button>
            <button
              @click="deleteProfile(p)"
              class="rounded-md border border-slate-700 p-1 text-rose-400 hover:bg-rose-500/20"
            >
              <Trash2 class="h-3.5 w-3.5" />
            </button>
          </div>
        </div>
      </div>

      <!-- Profile Form -->
      <form @submit.prevent="saveProfile" class="rounded-lg border border-slate-800 bg-slate-950/50 p-4 space-y-4">
        <div class="text-xs font-medium text-slate-300">
          {{ profileForm.id ? '编辑账号' : '添加新账号' }}
        </div>
        <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
          <div>
            <label class="block text-xs text-slate-400 mb-1">备注名称</label>
            <input
              v-model="profileForm.name"
              required
              class="w-full rounded-lg border border-slate-700 bg-slate-900 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
            />
          </div>
          <div>
            <label class="block text-xs text-slate-400 mb-1">
              API Token {{ profileForm.id ? '（留空则保持不变）' : '*' }}
            </label>
            <div class="flex gap-2">
              <input
                v-model="profileForm.apiToken"
                :required="!profileForm.id"
                type="password"
                placeholder="在 Cloudflare 后台创建的 API Token"
                class="flex-1 rounded-lg border border-slate-700 bg-slate-900 px-3 py-2 font-mono text-sm text-white focus:border-orange-500 focus:outline-none"
              />
              <button
                type="button"
                @click="verifyAndFetchAccounts"
                :disabled="verifying"
                class="rounded-lg border border-sky-500/40 bg-sky-500/15 px-3 py-2 text-xs font-medium text-sky-300 hover:bg-sky-500/25 shrink-0"
              >
                {{ verifying ? '验证中...' : '验证并拉取 Account' }}
              </button>
            </div>
          </div>
        </div>

        <!-- Auto-fetched Accounts Selector -->
        <div v-if="discoveredAccounts.length > 0" class="flex flex-wrap items-center gap-2 text-xs">
          <span class="text-emerald-400">选择检测到的 Account：</span>
          <button
            v-for="acc in discoveredAccounts"
            :key="acc.id"
            type="button"
            @click="selectAccount(acc)"
            class="rounded-md border px-2.5 py-1 transition"
            :class="
              profileForm.accountId === acc.id
                ? 'border-orange-500 bg-orange-500/20 text-orange-200'
                : 'border-slate-700 bg-slate-900 text-slate-300 hover:border-slate-500'
            "
          >
            {{ acc.name }} ({{ acc.id.slice(0, 8) }}...)
          </button>
        </div>

        <div
          v-if="accountWarning"
          class="rounded-md border border-amber-500/30 bg-amber-500/10 p-3 text-xs text-amber-200 leading-relaxed"
        >
          {{ accountWarning }}
        </div>

        <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
          <div>
            <label class="block text-xs text-slate-400 mb-1">Account ID（管理 Tunnel 必填）</label>
            <input
              v-model="profileForm.accountId"
              placeholder="可点右上角按钮自动拉取"
              class="w-full rounded-lg border border-slate-700 bg-slate-900 px-3 py-2 font-mono text-sm text-white focus:border-orange-500 focus:outline-none"
            />
          </div>
          <div class="flex items-end justify-end">
            <button
              type="submit"
              :disabled="savingProfile"
              class="inline-flex items-center gap-2 rounded-lg bg-orange-500 px-4 py-2 text-sm font-medium text-white hover:bg-orange-600 disabled:opacity-50"
            >
              <Save class="h-4 w-4" />
              {{ savingProfile ? '保存中...' : '保存账号配置' }}
            </button>
          </div>
        </div>

        <div class="rounded-md bg-slate-900/90 border border-slate-800 p-3 text-xs text-slate-400 leading-relaxed">
          <strong class="text-slate-200">API Token 推荐权限（Cloudflare 控制台 → My Profile → API Tokens → Create Custom Token）：</strong><br />
          • Account → <code class="text-orange-300">Cloudflare Tunnel: Edit</code> &nbsp;·&nbsp;
          Account → <code class="text-orange-300">Account Settings: Read</code>（用于自动拉取 Account ID）<br />
          • Zone → <code class="text-sky-300">Zone: Read</code> &nbsp;·&nbsp;
          Zone → <code class="text-sky-300">DNS: Edit</code>
        </div>
      </form>
    </div>

    <!-- Section 2: Local cloudflared Binary -->
    <div class="rounded-xl border border-slate-800 bg-slate-900/70 p-5 space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <h2 class="text-base font-semibold text-white flex items-center gap-2">
          <Terminal class="h-4 w-4 text-sky-400" />
          本机 cloudflared 客户端路径
        </h2>
        <span
          v-if="cloudflaredInfo.platform"
          class="rounded-md bg-slate-800 px-2.5 py-1 font-mono text-xs text-slate-300"
        >
          当前环境: {{ cloudflaredInfo.platform.os }} / {{ cloudflaredInfo.platform.arch }}
          <span v-if="cloudflaredInfo.platform.assetName" class="text-slate-500">
            · {{ cloudflaredInfo.platform.assetName }}
          </span>
        </span>
      </div>

      <div class="flex flex-wrap items-center gap-3">
        <input
          v-model="cloudflaredPath"
          placeholder="留空则自动从 data/bin、当前目录或系统 PATH 检测"
          class="flex-1 min-w-[260px] rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-sm text-white focus:border-orange-500 focus:outline-none"
        />
        <button
          @click="saveCloudflaredPath"
          :disabled="savingCfPath"
          class="inline-flex items-center gap-2 rounded-lg bg-slate-800 border border-slate-700 px-4 py-2 text-sm text-slate-200 hover:bg-slate-700"
        >
          <RefreshCw class="h-4 w-4" :class="{ 'animate-spin': savingCfPath }" />
          保存并检测
        </button>
      </div>

      <!-- One-click auto download bar -->
      <div class="rounded-lg border border-slate-800 bg-slate-950/60 p-3.5 space-y-2.5">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="text-xs text-slate-300">
            <strong>按当前架构一键自动下载官方版本</strong>（免安装，自动保存到 <code class="text-orange-300">data/bin/</code>）
          </div>
          <button
            @click="autoDownloadCloudflared"
            :disabled="downloadingCf"
            class="inline-flex items-center gap-2 rounded-lg bg-orange-500 px-3.5 py-1.5 text-xs font-medium text-white hover:bg-orange-600 disabled:opacity-50 transition"
          >
            <Download class="h-3.5 w-3.5" :class="{ 'animate-bounce': downloadingCf }" />
            {{ downloadingCf ? '正在下载中（约 30-70MB）...' : cloudflaredInfo.found ? '重新下载/更新最新版' : '一键自动下载 cloudflared' }}
          </button>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <input
            v-model="downloadMirror"
            placeholder="可选：GitHub 加速前缀（如 https://ghfast.top/）或完整直链，留空则走 GitHub 官方源"
            class="flex-1 min-w-[240px] rounded-md border border-slate-800 bg-slate-900 px-2.5 py-1.5 font-mono text-xs text-slate-200 placeholder-slate-500 focus:border-orange-500 focus:outline-none"
          />
        </div>
      </div>

      <div
        class="flex items-center gap-2 text-xs rounded-lg p-3 border"
        :class="
          cloudflaredInfo.found
            ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-300'
            : 'border-amber-500/30 bg-amber-500/10 text-amber-300'
        "
      >
        <CheckCircle2 v-if="cloudflaredInfo.found" class="h-4 w-4 shrink-0" />
        <XCircle v-else class="h-4 w-4 shrink-0" />
        <span v-if="cloudflaredInfo.found">
          已检测到：<code>{{ cloudflaredInfo.path }}</code>（{{ cloudflaredInfo.version || '版本未知' }}）
        </span>
        <span v-else>
          {{ cloudflaredInfo.error || '未检测到 cloudflared，点击上方「一键自动下载」即可自动获取对应架构版本' }}
        </span>
      </div>
    </div>

    <!-- Section 3: Health Check & Auto-Reconnect Policy -->
    <div class="rounded-xl border border-slate-800 bg-slate-900/70 p-5 space-y-4">
      <div class="flex items-center justify-between">
        <h2 class="text-base font-semibold text-white flex items-center gap-2">
          <ShieldCheck class="h-4 w-4 text-emerald-400" />
          健康检查与断网恢复自动重连策略
        </h2>
        <label class="flex items-center gap-2 text-sm text-slate-200 cursor-pointer">
          <input v-model="healthForm.enabled" type="checkbox" class="h-4 w-4 accent-emerald-500" />
          启用自动健康监控与自愈
        </label>
      </div>

      <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
        <div>
          <label class="block text-xs text-slate-400 mb-1">体检周期（秒）</label>
          <input
            v-model.number="healthForm.checkIntervalSec"
            type="number"
            min="3"
            class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white"
          />
        </div>
        <div>
          <label class="block text-xs text-slate-400 mb-1">连续失败重启阈值（次）</label>
          <input
            v-model.number="healthForm.failureThreshold"
            type="number"
            min="1"
            class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white"
          />
        </div>
        <div>
          <label class="block text-xs text-slate-400 mb-1">启动宽限期（秒）</label>
          <input
            v-model.number="healthForm.startupGraceSec"
            type="number"
            min="3"
            class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white"
          />
        </div>
        <div>
          <label class="block text-xs text-slate-400 mb-1">断网恢复验证等待（秒）</label>
          <input
            v-model.number="healthForm.netRestoreWaitSec"
            type="number"
            min="2"
            class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white"
          />
          <p class="mt-1 text-[11px] text-slate-500">
            恢复上网后等待该时间，若隧道仍未就绪则强制重启防僵死
          </p>
        </div>
        <div>
          <label class="block text-xs text-slate-400 mb-1">崩溃初始重连退避（秒）</label>
          <input
            v-model.number="healthForm.reconnectBackoffSec"
            type="number"
            min="1"
            class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white"
          />
        </div>
        <div>
          <label class="block text-xs text-slate-400 mb-1">最大退避间隔（秒）</label>
          <input
            v-model.number="healthForm.maxBackoffSec"
            type="number"
            min="5"
            class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white"
          />
        </div>
      </div>

      <div>
        <label class="block text-xs text-slate-400 mb-1">网络连通性探测目标（逗号分隔 host:port，任一连通即视为在线）</label>
        <input
          v-model="probeTargetsText"
          class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-sm text-white"
        />
      </div>

      <div class="flex flex-wrap items-center justify-between gap-3 pt-2">
        <label class="flex items-center gap-2 text-sm text-slate-200 cursor-pointer">
          <input
            v-model="healthForm.autoReconnectOnNetRestore"
            type="checkbox"
            class="h-4 w-4 accent-emerald-500"
          />
          断网恢复后立即检查并在连接僵死时自动重启重连
        </label>
        <button
          @click="saveHealthConfig"
          :disabled="savingHealth"
          class="inline-flex items-center gap-2 rounded-lg bg-emerald-600 px-4 py-2 text-sm font-medium text-white hover:bg-emerald-500 disabled:opacity-50"
        >
          <Save class="h-4 w-4" />
          {{ savingHealth ? '保存中...' : '保存自愈策略' }}
        </button>
      </div>
    </div>

    <!-- Section 4: Panel Login & Security -->
    <div class="rounded-xl border border-slate-800 bg-slate-900/70 p-5 space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <h2 class="text-base font-semibold text-white flex items-center gap-2">
          <Lock class="h-4 w-4 text-orange-400" />
          面板登录验证与安全
        </h2>
        <div class="flex items-center gap-2">
          <span
            class="rounded-full px-2.5 py-0.5 text-xs font-medium border"
            :class="
              state.auth.enabled
                ? 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30'
                : 'bg-amber-500/15 text-amber-300 border-amber-500/30'
            "
          >
            {{ state.auth.enabled ? '登录保护已开启' : '登录保护已关闭' }}
          </span>
          <button
            type="button"
            @click="toggleAuthEnabled(!state.auth.enabled)"
            :disabled="togglingAuth"
            class="rounded-lg border border-slate-700 bg-slate-800 px-3 py-1 text-xs text-slate-200 hover:bg-slate-700 disabled:opacity-50"
          >
            {{ state.auth.enabled ? '关闭登录验证' : '开启登录验证' }}
          </button>
        </div>
      </div>

      <form @submit.prevent="saveAuthCredentials" class="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <div>
          <label class="block text-xs text-slate-400 mb-1">当前密码 *</label>
          <input
            v-model="authForm.currentPassword"
            type="password"
            required
            placeholder="修改账号密码或开关验证时必填"
            class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
          />
        </div>
        <div>
          <label class="block text-xs text-slate-400 mb-1">管理员用户名</label>
          <input
            v-model="authForm.newUsername"
            required
            class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
          />
        </div>
        <div>
          <label class="block text-xs text-slate-400 mb-1">新密码（至少 6 位，不改密码可留空）</label>
          <input
            v-model="authForm.newPassword"
            type="password"
            placeholder="留空则仅修改用户名"
            class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
          />
        </div>
        <div>
          <label class="block text-xs text-slate-400 mb-1">确认新密码</label>
          <input
            v-model="authForm.confirmPassword"
            type="password"
            placeholder="再次输入新密码"
            class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
          />
        </div>
        <div class="sm:col-span-2 flex items-center justify-between pt-1">
          <p class="text-xs text-slate-500">
            如部署在公网、NAS 或穿透外网，强烈建议保持登录保护开启。
          </p>
          <button
            type="submit"
            :disabled="savingAuth"
            class="inline-flex items-center gap-2 rounded-lg bg-orange-500 px-4 py-2 text-sm font-medium text-white hover:bg-orange-600 disabled:opacity-50"
          >
            <Save class="h-4 w-4" />
            {{ savingAuth ? '更新中...' : '更新管理员凭据' }}
          </button>
        </div>
      </form>
    </div>
  </div>
</template>
