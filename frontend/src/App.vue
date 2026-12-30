<script setup lang="ts">
import { ref, reactive, onMounted } from 'vue'
import { Events } from '@wailsio/runtime'
import { ScraperService, Status } from '../bindings/github.com/yeyudekuangxiang/spiderman'
import { Rule, Source, CaptureEvent } from '../bindings/github.com/yeyudekuangxiang/spiderman/internal/scraper/models.js'

// 取值位置下拉选项(值与 Go 端 Source 常量一一对应)。
const sourceOptions = [
  { value: Source.SourceRequestHeader, label: '请求头' },
  { value: Source.SourceRequestJSON, label: '请求体 JSON' },
  { value: Source.SourceRequestForm, label: '请求表单' },
  { value: Source.SourceResponseJSON, label: '响应体 JSON' },
  { value: Source.SourceResponseHeader, label: '响应头' },
]
const sourceLabel = (v: string) => sourceOptions.find(o => o.value === v)?.label ?? v

const status = ref<Status | null>(null)
const rules = ref<Rule[]>([])
const captures = ref<CaptureEvent[]>([])
const toast = ref('')
const busy = ref(false)
let toastTimer: ReturnType<typeof setTimeout>

// 规则编辑器状态。
const editorOpen = ref(false)
const editing = reactive<Rule>(new Rule())

function flash(msg: string) {
  toast.value = msg
  clearTimeout(toastTimer)
  toastTimer = setTimeout(() => (toast.value = ''), 4000)
}

async function refreshStatus() {
  status.value = await ScraperService.GetStatus()
}
async function refreshRules() {
  rules.value = await ScraperService.GetRules()
}

async function start() {
  busy.value = true
  try {
    status.value = await ScraperService.StartProxy()
  } catch (e: any) {
    flash('启动失败：' + (e?.message ?? e))
  } finally {
    busy.value = false
  }
}
async function stop() {
  busy.value = true
  try {
    status.value = await ScraperService.StopProxy()
  } finally {
    busy.value = false
  }
}
async function prepareCA() {
  busy.value = true
  try {
    status.value = await ScraperService.InstallCA()
    flash(status.value?.caReady ? '证书已就绪' : '证书仍未就绪')
  } catch (e: any) {
    flash('准备证书失败：' + (e?.message ?? e))
  } finally {
    busy.value = false
  }
}

function openNew() {
  Object.assign(editing, new Rule({ enabled: true, source: Source.SourceRequestHeader }))
  editorOpen.value = true
}
function openEdit(r: Rule) {
  Object.assign(editing, new Rule(JSON.parse(JSON.stringify(r))))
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
    rules.value = await ScraperService.SaveRule(editing)
    editorOpen.value = false
    flash('已保存')
  } catch (e: any) {
    flash('保存失败：' + (e?.message ?? e))
  }
}
async function removeRule(r: Rule) {
  if (!confirm(`删除规则「${r.name}」？`)) return
  rules.value = await ScraperService.DeleteRule(r.id)
}
async function toggleEnabled(r: Rule) {
  const copy = new Rule(JSON.parse(JSON.stringify(r)))
  copy.enabled = !copy.enabled
  rules.value = await ScraperService.SaveRule(copy)
}

