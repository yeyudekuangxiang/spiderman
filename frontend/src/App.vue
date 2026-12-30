<script setup lang="ts">
import { ref, reactive, onMounted } from 'vue'
import { Events } from '@wailsio/runtime'
import { ScraperService } from '../bindings/github.com/yeyudekuangxiang/spiderman'
import type { Status } from '../bindings/github.com/yeyudekuangxiang/spiderman'
import { Source, type Rule, type CaptureEvent } from '../bindings/github.com/yeyudekuangxiang/spiderman/internal/scraper/models.js'

const sourceOptions: { value: Source; label: string }[] = [
  { value: Source.SourceRequestHeader, label: '请求头' },
  { value: Source.SourceRequestJSON, label: '请求体 JSON' },
  { value: Source.SourceRequestForm, label: '请求表单' },
  { value: Source.SourceResponseJSON, label: '响应体 JSON' },
  { value: Source.SourceResponseHeader, label: '响应头' },
]
const sourceLabel = (v: Source) => sourceOptions.find(o => o.value === v)?.label ?? v

function emptyRule(init: Partial<Rule> = {}): Rule {
  return {
    id: '', name: '', domain: '', path: '', method: '',
    source: Source.SourceRequestHeader, key: '', webhook: '', enabled: true,
    ...init,
  }
}

const status = ref<Status | null>(null)
const rules = ref<Rule[]>([])
const captures = ref<CaptureEvent[]>([])
const toast = ref('')
const busy = ref(false)
let toastTimer: ReturnType<typeof setTimeout>

const editorOpen = ref(false)
const editing = reactive<Rule>(emptyRule())

const detailOpen = ref(false)
const detailItem = ref<CaptureEvent | null>(null)

function flash(msg: string) {
  toast.value = msg
  clearTimeout(toastTimer)
  toastTimer = setTimeout(() => (toast.value = ''), 4000)
}

async function refreshStatus() {
  status.value = await ScraperService.GetStatus()
}
async function refreshRules() {
  rules.value = (await ScraperService.GetRules()) ?? []
}

async function wrap(fn: () => Promise<Status>, okMsg?: string, errPrefix = '操作失败') {
  busy.value = true
  try {
    status.value = await fn()
    if (okMsg) flash(okMsg)
  } catch (e: any) {
    flash(errPrefix + '：' + (e?.message ?? e))
  } finally {
    busy.value = false
  }
}
const start = () => wrap(() => ScraperService.StartProxy(), undefined, '启动失败')
const stop = () => wrap(() => ScraperService.StopProxy())
const trustCA = () => wrap(() => ScraperService.TrustCA(), '已处理证书信任', '信任失败')
const untrustCA = () => wrap(() => ScraperService.UntrustCA(), '已移除信任', '移除失败')
const setProxy = () => wrap(() => ScraperService.SetSystemProxy(), '系统代理已开启', '开启失败')
const restoreProxy = () => wrap(() => ScraperService.RestoreSystemProxy(), '系统代理已关闭', '关闭失败')

function openNew() {
  Object.assign(editing, emptyRule())
  editorOpen.value = true
}
function openEdit(r: Rule) {
  Object.assign(editing, emptyRule(), JSON.parse(JSON.stringify(r)))
  editorOpen.value = true
}
function closeEditor() {
  editorOpen.value = false
}
async function saveRule() {
  if (!editing.name || !editing.domain || !editing.key) {
    flash('名称、域名、取值 Key 必填')
    return
  }
  try {
    rules.value = (await ScraperService.SaveRule({ ...editing })) ?? []
    editorOpen.value = false
    flash('已保存')
  } catch (e: any) {
    flash('保存失败：' + (e?.message ?? e))
  }
}
async function removeRule(r: Rule) {
  if (!confirm(`删除规则「${r.name}」？`)) return
  rules.value = (await ScraperService.DeleteRule(r.id)) ?? []
}
async function toggleEnabled(r: Rule) {
  rules.value = (await ScraperService.SaveRule({ ...r, enabled: !r.enabled })) ?? []
}

async function exportRules() {
  try {
    const p = await ScraperService.ExportRules()
    flash(p ? '已导出到 ' + p : '已取消')
  } catch (e: any) {
    flash('导出失败：' + (e?.message ?? e))
  }
}
async function importRules() {
  try {
    const res = await ScraperService.ImportRules()
    if (res.cancelled) return
    rules.value = res.rules ?? []
    flash('已导入 ' + res.count + ' 条规则')
  } catch (e: any) {
    flash('导入失败：' + (e?.message ?? e))
  }
}

