<script setup lang="ts">
import { ref, reactive, onMounted } from 'vue'
import { Events } from '@wailsio/runtime'
import ToastView from './ToastView.vue'
import { ScraperService } from '../bindings/github.com/yeyudekuangxiang/spiderman'
import type { Status } from '../bindings/github.com/yeyudekuangxiang/spiderman'
import { Source, type Rule, type Field, type Condition, type CaptureEvent } from '../bindings/github.com/yeyudekuangxiang/spiderman/internal/scraper/models.js'

const sourceOptions: { value: Source; label: string }[] = [
  { value: Source.SourceRequestHeader, label: '请求头' },
  { value: Source.SourceRequestJSON, label: '请求体 JSON' },
  { value: Source.SourceRequestForm, label: '请求表单' },
  { value: Source.SourceResponseJSON, label: '响应体 JSON' },
  { value: Source.SourceResponseHeader, label: '响应头' },
]
// 取值可以额外选「固定值」：不查流量，填什么就原样发给 webhook。
// 条件是用来比对流量的，固定值没有意义，所以只给取值用。
const fieldSourceOptions: { value: Source; label: string }[] = [
  ...sourceOptions,
  { value: Source.SourceConst, label: '固定值' },
]
const sourceLabel = (v: Source) => fieldSourceOptions.find(o => o.value === v)?.label ?? v
const keyPlaceholder = (s: Source) =>
  s === Source.SourceConst ? '原样回传的值，如 user-01' : 'X-App-Token 或 body.data.list[0].token'

function emptyRule(init: Partial<Rule> = {}): Rule {
  return {
    id: '', name: '', domain: '', path: '', method: '',
    conditions: [],
    fields: [{ name: 'token', source: Source.SourceRequestHeader, key: '', allowEmpty: false }],
    webhook: '', enabled: true,
    ...init,
  }
}

const status = ref<Status | null>(null)
const rules = ref<Rule[]>([])
const captures = ref<CaptureEvent[]>([])
const toast = ref('')
const busy = ref(false)
let toastTimer: ReturnType<typeof setTimeout>

// 绑定生成器把切片类型标成 T[] | null;编辑态里强制为非空数组,方便增删。
type EditRule = Rule & { conditions: Condition[]; fields: Field[] }
const editorOpen = ref(false)
const editing = reactive<EditRule>(emptyRule() as EditRule)

const detailOpen = ref(false)
const detailItem = ref<CaptureEvent | null>(null)

// WKWebView 不弹原生 confirm,用应用内确认框代替。
const confirmState = reactive<{ open: boolean; text: string; onYes: (() => void) | null }>({
  open: false, text: '', onYes: null,
})
function askConfirm(text: string, onYes: () => void) {
  confirmState.text = text
  confirmState.onYes = onYes
  confirmState.open = true
}
function confirmYes() {
  const fn = confirmState.onYes
  confirmState.open = false
  confirmState.onYes = null
  if (fn) fn()
}

function flash(msg: string) {
  toast.value = msg
  clearTimeout(toastTimer)
  toastTimer = setTimeout(() => (toast.value = ''), 4000)
}

async function refreshStatus() { status.value = await ScraperService.GetStatus() }
async function refreshRules() { rules.value = (await ScraperService.GetRules()) ?? [] }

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

