<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  Cloud,
  CloudOff,
  Edit3,
  Globe,
  Plus,
  RefreshCw,
  Search,
  Trash2,
  X,
} from 'lucide-vue-next'
import { api } from '../api/client'
import { usePanel } from '../composables/usePanel'
import type { DNSRecord, Zone } from '../types'

const emit = defineEmits<{ (e: 'navigate', tab: string): void }>()
const { notify } = usePanel()

const zones = ref<Zone[]>([])
const selectedZoneId = ref('')
const records = ref<DNSRecord[]>([])
const loadingZones = ref(false)
const loadingRecords = ref(false)
const loadError = ref('')

const searchQuery = ref('')
const typeFilter = ref('ALL')

// Add/Edit Modal
const showModal = ref(false)
const saving = ref(false)
const form = ref({
  id: '',
  type: 'A',
  name: '',
  content: '',
  ttl: 1,
  proxied: true,
  priority: 10,
  comment: '',
})

const recordTypes = ['ALL', 'A', 'AAAA', 'CNAME', 'TXT', 'MX', 'NS', 'SRV', 'CAA']
const editableTypes = ['A', 'AAAA', 'CNAME', 'TXT', 'MX', 'NS', 'SRV', 'CAA']
const proxiableTypes = new Set(['A', 'AAAA', 'CNAME'])

const selectedZone = computed(() => zones.value.find((z) => z.id === selectedZoneId.value) || null)

const filteredRecords = computed(() => {
  const kw = searchQuery.value.trim().toLowerCase()
  return records.value.filter((r) => {
    if (typeFilter.value !== 'ALL' && r.type !== typeFilter.value) return false
    if (!kw) return true
    return (
      r.name.toLowerCase().includes(kw) ||
      r.content.toLowerCase().includes(kw) ||
      (r.comment || '').toLowerCase().includes(kw)
    )
  })
})

async function loadZones() {
  loadingZones.value = true
  loadError.value = ''
  try {
    const res = await api.listZones()
    zones.value = res.zones || []
    if (zones.value.length > 0 && !selectedZoneId.value) {
      selectedZoneId.value = zones.value[0].id
    }
  } catch (err: any) {
    loadError.value = err.message
  } finally {
    loadingZones.value = false
  }
}

async function loadRecords() {
  if (!selectedZoneId.value) return
  loadingRecords.value = true
  try {
    const res = await api.listDNS(selectedZoneId.value)
    records.value = res.records || []
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    loadingRecords.value = false
  }
}

watch(selectedZoneId, () => {
  loadRecords()
})

onMounted(() => {
  loadZones()
})

function openCreate() {
  form.value = {
    id: '',
    type: 'A',
    name: '',
    content: '',
    ttl: 1,
    proxied: true,
    priority: 10,
    comment: '',
  }
  showModal.value = true
}

function openEdit(r: DNSRecord) {
  form.value = {
    id: r.id,
    type: r.type,
    name: r.name,
    content: r.content,
    ttl: r.ttl || 1,
    proxied: r.proxied,
    priority: r.priority ?? 10,
    comment: r.comment || '',
  }
  showModal.value = true
}

async function saveRecord() {
  if (!selectedZoneId.value) return
  saving.value = true
  try {
    const payload: any = {
      type: form.value.type,
      name: form.value.name.trim(),
      content: form.value.content.trim(),
      ttl: Number(form.value.ttl) || 1,
      comment: form.value.comment.trim(),
    }
    if (proxiableTypes.has(form.value.type)) {
      payload.proxied = form.value.proxied
    }
    if (form.value.type === 'MX' || form.value.type === 'SRV') {
      payload.priority = Number(form.value.priority) || 10
    }

    if (form.value.id) {
      await api.updateDNS(selectedZoneId.value, form.value.id, payload)
      notify('DNS 记录已更新', 'success')
    } else {
      await api.createDNS(selectedZoneId.value, payload)
      notify('DNS 记录已添加', 'success')
    }
    showModal.value = false
    await loadRecords()
  } catch (err: any) {
    notify(err.message, 'error')
  } finally {
    saving.value = false
  }
}

async function toggleProxy(r: DNSRecord) {
  if (!r.proxiable || !selectedZoneId.value) return
  try {
    const updated = await api.updateDNS(selectedZoneId.value, r.id, {
      type: r.type,
      name: r.name,
      content: r.content,
      ttl: r.ttl || 1,
      proxied: !r.proxied,
      comment: r.comment || '',
    })
    const idx = records.value.findIndex((item) => item.id === r.id)
    if (idx >= 0) records.value[idx] = updated
    notify(`${r.name} 已${updated.proxied ? '开启橙云代理' : '切换为仅 DNS'}`, 'success')
  } catch (err: any) {
    notify(err.message, 'error')
  }
}

async function deleteRecord(r: DNSRecord) {
  if (!selectedZoneId.value) return
  if (!confirm(`确定删除 ${r.type} 记录「${r.name}」吗？`)) return
  try {
    await api.deleteDNS(selectedZoneId.value, r.id)
    records.value = records.value.filter((item) => item.id !== r.id)
    notify('DNS 记录已删除', 'success')
  } catch (err: any) {
    notify(err.message, 'error')
  }
}

