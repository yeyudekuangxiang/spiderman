<script setup lang="ts">
// 置顶悬浮提示窗(URL 为 /#toast 的那个 NSPanel)里渲染的内容。
// 它和主窗口共用同一个前端产物，只是按 hash 切换到这个精简视图。
// 数据来源与主窗口一致：监听后端的 token:captured 事件；窗口的显示/隐藏由 Go 控制。
import { ref, onMounted } from 'vue'
import { Events } from '@wailsio/runtime'
import type { CaptureEvent } from '../bindings/github.com/yeyudekuangxiang/spiderman/internal/scraper/models.js'

const item = ref<CaptureEvent | null>(null)

// 窗口底色是深色（见 main.go 的 BackgroundColour）。全局样式里 html/body 是浅色的，
// 这里直接覆盖，避免提示窗出现浅色边框。
onMounted(() => {
  document.documentElement.style.background = '#1f2937'
  document.body.style.background = '#1f2937'
  Events.On('token:captured', (e: { data: any }) => {
    item.value = e.data as CaptureEvent
  })
})

function statusText(c: CaptureEvent) {
  if (!c.webhook) return '已抓取（未配置推送）'
  return c.webhookOk ? '已推送成功' : '推送失败'
}
function mask(tok: string) {
  if (!tok) return ''
  return tok.length <= 18 ? tok : tok.slice(0, 10) + '…' + tok.slice(-6)
}
// 提示条只放得下一个值：优先名为 token 的那个，没有就取第一个（仅展示用）。
function pickValue(c: CaptureEvent) {
  const vs = c.values ?? {}
  const key = Object.keys(vs).find(k => k.toLowerCase() === 'token')
  return (key ? vs[key] : Object.values(vs)[0]) ?? ''
}
</script>

<template>
  <div class="toast-win">
    <template v-if="item">
      <div class="line1">
        <span class="spider">🕷</span>
        <span class="rule">{{ item.ruleName }}</span>
        <span class="spacer"></span>
        <span class="tag" :class="!item.webhook ? 'neutral' : (item.webhookOk ? 'ok' : 'bad')">
          {{ statusText(item) }}
        </span>
      </div>
      <div class="line2">{{ mask(pickValue(item)) }}</div>
      <div v-if="item.webhook && !item.webhookOk && item.webhookErr" class="line3">
        {{ item.webhookErr }}
      </div>
    </template>
    <div v-else class="line1"><span class="spider">🕷</span><span class="rule">Spiderman</span></div>
  </div>
</template>

<style scoped>
.toast-win {
  box-sizing: border-box;
  height: 100vh;
  padding: 12px 16px;
  background: #1f2937;
  color: #f9fafb;
  font: 13px/1.45 -apple-system, BlinkMacSystemFont, 'PingFang SC', sans-serif;
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 4px;
  overflow: hidden;
}
.line1 { display: flex; align-items: center; gap: 7px; }
.spider { font-size: 15px; }
.rule { font-weight: 600; font-size: 13.5px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 190px; }
.spacer { flex: 1; }
.tag { font-size: 11.5px; padding: 2px 8px; border-radius: 999px; white-space: nowrap; }
.tag.ok { background: rgba(22, 163, 74, .22); color: #4ade80; }
.tag.bad { background: rgba(220, 38, 38, .22); color: #fca5a5; }
.tag.neutral { background: rgba(156, 163, 175, .22); color: #d1d5db; }
.line2 {
  color: #cbd5e1; font-size: 12px;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.line3 {
  color: #fca5a5; font-size: 11.5px;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
</style>
