<script setup lang="ts">
import { ref } from 'vue'
import { Cloud, Eye, EyeOff, Lock, ShieldCheck, User } from 'lucide-vue-next'
import { api } from '../api/client'
import { usePanel } from '../composables/usePanel'

const emit = defineEmits<{ (e: 'authenticated'): void }>()
const { state, notify } = usePanel()

const username = ref('admin')
const password = ref('')
const confirmPassword = ref('')
const showPwd = ref(false)
const submitting = ref(false)
const errorMsg = ref('')

async function handleSubmit() {
  errorMsg.value = ''
  if (state.auth.needsSetup) {
    if (password.value.length < 6) {
      errorMsg.value = '管理员密码长度不能少于 6 位'
      return
    }
    if (password.value !== confirmPassword.value) {
      errorMsg.value = '两次输入的密码不一致'
      return
    }
  }

  submitting.value = true
  try {
    if (state.auth.needsSetup) {
      const res = await api.authSetup(username.value.trim(), password.value)
      state.auth.needsSetup = false
      state.auth.enabled = true
      state.auth.authenticated = true
      state.auth.username = res.username
      notify('管理员账号初始化成功，已自动登录', 'success')
    } else {
      const res = await api.authLogin(username.value.trim(), password.value)
      state.auth.authenticated = true
      state.auth.username = res.username
      notify('登录成功', 'success')
    }
    password.value = ''
    confirmPassword.value = ''
    emit('authenticated')
  } catch (err: any) {
    errorMsg.value = err.message || '操作失败'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div class="min-h-screen bg-slate-950 flex items-center justify-center p-4">
    <div class="w-full max-w-md space-y-6">
      <!-- Brand Header -->
      <div class="text-center space-y-2">
        <div
          class="mx-auto flex h-14 w-14 items-center justify-center rounded-2xl bg-gradient-to-br from-orange-500 to-amber-500 text-white shadow-xl shadow-orange-500/20"
        >
          <Cloud class="h-8 w-8" />
        </div>
        <h1 class="text-2xl font-bold tracking-tight text-white">CF-Panel</h1>
        <p class="text-sm text-slate-400">
          {{ state.auth.needsSetup ? '首次启动 · 请设置面板管理员账号密码' : 'Cloudflare Tunnel & DNS 管理面板' }}
        </p>
      </div>

      <!-- Card -->
      <div class="rounded-2xl border border-slate-800 bg-slate-900/80 p-6 shadow-2xl backdrop-blur-sm">
        <div
          v-if="state.auth.needsSetup"
          class="mb-4 rounded-lg border border-orange-500/30 bg-orange-500/10 p-3 text-xs text-orange-200 flex items-start gap-2.5"
        >
          <ShieldCheck class="h-4 w-4 text-orange-400 shrink-0 mt-0.5" />
          <span>为保护你的 Cloudflare API Token 与内网隧道安全，首次使用需先设置管理员密码。</span>
        </div>

        <form @submit.prevent="handleSubmit" class="space-y-4">
          <div>
            <label class="block text-xs font-medium text-slate-300 mb-1.5">用户名</label>
            <div class="relative">
              <User class="pointer-events-none absolute left-3 top-2.5 h-4 w-4 text-slate-500" />
              <input
                v-model="username"
                required
                autocomplete="username"
                placeholder="admin"
                class="w-full rounded-lg border border-slate-700 bg-slate-950 pl-9 pr-3 py-2 text-sm text-white placeholder-slate-500 focus:border-orange-500 focus:outline-none"
              />
            </div>
          </div>

          <div>
            <label class="block text-xs font-medium text-slate-300 mb-1.5">
              {{ state.auth.needsSetup ? '设置密码（至少 6 位）' : '密码' }}
            </label>
            <div class="relative">
              <Lock class="pointer-events-none absolute left-3 top-2.5 h-4 w-4 text-slate-500" />
              <input
                v-model="password"
                :type="showPwd ? 'text' : 'password'"
                required
                :autocomplete="state.auth.needsSetup ? 'new-password' : 'current-password'"
                placeholder="请输入密码"
                class="w-full rounded-lg border border-slate-700 bg-slate-950 pl-9 pr-10 py-2 text-sm text-white placeholder-slate-500 focus:border-orange-500 focus:outline-none"
              />
              <button
                type="button"
                @click="showPwd = !showPwd"
                class="absolute right-2.5 top-2.5 text-slate-500 hover:text-slate-300"
              >
                <EyeOff v-if="showPwd" class="h-4 w-4" />
                <Eye v-else class="h-4 w-4" />
              </button>
            </div>
          </div>

          <div v-if="state.auth.needsSetup">
            <label class="block text-xs font-medium text-slate-300 mb-1.5">确认密码</label>
            <div class="relative">
              <Lock class="pointer-events-none absolute left-3 top-2.5 h-4 w-4 text-slate-500" />
              <input
                v-model="confirmPassword"
                :type="showPwd ? 'text' : 'password'"
                required
                autocomplete="new-password"
                placeholder="请再次输入密码"
                class="w-full rounded-lg border border-slate-700 bg-slate-950 pl-9 pr-3 py-2 text-sm text-white placeholder-slate-500 focus:border-orange-500 focus:outline-none"
              />
            </div>
          </div>

          <div
            v-if="errorMsg"
            class="rounded-lg border border-rose-500/30 bg-rose-500/10 px-3 py-2 text-xs text-rose-300"
          >
            {{ errorMsg }}
          </div>

          <button
            type="submit"
            :disabled="submitting"
            class="w-full rounded-lg bg-orange-500 py-2.5 text-sm font-medium text-white shadow-lg shadow-orange-500/20 hover:bg-orange-600 disabled:opacity-50 transition"
          >
            {{
              submitting
                ? '处理中...'
                : state.auth.needsSetup
                  ? '完成初始化并进入面板'
                  : '登录'
            }}
          </button>
        </form>

        <p class="mt-4 text-center text-[11px] text-slate-500">
          忘记密码？可运行 <code class="text-slate-400">cf-panel -reset-password</code> 重置
        </p>
      </div>
    </div>
  </div>
</template>
