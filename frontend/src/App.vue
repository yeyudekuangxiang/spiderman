<script setup lang="ts">
import { ref, reactive, computed, onMounted } from 'vue'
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
    fields: [{ name: 'token', source: Source.SourceRequestHeader, key: '', allowEmpty: false, primary: false }],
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
const trustCA = () => wrap(() => ScraperService.TrustCA(), '证书已信任', '信任失败')
const untrustCA = () => wrap(() => ScraperService.UntrustCA(), '已移除信任', '移除失败')
const takeover = () => wrap(() => ScraperService.TakeoverProxy(), '已接管系统代理', '接管失败')
const release = () => wrap(() => ScraperService.ReleaseProxy(), '已还原系统代理', '还原失败')
const pause = () => wrap(() => ScraperService.SetPaused(true), '已暂停抓取', '操作失败')
const resume = () => wrap(() => ScraperService.SetPaused(false), '已恢复抓取', '操作失败')
const toggleAuto = () =>
  wrap(() => ScraperService.SetAutoTakeover(!status.value?.autoTakeover), undefined, '保存失败')

// 设置弹窗
const settingsOpen = ref(false)
const helpOpen = ref(false)

// 监听地址：输入框与已保存值分开，保存成功后才一致（按钮据此置灰）。
const addrInput = ref('')
function openSettings() {
  addrInput.value = status.value?.configAddr || status.value?.addr || ''
  settingsOpen.value = true
}
const saveAddr = () =>
  wrap(() => ScraperService.SetListenAddr(addrInput.value), '已保存，重启应用后生效', '保存失败')

// 顶部总状态：全部就绪才显示绿灯，否则列出缺什么。
const ready = computed(() => {
  const s = status.value
  return !!s && s.running && s.caTrusted && s.proxyOn && !s.paused
})
const stateText = computed(() => {
  const s = status.value
  if (!s) return '检查中…'
  if (s.paused) return '已暂停'
  if (!s.running) return '未监听'
  if (!s.caTrusted) return '待信任证书'
  if (!s.proxyOn) return '待接管代理'
  return '已就绪'
})
function clearLog() { captures.value = [] }