function openDetail(c: CaptureEvent) {
  detailItem.value = c
  detailOpen.value = true
}
function mask(tok: string) {
  if (tok.length <= 14) return tok
  return tok.slice(0, 8) + '…' + tok.slice(-4)
}
function copy(text: string) {
  navigator.clipboard?.writeText(text).then(() => flash('已复制到剪贴板'))
}
function fmtTime(iso: string) {
  const d = new Date(iso)
  return isNaN(d.getTime()) ? iso : d.toLocaleTimeString()
}

onMounted(async () => {
  await Promise.all([refreshStatus(), refreshRules()])
  Events.On('token:captured', (e: { data: any }) => {
    const ev = e.data as CaptureEvent
    captures.value.unshift(ev)
    if (captures.value.length > 50) captures.value.pop()
    flash(`抓到 ${ev.ruleName} 的 token` + (ev.webhook ? (ev.webhookOk ? '，已回传' : '，回传失败') : ''))
  })
})
</script>

<template>
  <div class="app">
    <header class="topbar">
      <div class="brand">🕷 Spiderman</div>
      <div class="status">
        <span class="dot" :class="{ on: status?.running }"></span>
        <span v-if="status?.running">监听中 · {{ status?.addr }}</span>
        <span v-else>未运行</span>
      </div>
      <div class="actions">
        <button v-if="!status?.running" class="btn primary" :disabled="busy" @click="start">启动代理</button>
        <button v-else class="btn" :disabled="busy" @click="stop">停止</button>
      </div>
    </header>

    <!-- 证书 + 系统代理 -->
    <section class="card">
      <div class="setup-row">
        <span class="badge" :class="status?.caTrusted ? 'ok' : 'warn'">
          {{ status?.caTrusted ? '证书已信任' : '证书未信任' }}
        </span>
        <code v-if="status?.caPath" class="path ellipsis">{{ status?.caPath }}</code>
        <span class="spacer"></span>
        <button v-if="!status?.caTrusted" class="btn sm primary" :disabled="busy" @click="trustCA">信任证书</button>
        <button v-else class="btn sm" :disabled="busy" @click="untrustCA">移除信任</button>
      </div>
      <div class="setup-row">
        <span class="badge" :class="status?.proxyOn ? 'ok' : 'warn'">
          {{ status?.proxyOn ? '系统代理已开' : '系统代理未开' }}
        </span>
        <span class="muted">→ <code>{{ status?.addr || '127.0.0.1:8888' }}</code></span>
        <span class="spacer"></span>
        <button v-if="!status?.proxyOn" class="btn sm primary" :disabled="busy" @click="setProxy">开启系统代理</button>
        <button v-else class="btn sm" :disabled="busy" @click="restoreProxy">关闭系统代理</button>
      </div>
      <p v-if="status?.error" class="err">{{ status?.error }}</p>
      <p class="hint">
        ① 点「信任证书」把本地 CA 装进当前用户信任库（弹一次系统授权框，支持指纹或密码）；
        ② 点「开启系统代理」（mac 需输一次密码）；③ 启动代理后打开小程序触发请求。关闭软件时会自动还原系统代理。
      </p>
    </section>

    <!-- 规则 -->
    <section class="card">
      <div class="card-head">
        <h2>抓取规则</h2>
        <span class="spacer"></span>
        <button class="btn sm" @click="importRules">导入</button>
        <button class="btn sm" @click="exportRules">导出</button>
        <button class="btn sm primary" @click="openNew">+ 新增规则</button>
      </div>
      <table class="grid">
        <thead>
          <tr>
            <th>启用</th><th>名称</th><th>域名</th><th>路径</th><th>方法</th>
            <th>取值位置</th><th>Key</th><th>Webhook</th><th></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="r in rules" :key="r.id">
            <td><input type="checkbox" :checked="r.enabled" @change="toggleEnabled(r)" /></td>
            <td>{{ r.name }}</td>
            <td><code>{{ r.domain }}</code></td>
            <td><code v-if="r.path">{{ r.path }}</code><span v-else class="muted">任意</span></td>
            <td>{{ r.method || '任意' }}</td>
            <td>{{ sourceLabel(r.source) }}</td>
            <td><code>{{ r.key }}</code></td>
            <td><span class="muted">{{ r.webhook ? '已配置' : '—' }}</span></td>
            <td class="row-ops">
              <button class="link" @click="openEdit(r)">编辑</button>
              <button class="link danger" @click="removeRule(r)">删除</button>
            </td>
          </tr>
          <tr v-if="rules.length === 0">
            <td colspan="9" class="muted center">还没有规则，点「新增规则」创建一条。</td>
          </tr>
        </tbody>
      </table>
    </section>

    <!-- 抓取记录 -->
    <section class="card">
      <div class="card-head"><h2>抓取记录</h2><span class="muted">点一条可查看请求全文</span></div>
      <ul class="log">
        <li v-for="(c, i) in captures" :key="i" class="clickable" @click="openDetail(c)">
          <span class="log-time">{{ fmtTime(c.capturedAt) }}</span>
          <span class="log-rule">{{ c.ruleName }}</span>
          <code class="log-token">{{ mask(c.token) }}</code>
          <span class="spacer"></span>
          <span v-if="c.webhook" class="badge" :class="c.webhookOk ? 'ok' : 'warn'">
            {{ c.webhookOk ? '已回传' : '回传失败' }}
          </span>
        </li>
        <li v-if="captures.length === 0" class="muted">暂无。启动代理后，命中规则的 token 会出现在这里。</li>
      </ul>
    </section>

    <!-- 规则编辑器 -->
    <div v-if="editorOpen" class="modal-mask" @click.self="closeEditor">
      <div class="modal">
        <h3>{{ editing.id ? '编辑规则' : '新增规则' }}</h3>
        <label>名称 *<input v-model="editing.name" placeholder="如 长泰-我的号" /></label>
        <label>域名 *<input v-model="editing.domain" placeholder="api.crm.chamshare.cn" /></label>
        <label>路径（空=只匹配域名）<input v-model="editing.path" placeholder="/daySign" /></label>
        <label>方法（空=任意）<input v-model="editing.method" placeholder="POST" /></label>
        <label>取值位置
          <select v-model="editing.source">
            <option v-for="o in sourceOptions" :key="o.value" :value="o.value">{{ o.label }}</option>
          </select>
        </label>
        <label>Key *
          <input v-model="editing.key" placeholder="X-App-Token 或 body.data.list[0].token" />
        </label>
        <label>Webhook（命中后回传的地址，可空）
          <input v-model="editing.webhook" placeholder="https://checkin.../api/intake/xxxx" />
        </label>
        <label class="inline"><input type="checkbox" v-model="editing.enabled" /> 启用</label>
        <div class="modal-actions">
          <button class="btn" @click="closeEditor">取消</button>
          <button class="btn primary" @click="saveRule">保存</button>
        </div>
      </div>
    </div>

    <!-- 抓取详情 -->
    <div v-if="detailOpen && detailItem" class="modal-mask" @click.self="detailOpen = false">
      <div class="modal wide">
        <h3>{{ detailItem.ruleName }} · {{ detailItem.method }} {{ sourceLabel(detailItem.source) }}</h3>
        <div class="kv"><span>URL</span><code class="ellipsis">{{ detailItem.url }}</code></div>
        <div class="kv">
          <span>Token</span>
          <code class="token-full">{{ detailItem.token }}</code>
          <button class="btn sm" @click="copy(detailItem.token)">复制</button>
        </div>
        <pre class="dump">{{ detailItem.detail }}</pre>
        <div class="modal-actions">
          <button class="btn" @click="detailOpen = false">关闭</button>
        </div>
      </div>
    </div>

    <transition name="fade">
      <div v-if="toast" class="toast">{{ toast }}</div>
    </transition>
  </div>