function mask(tok: string) {
  if (tok.length <= 12) return tok
  return tok.slice(0, 6) + '…' + tok.slice(-4)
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
    const ev = CaptureEvent.createFrom(e.data)
    captures.value.unshift(ev)
    if (captures.value.length > 50) captures.value.pop()
    flash(`抓到 ${ev.ruleName} 的 token` + (ev.webhook ? (ev.webhookOk ? '，已回传' : '，回传失败') : ''))
    refreshStatus()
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

    <!-- 证书 / 代理提示 -->
    <section class="card setup">
      <div class="setup-row">
        <span class="badge" :class="status?.caReady ? 'ok' : 'warn'">
          {{ status?.caReady ? '证书就绪' : '证书未就绪' }}
        </span>
        <code v-if="status?.caPath" class="path">{{ status?.caPath }}</code>
        <span v-else-if="status?.caError" class="err">{{ status?.caError }}</span>
        <button class="btn sm" :disabled="busy" @click="prepareCA">准备证书 (mkcert)</button>
      </div>
      <p class="hint">
        抓包前：① 点「准备证书」把本地 CA 装进系统信任库；② 把系统 HTTP 代理设为
        <code>{{ status?.addr || '127.0.0.1:8888' }}</code>；③ 打开对应小程序触发一次请求。用完停止代理并关掉系统代理即可。
      </p>
    </section>

    <!-- 规则 -->
    <section class="card">
      <div class="card-head">
        <h2>抓取规则</h2>
        <button class="btn sm primary" @click="openNew">+ 新增规则</button>
      </div>
      <table class="rules">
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
            <td><span v-if="r.webhook" class="muted">已配置</span><span v-else class="muted">—</span></td>
            <td class="row-actions">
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
      <div class="card-head"><h2>抓取记录</h2></div>
      <ul class="log">
        <li v-for="(c, i) in captures" :key="i">
          <span class="log-time">{{ fmtTime(c.capturedAt) }}</span>
          <span class="log-rule">{{ c.ruleName }}</span>
          <code class="log-token" :title="c.token" @click="copy(c.token)">{{ mask(c.token) }}</code>
          <span v-if="c.webhook" class="badge" :class="c.webhookOk ? 'ok' : 'warn'">
            {{ c.webhookOk ? '已回传' : '回传失败' }}
          </span>
        </li>
        <li v-if="captures.length === 0" class="muted">暂无。启动代理后，命中规则的 token 会出现在这里。</li>
      </ul>
    </section>

    <!-- 编辑器 -->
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

    <transition name="fade">
      <div v-if="toast" class="toast">{{ toast }}</div>
    </transition>
  </div>
</template>

<style>
html, body, #app { margin: 0; height: 100%; }
body {
  background: #14161e;
  color: #e7e9f0;
  font: 14px/1.5 -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif;
}
</style>

<style scoped>
.app { padding: 16px 20px 40px; max-width: 980px; margin: 0 auto; }
.topbar { display: flex; align-items: center; gap: 16px; padding: 8px 0 16px; }
.brand { font-size: 18px; font-weight: 700; }
.status { display: flex; align-items: center; gap: 8px; color: #aab; }
.actions { margin-left: auto; }
.dot { width: 9px; height: 9px; border-radius: 50%; background: #666; display: inline-block; }
.dot.on { background: #35c46a; box-shadow: 0 0 8px #35c46a; }

.card { background: #1c1f2b; border: 1px solid #2a2e3d; border-radius: 10px; padding: 14px 16px; margin-bottom: 16px; }
.card-head { display: flex; align-items: center; justify-content: space-between; margin-bottom: 10px; }
.card-head h2 { font-size: 15px; margin: 0; }
.setup-row { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.hint { color: #8a90a2; font-size: 12.5px; margin: 10px 0 0; }

.btn { background: #2a2e3d; color: #e7e9f0; border: 1px solid #39405a; border-radius: 7px; padding: 7px 14px; cursor: pointer; }
.btn:hover { background: #333a4f; }
.btn.primary { background: #3b6cff; border-color: #3b6cff; }
.btn.primary:hover { background: #2f5be0; }
.btn.sm { padding: 5px 10px; font-size: 13px; }
.btn:disabled { opacity: .5; cursor: not-allowed; }

.rules { width: 100%; border-collapse: collapse; font-size: 13px; }
.rules th, .rules td { text-align: left; padding: 7px 8px; border-bottom: 1px solid #262a38; }
.rules th { color: #8a90a2; font-weight: 600; }
.row-actions { white-space: nowrap; }
.link { background: none; border: none; color: #6ea0ff; cursor: pointer; padding: 2px 6px; }
.link.danger { color: #ff6b6b; }
code { background: #11131b; padding: 1px 6px; border-radius: 4px; color: #c9d1e6; }
.muted { color: #6a7080; }
.center { text-align: center; }

.badge { font-size: 12px; padding: 2px 8px; border-radius: 999px; }
.badge.ok { background: rgba(53,196,106,.15); color: #52d487; }
.badge.warn { background: rgba(255,170,0,.15); color: #ffb020; }
.path { font-size: 12px; }
.err { color: #ff8080; font-size: 12px; }

.log { list-style: none; margin: 0; padding: 0; font-size: 13px; }
.log li { display: flex; align-items: center; gap: 10px; padding: 6px 0; border-bottom: 1px solid #262a38; }
.log-time { color: #6a7080; width: 76px; }
.log-rule { font-weight: 600; min-width: 90px; }
.log-token { cursor: pointer; }

.modal-mask { position: fixed; inset: 0; background: rgba(0,0,0,.5); display: flex; align-items: center; justify-content: center; }
.modal { background: #1c1f2b; border: 1px solid #2a2e3d; border-radius: 12px; padding: 20px; width: 440px; max-width: 92vw; }
.modal h3 { margin: 0 0 14px; }
.modal label { display: block; font-size: 12.5px; color: #aab; margin-bottom: 10px; }
.modal label.inline { display: flex; align-items: center; gap: 8px; }
.modal input, .modal select { width: 100%; box-sizing: border-box; margin-top: 4px; background: #11131b; border: 1px solid #39405a; border-radius: 6px; color: #e7e9f0; padding: 7px 9px; }
.modal label.inline input { width: auto; margin-top: 0; }
.modal-actions { display: flex; justify-content: flex-end; gap: 10px; margin-top: 8px; }

.toast { position: fixed; bottom: 20px; left: 50%; transform: translateX(-50%); background: #2a2e3d; border: 1px solid #39405a; padding: 10px 18px; border-radius: 8px; box-shadow: 0 8px 24px rgba(0,0,0,.4); }
.fade-enter-active, .fade-leave-active { transition: opacity .3s; }
.fade-enter-from, .fade-leave-to { opacity: 0; }
</style>