// ---- 规则编辑 ----
function openNew() {
  Object.assign(editing, emptyRule())
  editorOpen.value = true
}
function openEdit(r: Rule) {
  Object.assign(editing, emptyRule(), JSON.parse(JSON.stringify(r)))
  if (!editing.conditions) editing.conditions = []
  if (!editing.fields || editing.fields.length === 0) {
    editing.fields = [{ name: 'token', source: Source.SourceRequestHeader, key: '', allowEmpty: false }]
  }
  editorOpen.value = true
}
function closeEditor() { editorOpen.value = false }
function addField() {
  editing.fields.push({ name: '', source: Source.SourceRequestHeader, key: '', allowEmpty: false } as Field)
}
function removeField(i: number) {
  editing.fields.splice(i, 1)
}
function addCondition() {
  if (!editing.conditions) editing.conditions = []
  editing.conditions.push({ name: '', source: Source.SourceRequestJSON, key: '', equals: '' } as Condition)
}
function removeCondition(i: number) {
  editing.conditions?.splice(i, 1)
}
async function saveRule() {
  if (!editing.name || !editing.domain) { flash('名称、域名必填'); return }
  if (!editing.fields.length || editing.fields.some(f => !f.name || !f.key)) {
    flash('每条取值都要有名称和 Key / 固定值，至少一条')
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
function removeRule(r: Rule) {
  askConfirm(`删除规则「${r.name}」？`, async () => {
    rules.value = (await ScraperService.DeleteRule(r.id)) ?? []
    flash('已删除')
  })
}
// 副本名：「原名 副本」，已被占用则依次「原名 副本 2」「原名 副本 3」…；
// 复制的本身就是副本时先去掉旧后缀，避免叠成「原名 副本 副本」。
function copyName(name: string) {
  const base = name.replace(/ 副本( \d+)?$/, '')
  const taken = new Set(rules.value.map(r => r.name))
  let n = 1
  let cand = `${base} 副本`
  while (taken.has(cand)) cand = `${base} 副本 ${++n}`
  return cand
}
// 复制：不弹编辑框，直接按原规则全量克隆一条新规则（ID 留空由后端生成），
// 后端对新 ID 是追加到列表末尾，所以副本总在最下面。
async function copyRule(r: Rule) {
  const dup: Rule = { ...JSON.parse(JSON.stringify(r)), id: '', name: copyName(r.name) }
  try {
    rules.value = (await ScraperService.SaveRule(dup)) ?? []
    flash(`已复制为「${dup.name}」`)
  } catch (e: any) {
    flash('复制失败：' + (e?.message ?? e))
  }
}
async function toggleEnabled(r: Rule) {
  rules.value = (await ScraperService.SaveRule({ ...r, enabled: !r.enabled })) ?? []
}

// 弹一条示例悬浮提示，用来确认提示能浮在微信等应用之上（走真实抓取同一条通道）。
async function testToast() {
  try {
    await ScraperService.TestToast()
  } catch (e: any) {
    flash('测试失败：' + (e?.message ?? e))
  }
}

// ---- 导入导出 ----
async function exportRules() {
  try {
    const p = await ScraperService.ExportRules()
    flash(p ? '已导出到 ' + p : '已取消')
  } catch (e: any) { flash('导出失败：' + (e?.message ?? e)) }
}
async function importRules() {
  try {
    const res = await ScraperService.ImportRules()
    if (res.cancelled) return
    rules.value = res.rules ?? []
    flash('已导入 ' + res.count + ' 条规则')
  } catch (e: any) { flash('导入失败：' + (e?.message ?? e)) }
}

// ---- 展示 ----
function fieldsSummary(r: Rule) { return (r.fields ?? []).map(f => f.name).join(', ') || '—' }
function openDetail(c: CaptureEvent) { detailItem.value = c; detailOpen.value = true }
function mask(tok: string) {
  if (!tok) return ''
  return tok.length <= 14 ? tok : tok.slice(0, 8) + '…' + tok.slice(-4)
}
function copy(text?: string) {
  if (!text) return
  navigator.clipboard?.writeText(text).then(() => flash('已复制到剪贴板'))
}
function fmtTime(iso: string) {
  const d = new Date(iso)
  return isNaN(d.getTime()) ? iso : d.toLocaleTimeString()
}

// 同一份前端产物同时供主窗口和置顶悬浮提示窗使用，按 hash 区分（见 main.go 的 URL）。
const isToast = location.hash.replace('#', '') === 'toast'

onMounted(async () => {
  if (isToast) return // 悬浮提示窗只渲染 ToastView，不拉状态、不建监听
  await Promise.all([refreshStatus(), refreshRules()])
  Events.On('token:captured', (e: { data: any }) => {
    const ev = e.data as CaptureEvent
    captures.value.unshift(ev)
    if (captures.value.length > 50) captures.value.pop()
    flash(`抓到 ${ev.ruleName} 的值` + (ev.webhook ? (ev.webhookOk ? '，已回传' : '，回传失败') : ''))
  })
})
</script>

<template>
  <ToastView v-if="isToast" />
  <div v-else class="app">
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
        <span class="muted">→ <code>{{ status?.addr || '127.0.0.1:18789' }}</code></span>
        <span class="spacer"></span>
        <button v-if="!status?.proxyOn" class="btn sm primary" :disabled="busy" @click="setProxy">开启系统代理</button>
        <button v-else class="btn sm" :disabled="busy" @click="restoreProxy">关闭系统代理</button>
      </div>
      <p v-if="status?.error" class="err">{{ status?.error }}</p>
      <p class="hint">
        代理已随应用自动启动监听。① 点「信任证书」装入本机 CA——这步会弹 <b>macOS 自带</b>的授权框
        （标题/文案由系统控制，第三方应用改不了，也无法跳过），装一次就长期有效；② 点「开启系统代理」——
        管理员账户直接生效，<b>不需要输密码</b>。③ 打开小程序触发请求即可。
        抓到结果会在屏幕右上角浮出提示（显示在所有应用之上）。关闭软件时会自动还原系统代理。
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
            <th>取值</th><th>条件</th><th>Webhook</th><th></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="r in rules" :key="r.id">
            <td><input type="checkbox" :checked="r.enabled" @change="toggleEnabled(r)" /></td>
            <td>{{ r.name }}</td>
            <td><code>{{ r.domain }}</code></td>
            <td><code v-if="r.path">{{ r.path }}</code><span v-else class="muted">任意</span></td>
            <td>{{ r.method || '任意' }}</td>
            <td><code>{{ fieldsSummary(r) }}</code></td>
            <td><span class="muted">{{ r.conditions?.length ? r.conditions.length + ' 个' : '—' }}</span></td>
            <td><span class="muted">{{ r.webhook ? '已配置' : '—' }}</span></td>
            <td class="row-ops">
              <button class="link" @click="openEdit(r)">编辑</button>
              <button class="link" @click="copyRule(r)">复制</button>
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
      <div class="card-head">
        <h2>抓取记录</h2>
        <span class="spacer"></span>
        <span class="muted">点一条可查看请求全文</span>
        <button class="btn sm" title="弹一条示例提示，确认提示能浮在微信等应用之上" @click="testToast">测试提示</button>
      </div>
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
        <li v-if="captures.length === 0" class="muted">暂无。启动代理后，命中规则的值会出现在这里。</li>
      </ul>
    </section>

    <!-- 规则编辑器 -->
    <div v-if="editorOpen" class="modal-mask" @click.self="closeEditor">
      <div class="modal wide scroll">
        <h3>{{ editing.id ? '编辑规则' : '新增规则' }}</h3>
        <div class="grid2">
          <label>名称 *<input v-model="editing.name" placeholder="如 我的账号" /></label>
          <label>域名 *<input v-model="editing.domain" placeholder="api.example.com" /></label>
          <label>路径（空=只匹配域名）<input v-model="editing.path" placeholder="/api/user/info" /></label>
          <label>方法（空=任意）<input v-model="editing.method" placeholder="POST" /></label>
        </div>

        <div class="subhead">
          命中条件（可选，全部满足才命中；用于区分同域名下的不同小程序）
          <span class="spacer"></span>
          <button class="btn sm" @click="addCondition">+ 条件</button>
        </div>
        <div v-for="(c, i) in editing.conditions" :key="'c' + i" class="rowline">
          <input class="w-name" v-model="c.name" placeholder="名称(可选)" />
          <select v-model="c.source">
            <option v-for="o in sourceOptions" :key="o.value" :value="o.value">{{ o.label }}</option>
          </select>
          <input class="w-key" v-model="c.key" placeholder="Key / JSON 路径" />
          <span class="eq">=</span>
          <input class="w-eq" v-model="c.equals" placeholder="必须等于的值" />
          <button class="x" @click="removeCondition(i)">✕</button>
        </div>
        <p v-if="!editing.conditions || editing.conditions.length === 0" class="muted mini">无条件：命中域名/路径/方法即抓。</p>

        <div class="subhead">
          取值 *（至少一条，都会发给 webhook；名为 <code>token</code> 的作为主值展示）
          <span class="spacer"></span>
          <button class="btn sm" @click="addField">+ 取值</button>
        </div>
        <div v-for="(f, i) in editing.fields" :key="'f' + i" class="rowline">
          <input class="w-name" v-model="f.name" placeholder="名称 如 token" />
          <select v-model="f.source">
            <option v-for="o in fieldSourceOptions" :key="o.value" :value="o.value">{{ o.label }}</option>
          </select>
          <input class="w-key" v-model="f.key" :placeholder="keyPlaceholder(f.source)" />
          <label class="allow" title="勾选后：取不到该值也以空串回传，不影响整条命中">
            <input type="checkbox" v-model="f.allowEmpty" />空
          </label>
          <button class="x" :disabled="editing.fields.length <= 1" @click="removeField(i)">✕</button>
        </div>
        <p class="muted mini">「固定值」不查流量：名称作为 webhook 的键，右边填的内容原样作为值一起回传。勾「空」表示该字段取不到也照样回传（默认任一字段为空则整条不命中）。</p>

        <label class="mt">Webhook（命中后回传的地址，可空）
          <input v-model="editing.webhook" placeholder="https://your-server.example.com/api/intake/xxxx" />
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
      <div class="modal wide scroll">
        <h3>{{ detailItem.ruleName }} · {{ detailItem.method }} {{ detailItem.domain }}</h3>
        <div class="kv"><span>URL</span><code class="ellipsis">{{ detailItem.url }}</code></div>
        <div class="subhead">抓到的值</div>
        <div class="kv" v-for="(val, k) in detailItem.values" :key="k">
          <span>{{ k }}</span>
          <code class="token-full">{{ val }}</code>
          <button class="btn sm" @click="copy(val)">复制</button>
        </div>
        <div class="subhead">请求全文</div>
        <pre class="dump">{{ detailItem.detail }}</pre>
        <div class="modal-actions">
          <button class="btn" @click="detailOpen = false">关闭</button>
        </div>
      </div>
    </div>

    <!-- 确认框 -->
    <div v-if="confirmState.open" class="modal-mask" @click.self="confirmState.open = false">
      <div class="modal">
        <h3>确认</h3>
        <p class="confirm-text">{{ confirmState.text }}</p>
        <div class="modal-actions">
          <button class="btn" @click="confirmState.open = false">取消</button>
          <button class="btn primary" @click="confirmYes">确定</button>
        </div>
      </div>
    </div>

    <transition name="fade">
      <div v-if="toast" class="toast">{{ toast }}</div>
    </transition>
  </div>
</template>

<style>
html, body, #app { margin: 0; height: 100%; background: #f5f7fa; }
body {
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
.card-head { display: flex; align-items: center; gap: 8px; margin-bottom: 10px; }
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
.mini { font-size: 12px; margin: 2px 0 8px; }
.center { text-align: center; }
.ellipsis { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 560px; display: inline-block; vertical-align: bottom; }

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
.modal.wide { width: 720px; }
.modal.scroll { max-height: 86vh; overflow: auto; }
.modal h3 { margin: 0 0 14px; font-size: 16px; }
.confirm-text { margin: 0 0 14px; color: #374151; font-size: 13px; }
.grid2 { display: grid; grid-template-columns: 1fr 1fr; gap: 0 14px; }
.modal label { display: block; font-size: 12.5px; color: #6b7280; margin-bottom: 10px; }
.modal label.mt { margin-top: 6px; }
.modal label.inline { display: flex; align-items: center; gap: 8px; }
.modal input, .modal select { box-sizing: border-box; margin-top: 4px; background: #fff; border: 1px solid #d0d7de; border-radius: 6px; color: #1f2328; padding: 7px 9px; font-size: 13px; width: 100%; }
.modal label.inline input { width: auto; margin-top: 0; }

.subhead { font-size: 12.5px; color: #374151; font-weight: 600; margin: 8px 0 6px; display: flex; align-items: center; gap: 8px; }
.subhead code { font-weight: 400; }
.rowline { display: flex; gap: 6px; align-items: center; margin-bottom: 6px; }
.rowline input, .rowline select { margin-top: 0; }
.rowline .w-name { width: 130px; flex: none; }
.rowline select { width: 120px; flex: none; }
.rowline .w-key { flex: 1; }
.rowline .w-eq { width: 150px; flex: none; }
.rowline .eq { color: #6b7280; }
.rowline .allow { display: flex; align-items: center; gap: 3px; white-space: nowrap; color: #6b7280; font-size: 12px; flex: none; }
.rowline .allow input { width: auto; margin: 0; }
.x { background: none; border: 1px solid #e5e7eb; color: #9ca3af; border-radius: 6px; cursor: pointer; padding: 6px 9px; }
.x:hover:not(:disabled) { color: #dc2626; border-color: #fca5a5; }
.x:disabled { opacity: .4; cursor: not-allowed; }

.modal-actions { display: flex; justify-content: flex-end; gap: 10px; margin-top: 12px; }
.kv { display: flex; align-items: center; gap: 10px; margin-bottom: 8px; font-size: 13px; }
.kv > span:first-child { color: #6b7280; min-width: 60px; flex: none; }
.token-full { word-break: break-all; }
.dump { background: #f6f8fa; border: 1px solid #e5e7eb; border-radius: 8px; padding: 12px; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12px; line-height: 1.5; white-space: pre-wrap; word-break: break-all; max-height: 40vh; overflow: auto; margin: 0 0 12px; color: #24292f; }

.toast { position: fixed; bottom: 22px; left: 50%; transform: translateX(-50%); background: #1f2937; color: #fff; padding: 10px 18px; border-radius: 8px; box-shadow: 0 8px 24px rgba(0,0,0,.25); font-size: 13px; }
.fade-enter-active, .fade-leave-active { transition: opacity .3s; }
.fade-enter-from, .fade-leave-to { opacity: 0; }
</style>
