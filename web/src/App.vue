<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import {
  Activity,
  Cloud,
  Globe,
  LayoutDashboard,
  LogOut,
  Radio,
  Server,
  Settings,
  User,
  Wifi,
  WifiOff,
} from 'lucide-vue-next'
import { usePanel } from './composables/usePanel'
import LoginView from './views/LoginView.vue'
import DashboardView from './views/DashboardView.vue'
import LocalRunnersView from './views/LocalRunnersView.vue'
import TunnelsView from './views/TunnelsView.vue'
import DnsView from './views/DnsView.vue'
import SettingsView from './views/SettingsView.vue'

const { state, toasts, checkAuthStatus, logout, refreshOverview, connectSSE, disconnectSSE } =
  usePanel()
const currentTab = ref<'dashboard' | 'runners' | 'tunnels' | 'dns' | 'settings'>('dashboard')

const needsLoginScreen = computed(
  () => state.auth.needsSetup || (state.auth.enabled && !state.auth.authenticated),
)

const navItems = [
  { id: 'dashboard', label: '运行总览', icon: LayoutDashboard },
  { id: 'runners', label: '本机隧道与自愈', icon: Server },
  { id: 'tunnels', label: 'Cloudflare Tunnel', icon: Cloud },
  { id: 'dns', label: 'DNS 记录管理', icon: Globe },
  { id: 'settings', label: '系统设置', icon: Settings },
] as const

function navigate(tab: string) {
  currentTab.value = tab as any
}

async function enterDashboard() {
  await refreshOverview()
  connectSSE()
}

onMounted(async () => {
  await checkAuthStatus()
  if (!needsLoginScreen.value) {
    await enterDashboard()
  }
})

onUnmounted(() => {
  disconnectSSE()
})
</script>

<template>
  <!-- Checking auth state -->
  <div
    v-if="!state.auth.checked"
    class="min-h-screen bg-slate-950 flex items-center justify-center text-sm text-slate-400"
  >
    正在验证会话状态...
  </div>

  <!-- Login / First-time Setup -->
  <LoginView v-else-if="needsLoginScreen" @authenticated="enterDashboard" />

  <!-- Main Dashboard -->
  <div v-else class="min-h-screen bg-slate-950 text-slate-100 flex flex-col md:flex-row">
    <!-- Sidebar -->
    <aside class="w-full md:w-64 border-b md:border-b-0 md:border-r border-slate-800/90 bg-slate-900/60 flex flex-col shrink-0">
      <div class="flex items-center gap-3 px-5 py-4 border-b border-slate-800/80">
        <div class="flex h-9 w-9 items-center justify-center rounded-xl bg-gradient-to-br from-orange-500 to-amber-500 text-white shadow-lg shadow-orange-500/20">
          <Cloud class="h-5 w-5" />
        </div>
        <div>
          <div class="text-base font-bold tracking-tight text-white">CF-Panel</div>
          <div class="text-[11px] text-slate-400">Tunnel &amp; DNS 管理面板</div>
        </div>
      </div>

      <nav class="flex md:flex-col gap-1 p-3 overflow-x-auto">
        <button
          v-for="item in navItems"
          :key="item.id"
          @click="currentTab = item.id"
          class="flex items-center gap-3 rounded-lg px-3.5 py-2.5 text-sm font-medium whitespace-nowrap transition"
          :class="
            currentTab === item.id
              ? 'bg-orange-500/15 text-orange-300 border border-orange-500/30'
              : 'text-slate-400 hover:bg-slate-800/70 hover:text-slate-100 border border-transparent'
          "
        >
          <component :is="item.icon" class="h-4 w-4 shrink-0" />
          <span>{{ item.label }}</span>
          <span
            v-if="item.id === 'runners' && state.runners.length > 0"
            class="ml-auto rounded-full bg-slate-800 px-2 py-0.5 text-[11px] text-slate-300"
          >
            {{ state.runners.length }}
          </span>
        </button>
      </nav>

      <!-- Live Status Footer in Sidebar -->
      <div class="mt-auto hidden md:block p-4 border-t border-slate-800/80 space-y-2.5 text-xs">
        <div class="flex items-center justify-between">
          <span class="text-slate-400 flex items-center gap-1.5">
            <Wifi v-if="state.network.online" class="h-3.5 w-3.5 text-emerald-400" />
            <WifiOff v-else class="h-3.5 w-3.5 text-rose-400" />
            网络状态
          </span>
          <span :class="state.network.online ? 'text-emerald-400 font-medium' : 'text-rose-400 font-medium'">
            {{ state.network.online ? `在线 (${state.network.latencyMs}ms)` : '已断网' }}
          </span>
        </div>
        <div class="flex items-center justify-between">
          <span class="text-slate-400 flex items-center gap-1.5">
            <Radio class="h-3.5 w-3.5" :class="state.sseConnected ? 'text-sky-400' : 'text-slate-600'" />
            实时推送
          </span>
          <span :class="state.sseConnected ? 'text-sky-400' : 'text-slate-500'">
            {{ state.sseConnected ? '已连接' : '重连中' }}
          </span>
        </div>
        <div class="flex items-center justify-between">
          <span class="text-slate-400 flex items-center gap-1.5">
            <Activity class="h-3.5 w-3.5 text-orange-400" />
            断网自愈
          </span>
          <span :class="state.health.enabled ? 'text-emerald-400' : 'text-slate-500'">
            {{ state.health.enabled ? '运行中' : '已关闭' }}
          </span>
        </div>
        <div
          v-if="state.auth.enabled"
          class="pt-2.5 mt-1 border-t border-slate-800/80 flex items-center justify-between"
        >
          <span class="text-slate-300 flex items-center gap-1.5 truncate">
            <User class="h-3.5 w-3.5 text-slate-400 shrink-0" />
            <span class="truncate">{{ state.auth.username || 'admin' }}</span>
          </span>
          <button
            @click="logout"
            class="inline-flex items-center gap-1 rounded px-2 py-1 text-slate-400 hover:bg-slate-800 hover:text-rose-300 transition"
            title="退出登录"
          >
            <LogOut class="h-3.5 w-3.5" />
            退出
          </button>
        </div>
      </div>
    </aside>

    <!-- Main Content -->
    <main class="flex-1 min-w-0 overflow-y-auto">
      <div class="mx-auto max-w-7xl p-5 md:p-8">
        <DashboardView v-if="currentTab === 'dashboard'" @navigate="navigate" />
        <LocalRunnersView v-else-if="currentTab === 'runners'" />
        <TunnelsView v-else-if="currentTab === 'tunnels'" @navigate="navigate" />
        <DnsView v-else-if="currentTab === 'dns'" @navigate="navigate" />
        <SettingsView v-else-if="currentTab === 'settings'" />
      </div>
    </main>
  </div>

  <!-- Toast Notifications -->
  <div class="fixed bottom-5 right-5 z-50 flex flex-col gap-2 max-w-sm">
    <div
      v-for="t in toasts"
      :key="t.id"
      class="rounded-xl border px-4 py-3 text-sm shadow-xl backdrop-blur-md transition"
      :class="{
        'border-emerald-500/40 bg-emerald-950/90 text-emerald-100': t.type === 'success',
        'border-rose-500/40 bg-rose-950/90 text-rose-100': t.type === 'error',
        'border-amber-500/40 bg-amber-950/90 text-amber-100': t.type === 'warn',
        'border-slate-700 bg-slate-900/95 text-slate-100': t.type === 'info',
      }"
    >
      {{ t.message }}
    </div>
  </div>
</template>