function formatTTL(ttl: number) {
  if (ttl === 1) return '自动'
  if (ttl < 60) return `${ttl}s`
  if (ttl < 3600) return `${Math.round(ttl / 60)} 分钟`
  return `${Math.round(ttl / 3600)} 小时`
}
</script>

<template>
  <div class="space-y-6">
    <!-- Header -->
    <div class="flex flex-wrap items-center justify-between gap-4">
      <div>
        <h1 class="text-2xl font-semibold text-white">DNS 记录管理</h1>
        <p class="mt-1 text-sm text-slate-400">
          按域名（Zone）查看、添加、编辑与删除 Cloudflare DNS 解析记录
        </p>
      </div>
      <div class="flex items-center gap-2">
        <button
          @click="loadRecords"
          :disabled="loadingRecords || !selectedZoneId"
          class="inline-flex items-center gap-2 rounded-lg border border-slate-700 bg-slate-800 px-3 py-2 text-sm text-slate-200 hover:bg-slate-700 disabled:opacity-50"
        >
          <RefreshCw class="h-4 w-4" :class="{ 'animate-spin': loadingRecords }" />
          刷新
        </button>
        <button
          @click="openCreate"
          :disabled="!selectedZoneId"
          class="inline-flex items-center gap-2 rounded-lg bg-orange-500 px-4 py-2 text-sm font-medium text-white hover:bg-orange-600 disabled:opacity-50"
        >
          <Plus class="h-4 w-4" />
          添加记录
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
        前往系统设置
      </button>
    </div>

    <!-- Zone selector + Search -->
    <div v-else class="space-y-4">
      <div class="flex flex-wrap items-center gap-3 rounded-xl border border-slate-800 bg-slate-900/70 p-4">
        <div class="flex items-center gap-2 min-w-[220px]">
          <Globe class="h-4 w-4 text-sky-400 shrink-0" />
          <select
            v-model="selectedZoneId"
            class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm font-medium text-white focus:border-orange-500 focus:outline-none"
          >
            <option v-if="loadingZones" value="">加载域名中...</option>
            <option v-else-if="zones.length === 0" value="">暂无可用域名</option>
            <option v-for="z in zones" :key="z.id" :value="z.id">
              {{ z.name }} ({{ z.status }})
            </option>
          </select>
        </div>

        <div class="relative flex-1 min-w-[200px]">
          <Search class="pointer-events-none absolute left-3 top-2.5 h-4 w-4 text-slate-500" />
          <input
            v-model="searchQuery"
            placeholder="搜索主机名、记录值或备注..."
            class="w-full rounded-lg border border-slate-700 bg-slate-950 pl-9 pr-3 py-2 text-sm text-white placeholder-slate-500 focus:border-orange-500 focus:outline-none"
          />
        </div>

        <div class="flex flex-wrap items-center gap-1">
          <button
            v-for="t in recordTypes"
            :key="t"
            @click="typeFilter = t"
            class="rounded-md px-2.5 py-1.5 text-xs font-medium transition"
            :class="
              typeFilter === t
                ? 'bg-orange-500 text-white'
                : 'bg-slate-800/80 text-slate-400 hover:text-slate-200'
            "
          >
            {{ t === 'ALL' ? '全部' : t }}
          </button>
        </div>
      </div>

      <!-- Records Table -->
      <div class="overflow-x-auto rounded-xl border border-slate-800 bg-slate-900/70">
        <table class="w-full text-left text-sm">
          <thead class="border-b border-slate-800 bg-slate-900 text-xs uppercase text-slate-400">
            <tr>
              <th class="px-4 py-3 w-20">类型</th>
              <th class="px-4 py-3">名称</th>
              <th class="px-4 py-3">内容</th>
              <th class="px-4 py-3 w-28">代理状态</th>
              <th class="px-4 py-3 w-24">TTL</th>
              <th class="px-4 py-3 w-28 text-right">操作</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-slate-800/70">
            <tr v-if="loadingRecords">
              <td colspan="6" class="px-4 py-12 text-center text-slate-500">正在加载 DNS 记录...</td>
            </tr>
            <tr v-else-if="filteredRecords.length === 0">
              <td colspan="6" class="px-4 py-12 text-center text-slate-500">
                暂无匹配的 DNS 记录
              </td>
            </tr>
            <tr
              v-for="r in filteredRecords"
              :key="r.id"
              class="hover:bg-slate-800/40 transition"
            >
              <td class="px-4 py-3">
                <span class="rounded bg-slate-800 px-2 py-0.5 font-mono text-xs font-semibold text-sky-300">
                  {{ r.type }}
                </span>
              </td>
              <td class="px-4 py-3">
                <div class="font-medium text-white break-all">{{ r.name }}</div>
                <div v-if="r.comment" class="text-xs text-slate-500 mt-0.5">{{ r.comment }}</div>
              </td>
              <td class="px-4 py-3 font-mono text-xs text-slate-300 break-all max-w-md">
                {{ r.content }}
              </td>
              <td class="px-4 py-3">
                <button
                  v-if="r.proxiable"
                  @click="toggleProxy(r)"
                  class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-xs font-medium transition"
                  :class="
                    r.proxied
                      ? 'bg-orange-500/15 text-orange-400 border border-orange-500/30 hover:bg-orange-500/25'
                      : 'bg-slate-800 text-slate-400 border border-slate-700 hover:bg-slate-700'
                  "
                  title="点击切换橙云代理"
                >
                  <Cloud v-if="r.proxied" class="h-3.5 w-3.5" />
                  <CloudOff v-else class="h-3.5 w-3.5" />
                  {{ r.proxied ? '已代理' : '仅 DNS' }}
                </button>
                <span v-else class="text-xs text-slate-500">仅 DNS</span>
              </td>
              <td class="px-4 py-3 text-xs text-slate-400">
                {{ formatTTL(r.ttl) }}
              </td>
              <td class="px-4 py-3 text-right">
                <div class="inline-flex items-center gap-1.5">
                  <button
                    @click="openEdit(r)"
                    class="rounded-md border border-slate-700 bg-slate-800 p-1.5 text-slate-300 hover:bg-slate-700"
                    title="编辑"
                  >
                    <Edit3 class="h-3.5 w-3.5" />
                  </button>
                  <button
                    @click="deleteRecord(r)"
                    class="rounded-md border border-slate-700 bg-slate-800 p-1.5 text-rose-400 hover:bg-rose-500/20"
                    title="删除"
                  >
                    <Trash2 class="h-3.5 w-3.5" />
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Modal: Add / Edit DNS -->
    <div
      v-if="showModal"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-xs"
    >
      <div class="w-full max-w-lg rounded-xl border border-slate-700 bg-slate-900 shadow-2xl">
        <div class="flex items-center justify-between border-b border-slate-800 px-5 py-4">
          <h3 class="text-base font-semibold text-white">
            {{ form.id ? '编辑 DNS 记录' : '添加 DNS 记录' }}
            <span v-if="selectedZone" class="text-xs font-normal text-slate-400 ml-1">({{ selectedZone.name }})</span>
          </h3>
          <button @click="showModal = false" class="text-slate-400 hover:text-white">
            <X class="h-5 w-5" />
          </button>
        </div>

        <form @submit.prevent="saveRecord" class="p-5 space-y-4">
          <div class="grid grid-cols-3 gap-3">
            <div>
              <label class="block text-xs font-medium text-slate-300 mb-1.5">类型 *</label>
              <select
                v-model="form.type"
                class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
              >
                <option v-for="t in editableTypes" :key="t" :value="t">{{ t }}</option>
              </select>
            </div>
            <div class="col-span-2">
              <label class="block text-xs font-medium text-slate-300 mb-1.5">名称（@ 表示根域名）*</label>
              <input
                v-model="form.name"
                required
                placeholder="www 或 app.example.com"
                class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
              />
            </div>
          </div>

          <div>
            <label class="block text-xs font-medium text-slate-300 mb-1.5">记录值 (Content) *</label>
            <input
              v-model="form.content"
              required
              :placeholder="form.type === 'A' ? '1.2.3.4' : form.type === 'CNAME' ? 'target.example.com' : '记录内容'"
              class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-sm text-white focus:border-orange-500 focus:outline-none"
            />
          </div>

          <div class="grid grid-cols-2 gap-4">
            <div>
              <label class="block text-xs font-medium text-slate-300 mb-1.5">TTL</label>
              <select
                v-model.number="form.ttl"
                class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
              >
                <option :value="1">自动 (Auto)</option>
                <option :value="60">1 分钟</option>
                <option :value="300">5 分钟</option>
                <option :value="600">10 分钟</option>
                <option :value="1800">30 分钟</option>
                <option :value="3600">1 小时</option>
                <option :value="86400">1 天</option>
              </select>
            </div>

            <div v-if="proxiableTypes.has(form.type)" class="flex items-end pb-2">
              <label class="flex items-center gap-2 text-sm text-slate-200 cursor-pointer">
                <input v-model="form.proxied" type="checkbox" class="h-4 w-4 accent-orange-500" />
                开启 Cloudflare 橙云代理
              </label>
            </div>

            <div v-if="form.type === 'MX' || form.type === 'SRV'">
              <label class="block text-xs font-medium text-slate-300 mb-1.5">优先级</label>
              <input
                v-model.number="form.priority"
                type="number"
                class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
              />
            </div>
          </div>

          <div>
            <label class="block text-xs font-medium text-slate-300 mb-1.5">备注（可选）</label>
            <input
              v-model="form.comment"
              placeholder="用途说明"
              class="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-white focus:border-orange-500 focus:outline-none"
            />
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
              :disabled="saving"
              class="rounded-lg bg-orange-500 px-4 py-2 text-sm font-medium text-white hover:bg-orange-600 disabled:opacity-50"
            >
              {{ saving ? '保存中...' : '保存记录' }}
            </button>
          </div>
        </form>
      </div>
    </div>
  </div>
</template>