// ---- 规则编辑 ----
function openNew() {
  Object.assign(editing, emptyRule())
  editorOpen.value = true
}
function openEdit(r: Rule) {
  Object.assign(editing, emptyRule(), JSON.parse(JSON.stringify(r)))
  if (!editing.conditions) editing.conditions = []
  if (!editing.fields || editing.fields.length === 0) {
    editing.fields = [{ name: 'token', source: Source.SourceRequestHeader, key: '', allowEmpty: false, primary: false }]
  }
  editorOpen.value = true
}
function closeEditor() { editorOpen.value = false }
function addField() {
  editing.fields.push({ name: '', source: Source.SourceRequestHeader, key: '', allowEmpty: false, primary: false } as Field)
}
function removeField(i: number) {
  editing.fields.splice(i, 1)
}
// 主值单选：选中某个就清掉其它的；取消则没有主值（每次命中都回传）。
function togglePrimary(i: number, on: boolean) {
  editing.fields.forEach((f, j) => { f.primary = on && j === i })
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

// 规则卡次行：把匹配条件压成一行，别再铺成 9 列表格。
function matchSummary(r: Rule) {
  return r.domain + (r.path || '')
}
function metaSummary(r: Rule) {
  const bits = [r.method ? r.method : '任意方法']
  bits.push(`取值 ${(r.fields ?? []).length}`)
  if (r.conditions?.length) bits.push(`条件 ${r.conditions.length}`)
  return bits.join(' · ')
}
// 规则卡的 ⋯ 菜单，同一时刻只展开一个。
const menuFor = ref<string | null>(null)
function toggleMenu(id: string) { menuFor.value = menuFor.value === id ? null : id }
// 点页面任意处/按 Esc 都关掉已展开的 ⋯ 菜单（菜单与 ⋯ 按钮自身用 @click.stop 拦住）。
function closeMenu() { menuFor.value = null }
function withMenuClosed(fn: () => void) { menuFor.value = null; fn() }
function openDetail(c: CaptureEvent) { detailItem.value = c; detailOpen.value = true }
function mask(tok: string) {
  if (!tok) return ''
  return tok.length <= 14 ? tok : tok.slice(0, 8) + '…' + tok.slice(-4)
}
// 列表里一行只放得下一个值。优先显示名为 token 的那个（大小写不敏感），
// 没有就取第一个。后端不再区分主值，这只是展示用的挑选。
function pickValue(c: CaptureEvent) {
  const vs = c.values ?? {}
  const key = Object.keys(vs).find(k => k.toLowerCase() === 'token')
  return (key ? vs[key] : Object.values(vs)[0]) ?? ''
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
  window.addEventListener('click', closeMenu)
  window.addEventListener('keydown', e => { if (e.key === 'Escape') closeMenu() })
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
        <span class="dot" :class="{ on: ready, warn: !ready }"></span>
        <span class="state" :class="{ ok: ready }">{{ stateText }}</span>
        <span class="sub">
          证书 {{ status?.caTrusted ? '✓' : '✗' }} · 代理 {{ status?.proxyOn ? '✓' : '✗' }} ·
          监听 {{ status?.addr || '—' }}
        </span>
      </div>
      <div class="actions">
        <button v-if="status?.paused" class="btn primary sm" :disabled="busy" @click="resume">恢复抓取</button>
        <button v-else class="btn sm" :disabled="busy || !status?.running" @click="pause">暂停抓取</button>
        <button class="btn sm icon" title="设置" @click="openSettings">⚙</button>
      </div>
    </header>

    <!-- 提醒条：只在某一步没做好时出现，做好了自动消失 -->
    <section class="tips">
      <div v-if="!status?.caTrusted" class="tip warn">
        <span class="tip-ico">⚠️</span>
        <div class="tip-body">
          <div class="tip-title">证书未信任，命中规则的站点会报证书错误</div>
          <div class="tip-sub">装一次长期有效；会弹 macOS 自带的授权框，输入电脑登录密码即可</div>
        </div>
        <button class="btn sm primary" :disabled="busy" @click="trustCA">去信任</button>
      </div>
      <div v-if="!status?.proxyOn" class="tip danger">
        <span class="tip-ico">⛔</span>
        <div class="tip-body">
          <div class="tip-title">
            系统代理没有指向本工具<template v-if="status?.proxyBy">，当前指向 {{ status?.proxyBy }}</template>
          </div>
          <div class="tip-sub">
            流量不会进入本工具，抓不到任何值。
            <template v-if="status?.proxyBy">若那是 Charles 等抓包工具，先退出它再重新接管。</template>
          </div>
        </div>
        <button class="btn sm primary" :disabled="busy" @click="takeover">重新接管</button>
      </div>
      <div v-if="status?.conflict" class="tip danger">
        <span class="tip-ico">⛔</span>
        <div class="tip-body"><div class="tip-title">{{ status?.conflict }}</div></div>
      </div>
      <div v-if="status?.paused" class="tip warn">
        <span class="tip-ico">⏸</span>
        <div class="tip-body">
          <div class="tip-title">已暂停抓取</div>
          <div class="tip-sub">代理仍在转发流量，网络不受影响，只是不再抓值</div>
        </div>
        <button class="btn sm primary" :disabled="busy" @click="resume">恢复抓取</button>
      </div>
      <div v-if="status?.error" class="tip danger">
        <span class="tip-ico">⛔</span>
        <div class="tip-body"><div class="tip-title">{{ status?.error }}</div></div>
      </div>
    </section>

    <!-- 规则 -->
    <section class="card">
      <div class="card-head">
        <h2>抓取规则</h2>
        <span class="count">{{ rules.length }} 条 · {{ rules.filter(r => r.enabled).length }} 条启用</span>
        <span class="spacer"></span>
        <button class="btn sm" @click="importRules">导入</button>
        <button class="btn sm" @click="exportRules">导出</button>
        <button class="btn sm primary" @click="openNew">+ 新增规则</button>
      </div>
      <div class="rule-list">
        <div v-for="r in rules" :key="r.id" class="rule" :class="{ off: !r.enabled }">
          <label class="sw" :title="r.enabled ? '已启用' : '已停用'">
            <input type="checkbox" :checked="r.enabled" @change="toggleEnabled(r)" />
            <span class="track"></span>
          </label>
          <div class="rule-main">
            <div class="rule-line1">
              <span class="rule-name">{{ r.name }}</span>
              <span class="badge" :class="r.webhook ? 'ok' : 'neutral'">
                {{ r.webhook ? '已配置推送' : '仅本地提示' }}
              </span>
            </div>
            <div class="rule-line2">
              <code class="match">{{ matchSummary(r) }}</code>
              <span class="meta">{{ metaSummary(r) }}</span>
            </div>
          </div>
          <div class="rule-ops">
            <button class="dots" @click.stop="toggleMenu(r.id)">⋯</button>
            <div v-if="menuFor === r.id" class="menu" @click.stop>
              <button @click="withMenuClosed(() => openEdit(r))">编辑</button>
              <button @click="withMenuClosed(() => copyRule(r))">复制</button>
              <button class="danger" @click="withMenuClosed(() => removeRule(r))">删除</button>
            </div>
          </div>
        </div>
        <div v-if="rules.length === 0" class="muted center empty">
          还没有规则，点「新增规则」创建一条。
        </div>
      </div>
    </section>

    <!-- 抓取记录 -->
    <section class="card">
      <div class="card-head">
        <h2>抓取记录</h2>
        <span class="spacer"></span>
        <span class="muted">点一条可查看请求全文</span>
        <button class="btn sm" title="弹一条示例提示，确认提示能浮在微信等应用之上" @click="testToast">测试提示</button>
        <button class="btn sm" :disabled="captures.length === 0" @click="clearLog">清空</button>
      </div>
      <ul class="log">
        <li v-for="(c, i) in captures" :key="i" class="clickable" @click="openDetail(c)">
          <span class="log-time">{{ fmtTime(c.capturedAt) }}</span>
          <span class="log-rule">{{ c.ruleName }}</span>
          <code class="log-token">{{ mask(pickValue(c)) }}</code>
          <span class="spacer"></span>
          <span v-if="c.webhook" class="badge" :class="c.webhookOk ? 'ok' : 'warn'">
            {{ c.webhookOk ? '已回传' : '回传失败' }}
          </span>
        </li>
        <li v-if="captures.length === 0" class="muted">暂无。启动代理后，命中规则的值会出现在这里。</li>
      </ul>
    </section>

    <!-- 设置 -->
    <div v-if="settingsOpen" class="modal-mask" @click.self="settingsOpen = false">
      <div class="modal scroll">
        <h3>设置</h3>

        <div class="srow">
          <div class="srow-main">
            <div class="srow-title">本机证书</div>
            <div class="srow-sub">
              <span class="badge" :class="status?.caTrusted ? 'ok' : 'warn'">
                {{ status?.caTrusted ? '已信任' : '未信任' }}
              </span>
              <code class="ellipsis small">{{ status?.caPath }}</code>
            </div>
          </div>
          <button v-if="!status?.caTrusted" class="btn sm primary" :disabled="busy" @click="trustCA">信任证书</button>
          <button v-else class="btn sm" :disabled="busy" @click="untrustCA">移除信任</button>
        </div>

        <div class="srow">
          <div class="srow-main">
            <div class="srow-title">系统代理</div>
            <div class="srow-sub">
              <span class="badge" :class="status?.proxyOn ? 'ok' : 'warn'">
                {{ status?.proxyOn ? '已接管' : '未接管' }}
              </span>
              <span class="muted">
                <template v-if="status?.prevProxy">接管前：{{ status?.prevProxy }}（退出时还原）</template>
                <template v-else>退出时会关闭代理</template>
              </span>
            </div>
          </div>
          <button v-if="!status?.proxyOn" class="btn sm primary" :disabled="busy" @click="takeover">接管</button>
          <button v-else class="btn sm" :disabled="busy" @click="release">还原</button>
        </div>

        <div class="srow">
          <div class="srow-main">
            <div class="srow-title">启动时自动接管系统代理</div>
            <div class="srow-sub muted">关掉后需要自己点「接管」；同时用 Charles 等工具时建议关掉</div>
          </div>
          <label class="sw">
            <input type="checkbox" :checked="status?.autoTakeover" :disabled="busy" @change="toggleAuto" />
            <span class="track"></span>
          </label>
        </div>

        <div class="srow">
          <div class="srow-main">
            <div class="srow-title">监听地址</div>
            <div class="srow-sub muted">
              <template v-if="status?.pendingAddr">
                已保存 {{ status?.configAddr }}，当前仍在 {{ status?.addr }} 上监听，重启应用后生效
              </template>
              <template v-else>改动后需重启应用生效；端口要避开其它抓包工具（如 Charles 的 8888）</template>
            </div>
          </div>
          <input class="addr" v-model="addrInput" placeholder="127.0.0.1:18789" @keyup.enter="saveAddr" />
          <button class="btn sm" :disabled="busy || addrInput === status?.configAddr" @click="saveAddr">保存</button>
        </div>

        <div class="modal-actions">
          <button class="btn" @click="helpOpen = true">使用帮助</button>
          <span class="spacer"></span>
          <button class="btn primary" @click="settingsOpen = false">完成</button>
        </div>
      </div>
    </div>

    <!-- 使用帮助：叠在设置之上，关掉后回到设置（从哪儿来回哪儿去） -->
    <div v-if="helpOpen" class="modal-mask top" @click.self="helpOpen = false">
      <div class="modal wide scroll">
        <h3>使用帮助</h3>
        <ol class="help">
          <li><b>信任证书</b>：把本机 CA 装进信任库。会弹 <b>macOS 自带</b>的授权框——它的标题与文案由系统控制，第三方应用改不了，也无法跳过。装一次长期有效。</li>
          <li><b>系统代理</b>：应用启动时会自动接管，退出时还原成接管前的设置。管理员账户不需要输密码。</li>
          <li><b>新增规则</b>：填域名（必填）和要取的值；配了 Webhook 就会在抓到后自动回传。</li>
          <li><b>触发请求</b>：打开目标小程序，走一次会带所需值的请求即可。</li>
          <li>抓到的结果会在屏幕右上角浮出提示（显示在所有应用之上，不抢焦点），也会进「抓取记录」。</li>
        </ol>
        <p class="muted mini">
          注意：同一时刻只能有一个工具占用系统代理。若你也在用 Charles 等抓包工具，请先退出它，再回来点「重新接管」。
        </p>
        <div class="modal-actions">
          <button class="btn primary" @click="helpOpen = false">知道了</button>
        </div>
      </div>
    </div>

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
          <label class="allow" title="设为主值：用它的值去重，值不变就不重复回传；最多一个主值，不选则每次命中都回传">
            <input type="checkbox" :checked="f.primary" @change="togglePrimary(i, ($event.target as HTMLInputElement).checked)" />主值
          </label>
          <button class="x" :disabled="editing.fields.length <= 1" @click="removeField(i)">✕</button>
        </div>
        <p class="muted mini">「固定值」不查流量：名称作为 webhook 的键，右边填的内容原样作为值一起回传。勾「空」表示该字段取不到也照样回传（默认任一字段为空则整条不命中）。勾「主值」表示用它做去重（最多一个；都不勾则每次命中都回传）。</p>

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
.dot { width: 9px; height: 9px; border-radius: 50%; background: #9ca3af; display: inline-block; flex: none; }
.dot.on { background: #16a34a; box-shadow: 0 0 6px rgba(22,163,74,.6); }
.dot.warn { background: #f59e0b; }

/* 顶部一行：状态 + 主按钮 + 设置 */
.topbar { background: #fff; border: 1px solid #e5e7eb; border-radius: 10px; padding: 10px 14px; margin-bottom: 14px; box-shadow: 0 1px 2px rgba(16,24,40,.04); }
.state { font-weight: 600; color: #6b7280; }
.state.ok { color: #15803d; }
.sub { color: #9ca3af; font-size: 12.5px; }
.actions { display: flex; gap: 8px; align-items: center; }
.btn.icon { padding: 5px 10px; font-size: 14px; line-height: 1; }

/* 提醒条：哪一步没做好才出现 */
.tips { display: flex; flex-direction: column; gap: 10px; }
.tips:not(:empty) { margin-bottom: 16px; }
.tip { display: flex; align-items: center; gap: 11px; padding: 11px 14px; border-radius: 9px; border: 1px solid; }
.tip.warn { background: #fff8e6; border-color: #f5d99b; }
.tip.danger { background: #fdeaea; border-color: #f3b4b4; }
.tip-ico { font-size: 15px; flex: none; }
.tip-body { flex: 1; min-width: 0; }
.tip-title { font-size: 12.8px; font-weight: 600; color: #7c2d12; }
.tip.danger .tip-title { color: #991b1b; }
.tip-sub { font-size: 11.8px; margin-top: 2px; color: #b45309; }
.tip.danger .tip-sub { color: #b91c1c; }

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
.count { color: #9ca3af; font-size: 12px; }
.empty { padding: 22px 0; }

/* 规则卡片 */
.rule-list { display: flex; flex-direction: column; gap: 8px; }
.rule { display: flex; align-items: center; gap: 12px; padding: 10px 12px; border: 1px solid #eceff3; border-radius: 8px; background: #fbfcfd; }
.rule:hover { border-color: #dde3ea; }
/* 停用的规则只靠左边开关区分，不把整张卡片变淡（变淡会让人以为点不动）。 */
.rule-main { flex: 1; min-width: 0; }
.rule-line1 { display: flex; align-items: center; gap: 8px; }
.rule-name { font-size: 13px; font-weight: 600; color: #111827; }
.rule-line2 { display: flex; align-items: baseline; gap: 10px; margin-top: 3px; min-width: 0; }
.match { font-size: 11.5px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 60%; }
.meta { font-size: 11.5px; color: #9ca3af; white-space: nowrap; }
.badge.neutral { background: rgba(156,163,175,.16); color: #6b7280; }

/* 开关 */
/* 注意：.modal label / .modal input 的选择器更具体，会把这里的开关样式盖掉
   （表现为设置里的开关整个看不见、也点不动），所以这几条要带 .modal 一起写。 */
.sw, .modal label.sw { position: relative; display: inline-flex; flex: none; cursor: pointer; margin: 0; }
.sw input, .modal label.sw input { position: absolute; opacity: 0; width: 0; height: 0; min-width: 0; margin: 0; padding: 0; }
.sw .track { width: 30px; height: 17px; border-radius: 999px; background: #d1d5db; transition: background .15s; position: relative; }
.sw .track::after { content: ''; position: absolute; top: 2px; left: 2px; width: 13px; height: 13px; border-radius: 50%; background: #fff; transition: transform .15s; }
.sw input:checked + .track { background: #16a34a; }
.sw input:checked + .track::after { transform: translateX(13px); }
.sw input:disabled + .track { opacity: .5; cursor: not-allowed; }

/* 行内 ⋯ 菜单 */
.rule-ops { position: relative; flex: none; }
.dots { background: none; border: none; color: #9ca3af; font-size: 17px; cursor: pointer; padding: 2px 8px; border-radius: 6px; line-height: 1; }
.dots:hover { background: #eef1f5; color: #374151; }
.menu { position: absolute; right: 0; top: 26px; z-index: 20; background: #fff; border: 1px solid #e5e7eb; border-radius: 8px; box-shadow: 0 8px 24px rgba(16,24,40,.14); padding: 4px; min-width: 96px; }
.menu button { display: block; width: 100%; text-align: left; background: none; border: none; padding: 7px 10px; font-size: 12.5px; color: #374151; cursor: pointer; border-radius: 5px; }
.menu button:hover { background: #f3f4f6; }
.menu button.danger { color: #dc2626; }

/* 设置弹窗里的每一行 */
.srow { display: flex; align-items: center; gap: 12px; padding: 12px 0; border-bottom: 1px solid #eef0f3; }
.srow:last-of-type { border-bottom: none; }
.srow-main { flex: 1; min-width: 0; }
.srow-title { font-size: 13px; font-weight: 600; color: #111827; }
.srow-sub { display: flex; align-items: center; gap: 8px; margin-top: 4px; font-size: 12px; min-width: 0; }
.small { font-size: 11px; }
/* 同样要盖过 .modal input 的 width:100% */
.modal input.addr { width: 148px; flex: none; margin-top: 0; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
.help { margin: 0 0 10px; padding-left: 20px; font-size: 12.8px; color: #374151; line-height: 1.85; }
.help li { margin-bottom: 4px; }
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

.modal-mask { position: fixed; inset: 0; background: rgba(17,24,39,.35); display: flex; align-items: center; justify-content: center; padding: 20px; z-index: 50; }
/* 叠在另一个弹窗之上（如设置里打开使用帮助），关掉后回到下面那层 */
.modal-mask.top { z-index: 60; }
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