</template>

<style>
html, body, #app { margin: 0; height: 100%; }
body {
  background: #f5f7fa;
  color: #1f2328;
  font: 14px/1.5 -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Microsoft YaHei', sans-serif;
}
</style>

<style scoped>
.app { padding: 16px 22px 48px; max-width: 1040px; margin: 0 auto; }
.topbar { display: flex; align-items: center; gap: 14px; padding: 6px 0 16px; }
.brand { font-size: 18px; font-weight: 700; }
.status { display: flex; align-items: center; gap: 8px; color: #6b7280; }
.actions { margin-left: auto; }
.dot { width: 9px; height: 9px; border-radius: 50%; background: #9ca3af; display: inline-block; }
.dot.on { background: #16a34a; box-shadow: 0 0 6px rgba(22,163,74,.6); }

.card { background: #fff; border: 1px solid #e5e7eb; border-radius: 10px; padding: 14px 16px; margin-bottom: 16px; box-shadow: 0 1px 2px rgba(16,24,40,.04); }
.card-head { display: flex; align-items: center; gap: 10px; justify-content: space-between; margin-bottom: 10px; }
.card-head h2 { font-size: 15px; margin: 0; font-weight: 600; }
.setup-row { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; margin-bottom: 8px; }
.setup-row:last-of-type { margin-bottom: 0; }
.spacer { flex: 1; }
.hint { color: #6b7280; font-size: 12.5px; margin: 10px 0 0; line-height: 1.6; }
.err { color: #b42318; font-size: 12.5px; margin: 8px 0 0; }

.btn { background: #fff; color: #1f2328; border: 1px solid #d0d7de; border-radius: 7px; padding: 7px 14px; cursor: pointer; font-size: 13px; }
.btn:hover { background: #f3f4f6; }
.btn.primary { background: #2563eb; border-color: #2563eb; color: #fff; }
.btn.primary:hover { background: #1d4ed8; }
.btn.sm { padding: 5px 11px; }
.btn:disabled { opacity: .5; cursor: not-allowed; }

.grid { width: 100%; border-collapse: collapse; font-size: 13px; }
.grid th, .grid td { text-align: left; padding: 8px 8px; border-bottom: 1px solid #eef0f3; }
.grid th { color: #6b7280; font-weight: 600; }
.row-ops { white-space: nowrap; }
.link { background: none; border: none; color: #2563eb; cursor: pointer; padding: 2px 6px; font-size: 13px; }
.link.danger { color: #dc2626; }
code { background: #eef1f5; padding: 1px 6px; border-radius: 4px; color: #374151; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12.5px; }
.muted { color: #6b7280; font-size: 12.5px; }
.center { text-align: center; }
.ellipsis { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 520px; display: inline-block; vertical-align: bottom; }

.badge { font-size: 12px; padding: 2px 9px; border-radius: 999px; }
.badge.ok { background: rgba(22,163,74,.12); color: #16a34a; }
.badge.warn { background: rgba(217,119,6,.14); color: #b45309; }
.path { font-size: 12px; }

.log { list-style: none; margin: 0; padding: 0; font-size: 13px; }
.log li { display: flex; align-items: center; gap: 10px; padding: 8px 4px; border-bottom: 1px solid #eef0f3; border-radius: 6px; }
.log li.clickable { cursor: pointer; }
.log li.clickable:hover { background: #f6f8fb; }
.log-time { color: #6b7280; width: 78px; }
.log-rule { font-weight: 600; min-width: 90px; }

.modal-mask { position: fixed; inset: 0; background: rgba(17,24,39,.35); display: flex; align-items: center; justify-content: center; padding: 20px; }
.modal { background: #fff; border: 1px solid #e5e7eb; border-radius: 12px; padding: 20px; width: 440px; max-width: 94vw; box-shadow: 0 20px 48px rgba(16,24,40,.22); }
.modal.wide { width: 760px; }
.modal h3 { margin: 0 0 14px; font-size: 16px; }
.modal label { display: block; font-size: 12.5px; color: #6b7280; margin-bottom: 10px; }
.modal label.inline { display: flex; align-items: center; gap: 8px; }
.modal input, .modal select { width: 100%; box-sizing: border-box; margin-top: 4px; background: #fff; border: 1px solid #d0d7de; border-radius: 6px; color: #1f2328; padding: 7px 9px; font-size: 13px; }
.modal label.inline input { width: auto; margin-top: 0; }
.modal-actions { display: flex; justify-content: flex-end; gap: 10px; margin-top: 8px; }
.kv { display: flex; align-items: center; gap: 10px; margin-bottom: 10px; font-size: 13px; }
.kv > span:first-child { color: #6b7280; width: 46px; flex: none; }
.token-full { word-break: break-all; }
.dump { background: #f6f8fa; border: 1px solid #e5e7eb; border-radius: 8px; padding: 12px; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12px; line-height: 1.5; white-space: pre-wrap; word-break: break-all; max-height: 46vh; overflow: auto; margin: 0 0 12px; color: #24292f; }

.toast { position: fixed; bottom: 22px; left: 50%; transform: translateX(-50%); background: #1f2937; color: #fff; padding: 10px 18px; border-radius: 8px; box-shadow: 0 8px 24px rgba(0,0,0,.25); font-size: 13px; }
.fade-enter-active, .fade-leave-active { transition: opacity .3s; }
.fade-enter-from, .fade-leave-to { opacity: 0; }
</style>
