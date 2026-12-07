<template>
  <div
    ref="rootEl"
    class="flex flex-col space-y-2 sm:space-y-3"
    :class="fullscreen ? 'terminal-fullscreen fixed inset-0 z-50 bg-white p-3 dark:bg-slate-900' : 'h-[calc(100dvh-7rem)] sm:h-[calc(100dvh-8rem)]'"
  >
    <!-- 第一阶段 A/B 实验调试条（?vv=1 才显示）：实时读数，实验结束删除。 -->
    <div v-if="showVvDebug" ref="vvDebugEl" class="vv-debug-bar" />
    <div class="flex flex-wrap items-center gap-2">
      <button class="btn-ghost min-h-[44px] min-w-[44px]" :aria-label="t('terminal.backToDevices')" @click="goBack">←</button>
      <h1 class="min-w-0 flex-1 truncate text-lg font-bold sm:text-xl">
        {{ t('terminal.title') }}
        <span v-if="device" class="hidden font-normal text-slate-500 sm:inline dark:text-slate-400">— {{ device.name }}（{{ device.ip }}）</span>
      </h1>
      <span
        class="rounded-full px-2.5 py-1 text-xs font-medium"
        :class="statusTone"
      >{{ statusLabel }}</span>
      <button v-if="connected" class="btn-danger min-h-[44px] px-3" @click="disconnect">{{ t('terminal.disconnect') }}</button>
      <!-- 连接中也可取消：输错密码时服务端会把 password 与 keyboard-interactive
           各试一遍、PAM 失败还有重试延迟，拨号能拖十几秒才回 error 帧（认证阶段
           不受拨号预算约束，见 internal/sleep/ssh.go DialSSH）；这段时间页面
           只有静态“连接中”，没有取消入口就只能干等。disconnect() 关 socket、
           回密码框，等晚到的 error/onclose 被旧 socket 身份守卫挡掉，不会
           再改状态。 -->
      <button v-else-if="status === 'connecting'" class="btn-secondary min-h-[44px] px-3" @click="disconnect">{{ t('terminal.cancelConnect') }}</button>
    </div>

    <!-- 密码框：每次打开终端都要输一次 SSH 密码，密码不保存、不走 URL。 -->
    <div v-if="needPassword && device" class="rounded-lg border border-slate-200 p-3 dark:border-slate-700">
      <p class="text-sm text-slate-600 dark:text-slate-300">
        {{ t('terminal.passwordPrompt', { name: device.name }) }}
      </p>
      <form class="mt-2 flex gap-2" @submit.prevent="submitPassword">
        <input
          ref="passwordInput"
          v-model="password"
          type="password"
          :placeholder="t('terminal.passwordPlaceholder')"
          autocomplete="current-password"
          class="input min-w-0 flex-1"
        />
        <button type="submit" class="btn-primary min-h-[44px] shrink-0 px-4" :disabled="!password">{{ t('terminal.connect') }}</button>
      </form>
      <p v-if="error" class="mt-2 text-sm text-red-600 dark:text-red-400">{{ error }}</p>
    </div>
    <div v-else-if="error" class="rounded-lg bg-red-50 px-3 py-2 text-sm text-red-700 dark:bg-red-950 dark:text-red-300">
      {{ error }}
    </div>
    <!-- 提示默认只占一行，可展开看全文，省出终端行数。 -->
    <div v-else>
      <button class="hint-toggle" :aria-expanded="hintExpanded" @click="hintExpanded = !hintExpanded">
        <span class="min-w-0 flex-1 truncate">{{ t('terminal.hintSummary') }}</span>
        <span class="shrink-0">{{ hintExpanded ? t('terminal.hintCollapse') : t('terminal.hintExpand') }}</span>
      </button>
      <p v-if="hintExpanded" class="mt-1 text-sm text-slate-500 dark:text-slate-400">
        {{ t('terminal.hintDetail') }}
      </p>
    </div>

    <!-- 终端：触摸只滚自己的回滚区，不带动页面（见下方 style）。
         touchmove 是 passive：普通拖动直接交给浏览器原生滚动
         （上一版的非 passive 监听让 iOS 每次拖动都先等 JS 跑完
         才开始滚，拖起来发滞）。长按后拖动扩选需要 preventDefault
         拦住滚动，由 handleLongPress 时挂上的非 passive 监听
         （onDragExtendTouchMove）专门处理，长按结束就摘掉。
         上下翻页走第一排的 上翻/下翻 按钮，不再拖滑块
         （自定义滚动条已删，见下方）。 -->
    <div
      ref="termEl"
      class="terminal-box min-h-0 flex-1 select-none overflow-hidden rounded-lg bg-black"
      :class="touchVariant === 'a' ? 'touch-exp-a' : touchVariant === 'b' ? 'touch-exp-b' : ''"
      @click="onTerminalClick"
      @touchstart.passive="onTouchStart"
      @touchmove.passive="onTouchMove"
      @touchend="onTouchEnd"
      @touchcancel="onTouchEnd"
      @contextmenu="onTerminalContextMenu"
    >
    </div>

    <!-- 长按进行中的视觉反馈：按住约 250ms 出现，告诉用户按压已识别。 -->
    <div v-if="pressing" class="press-ring" :style="{ left: pressX + 'px', top: pressY + 'px' }" />

    <!-- 长按选中后在手指附近弹出的复制气泡：一点即复制，不用再去按键栏找按钮。 -->
    <div v-if="copyBubble" class="copy-bubble" :class="{ below: copyBubble.below }" :style="{ left: copyBubble.x + 'px', top: copyBubble.y + 'px' }" role="dialog" :aria-label="t('terminal.copySelectionAria')">
      <button class="copy-bubble-btn primary" @click="copyFromBubble">{{ t('common.copy') }}</button>
      <button class="copy-bubble-btn" @click="pasteFromBubble">{{ t('terminal.paste') }}</button>
      <button class="copy-bubble-btn" @click="selectAllFromBubble">{{ t('terminal.selectAll') }}</button>
    </div>

    <!-- 粘贴输入框（剪贴板 API 不可用时的回退，http 访问下常见）：长按输入框粘贴后发送。 -->
    <div v-if="showPasteSheet" class="rounded-lg border border-slate-200 p-3 dark:border-slate-700">
      <p class="text-sm text-slate-600 dark:text-slate-300">
        {{ t('terminal.pasteSheetHint') }}
      </p>
      <textarea
        ref="pasteInput"
        v-model="pasteText"
        rows="3"
        :placeholder="t('terminal.pastePlaceholder')"
        class="input mt-2 w-full"
      />
      <div class="mt-2 flex gap-2">
        <button class="btn-primary min-h-[44px] flex-1" :disabled="!pasteText || !connected" @click="sendPasteText">{{ t('terminal.sendToTerminal') }}</button>
        <button class="btn-secondary min-h-[44px] px-4" @click="closePasteSheet">{{ t('common.cancel') }}</button>
      </div>
    </div>

    <!-- 复制/粘贴结果提示 -->
    <p v-if="notice" class="text-sm" :class="noticeIsError ? 'text-red-600 dark:text-red-400' : 'text-green-700 dark:text-green-300'">
      {{ notice }}
    </p>

    <!-- 电脑端按键栏：两排原样不动（第一排常用键，第二排次常用 + 复制/全屏）。
         粘贴紧跟 Esc 之后；←/→ 是方向键。 -->
    <div class="key-bar hidden sm:block">
      <div class="grid grid-cols-6 gap-2">
        <button
          v-for="k in MAIN_KEYS"
          :key="k.label"
          class="key-btn key-btn-main font-mono"
          :disabled="!connected"
          @click="sendKey(k.seq)"
        >{{ k.label }}</button>
        <button
          class="key-btn key-btn-main"
          :disabled="!connected"
          @click="pasteFromClipboard"
        >{{ t('terminal.paste') }}</button>
        <button
          v-for="k in MAIN_ARROWS"
          :key="k.label"
          class="key-btn key-btn-main font-mono"
          :disabled="!connected"
          @click="sendKey(k.seq)"
        >{{ k.label }}</button>
      </div>
      <div class="mt-2 grid grid-cols-5 gap-2">
        <button
          v-for="k in MORE_KEYS"
          :key="k.label"
          class="key-btn font-mono"
          :disabled="!connected"
          @click="sendKey(k.seq)"
        >{{ k.label }}</button>
        <button class="key-btn" @click="copySelection">{{ t('common.copy') }}</button>
        <button class="key-btn" @click="toggleFullscreen">{{ fullscreen ? t('terminal.exitFullscreen') : t('terminal.fullscreen') }}</button>
      </div>
    </div>

    <!-- 手机按键栏：一排常用键 + “更多”展开次常用键。
         主栏共 6 个键：Esc、Ctrl+C、上翻、下翻、粘贴、“更多”
         （上翻/下翻是本地滚动按钮，点一下滚一屏；Tab、↑、↓
         在“更多”里）。6 键等宽分满整行，高度 40px，点得准。
         “更多”里：Tab、↑、↓、Ctrl+D、←、→、复制、全屏。
         展开后点键不自动收起，方便连续按 ←/→ 与连续翻页；
         断开时自动收起。 -->
    <div class="key-bar-mobile sm:hidden">
      <div v-if="moreKeysOpen" class="mb-1 grid grid-cols-8 gap-1">
        <button
          v-for="k in MOBILE_MORE_KEYS"
          :key="k.label"
          class="key-btn font-mono"
          :disabled="!connected"
          @click="sendKey(k.seq)"
        >{{ k.label }}</button>
        <button class="key-btn" @click="copySelection">{{ t('common.copy') }}</button>
        <button class="key-btn" @click="toggleFullscreen">{{ fullscreen ? t('terminal.exitFullscreen') : t('terminal.fullscreen') }}</button>
      </div>
      <div class="flex gap-1">
        <button
          v-for="k in MOBILE_MAIN_KEYS"
          :key="k.label"
          class="key-btn key-btn-main key-btn-mobile font-mono"
          :disabled="!connected"
          @click="sendKey(k.seq)"
        >{{ k.label }}</button>
        <button
          class="key-btn key-btn-main key-btn-mobile"
          @click="scrollPage('up')"
        >{{ t('terminal.scrollUp') }}</button>
        <button
          class="key-btn key-btn-main key-btn-mobile"
          @click="scrollPage('down')"
        >{{ t('terminal.scrollDown') }}</button>
        <button
          class="key-btn key-btn-main key-btn-mobile"
          :disabled="!connected"
          @click="pasteFromClipboard"
        >{{ t('terminal.paste') }}</button>
        <button
          class="key-btn key-btn-main key-btn-more"
          :aria-expanded="moreKeysOpen"
          @click="moreKeysOpen = !moreKeysOpen"
        >{{ t('terminal.more') }} {{ moreKeysOpen ? '▴' : '▾' }}</button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { FitAddon } from '@xterm/addon-fit'
import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { terminalWsUrl } from '../api/client'
import type { Device } from '../api/types'
import { t } from '../locales'
import { findWordRange, pointToCell, compareCells, rangeBetween, charRangeToCellRange, cellColToCharIndex } from '../utils/terminalSelection'
import type { Cell, CellPadding } from '../utils/terminalSelection'
import { sendInputChunks, utf8ToB64 } from '../utils/terminalInput'
import { writeOutputChunk } from '../utils/terminalOutput'
import { MAIN_ARROWS, MAIN_KEYS, MOBILE_MAIN_KEYS, MOBILE_MORE_KEYS, MORE_KEYS, pageScrollLines, shouldPasteOnContextMenu, resolveContextMenuAction } from '../utils/terminalKeys'
import { isKeyboardOpen, keyboardOpenHeight, resetPageScroll } from '../utils/visualViewport'
import { shouldBlockEdgeDrag } from '../utils/terminalEdgeGuard'
import { formatViewportDebug, hasViewportDebug, parseTouchExperiment } from '../utils/touchExperiment'
import type { TouchVariant } from '../utils/touchExperiment'

// 服务端线路协议（见 internal/terminal）：data 字段为 base64，
// 避免终端原始字节里出现非法 UTF-8 时 WebSocket 文本帧解析失败。
// 认证：WS 建好后浏览器先发 {"type":"auth","password":"..."}，
// 服务端收到后才用该密码拨 SSH；密码不放 URL、不存前端。
interface ServerMessage {
  type: 'ready' | 'output' | 'ping' | 'exit' | 'error'
  data?: string
  cols?: number
  rows?: number
  reason?: string
  message?: string
}

// 按键定义见 ../utils/terminalKeys：主栏 Ctrl+C、Tab、Esc（粘贴紧跟 Esc）
// + ↑、↓；“更多”里是 Ctrl+D、←、→。电脑端两排、手机端一排 + 更多，共用同一批键。

function exitReasonLabel(reason: string): string {
  switch (reason) {
    case 'closed': return t('terminal.exitClosed')
    case 'idle_timeout': return t('terminal.exitIdleTimeout')
    case 'pong_timeout': return t('terminal.exitPongTimeout')
    case 'ssh_closed': return t('terminal.exitSshClosed')
    case 'error': return t('terminal.connectFailed')
    default: return t('terminal.sessionEnded')
  }
}

// 长按选中：按住 400ms 且手指基本不动 → 选中手指下的词（见 handleLongPress）。
// 250ms 后先出按压圆环，告诉用户按压已识别，避免“按了没反应”的感觉。
const LONG_PRESS_MS = 400
const PRESS_RING_DELAY_MS = 250
const MOVE_THRESHOLD_PX = 14
// 客户端连接超时：黑洞服务端下后端 30s AuthTimeout 到之前没有任何
// 事件，状态会永久卡在 connecting；35s 兜底，超时即关 socket 提示重连。
const CONNECT_TIMEOUT_MS = 35000

const route = useRoute()
const router = useRouter()

const rootEl = ref<HTMLElement | null>(null)
const termEl = ref<HTMLElement | null>(null)
const passwordInput = ref<HTMLInputElement | null>(null)
const pasteInput = ref<HTMLTextAreaElement | null>(null)
// 第一阶段 A/B 实验（2026-12-06，任务书 §四）：?touch=a / ?touch=b
// 切换 .terminal-box 的 touch-action，?vv=1 显示 visualViewport
// 调试条。无参数时行为与现行完全一致。实验结束删除本段与下方接线。
const touchVariant = ref<TouchVariant>(null)
const showVvDebug = ref(false)
const vvDebugEl = ref<HTMLDivElement | null>(null)
let vvDebugTimer: ReturnType<typeof setInterval> | null = null
const device = ref<Device | null>(null)
const error = ref('')
const status = ref<'loading' | 'connecting' | 'connected' | 'closed'>('loading')
const needPassword = ref(false)
const password = ref('')
const notice = ref('')
const noticeIsError = ref(false)
const fullscreen = ref(false)
const showPasteSheet = ref(false)
const pasteText = ref('')
const hintExpanded = ref(false)
// 手机按键栏“更多”是否展开（次常用键 Ctrl+D、←、→、复制、全屏）。
const moreKeysOpen = ref(false)
// 长按进行中的圆环位置（client 坐标）。
const pressing = ref(false)
const pressX = ref(0)
const pressY = ref(0)
// 长按选中后在手指附近弹出的复制气泡（client 坐标；below 表示手指太靠上、气泡改放手指下方）。
const copyBubble = ref<{ x: number, y: number, below: boolean } | null>(null)

const connected = computed(() => status.value === 'connected')
const statusLabel = computed(() => {
  switch (status.value) {
    case 'loading': return t('terminal.statusLoading')
    case 'connecting': return t('terminal.statusConnecting')
    case 'connected': return t('terminal.statusConnected')
    default: return t('terminal.statusClosed')
  }
})
const statusTone = computed(() => {
  switch (status.value) {
    case 'connected': return 'bg-green-100 text-green-700 dark:bg-green-950 dark:text-green-300'
    case 'connecting': case 'loading': return 'bg-amber-100 text-amber-700 dark:bg-amber-950 dark:text-amber-300'
    default: return 'bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-300'
  }
})

let term: Terminal | null = null
let fit: FitAddon | null = null
let ws: WebSocket | null = null
let disposed = false
let resizeObserver: ResizeObserver | null = null
let fitTimer: ReturnType<typeof setTimeout> | null = null
let noticeTimer: ReturnType<typeof setTimeout> | null = null
let longPressTimer: ReturnType<typeof setTimeout> | null = null
let pressRingTimer: ReturnType<typeof setTimeout> | null = null
let vvTimer: ReturnType<typeof setTimeout> | null = null
let connectTimer: ReturnType<typeof setTimeout> | null = null
let touchStartX = 0
let touchStartY = 0
let longPressFired = false
let suppressClickUntil = 0
// 长按后拖动扩选的锚点：初始选区在 buffer 坐标里的起止格；手指拖
// 到哪里，选区就从锚点扩展到哪里。只在长按选了词/整行时启用（全
// 选回退时不启用——整屏选区没法按锚点扩）。
let dragAnchorStart: Cell | null = null
let dragAnchorEnd: Cell | null = null
let dragSelectionActive = false
// 边界守卫的状态：上一次 touchmove 的手指 Y（算本次位移方向用，
// 每轮触摸开始/结束时清掉，避免用上一轮的残值算错方向）。
let edgeGuardLastY: number | null = null

function focusTerm() {
  term?.focus()
}

// 长按刚结束时浏览器还会补一个 click：此时不要聚焦（会弹键盘盖住复制气泡）。
function onTerminalClick() {
  if (Date.now() < suppressClickUntil) return
  focusTerm()
}

// 电脑端右键：经典终端行为——有选区 → 复制选区；无选区 → 粘贴。
// 旧版不管有没有选区都走粘贴，http 下剪贴板 API 不可用就直接弹出
// 粘贴输入框（用户左键拖选后右键想复制，复制不上）。
// 右键 mousedown 本身不清选区（xterm 只在左键 mousedown 清选区；
// 右键点在选区外时 macOS 默认会改选点下的词，Windows 上不改选区），
// 所以这里读到的 getSelection() 就是用户刚拖选的内容。
// 触屏长按触发的 contextmenu 是 button 0，不走这里（长按走选词 +
// 复制气泡）。终端框本来就禁了原生右键菜单，其他区域的右键行为
// 不受影响；剪贴板 API 不可用时 pasteFromClipboard 走输入框回退。
function onTerminalContextMenu(e: MouseEvent) {
  e.preventDefault()
  const finePointer = typeof window.matchMedia === 'function'
    && window.matchMedia('(pointer: fine)').matches
  if (!shouldPasteOnContextMenu(e.button, finePointer)) return
  if (!term) return
  if (resolveContextMenuAction(term.getSelection() !== '') === 'copy') {
    void copyCurrentSelection()
    return
  }
  pasteFromClipboard()
}

// 复制当前选区：先 clipboard.writeText，http 下走 textarea +
// execCommand('copy') 回退（writeClipboard 里处理）；复制后保留选
// 区，不清掉；两个回退都失败才提示，不静默。
async function copyCurrentSelection(): Promise<boolean> {
  if (!term) return false
  const text = term.getSelection()
  if (!text) return false
  const ok = await writeClipboard(text)
  if (ok) {
    showNotice(t('terminal.copied'))
  } else {
    showNotice(t('terminal.copyFailed'), true)
  }
  return ok
}

function sendInput(seq: string) {
  if (!ws || ws.readyState !== WebSocket.OPEN) return
  const sock = ws
  // 大粘贴分片发：单条 input 超后端 64KB 读上限会直接杀死会话；
  // 每片 32KB UTF-8，base64 后约 43.7KB，远小于上限。逐片检查
  // readyState，发送中途断开就停，不往已关的 socket 写。
  sendInputChunks((chunk) => {
    if (sock.readyState === WebSocket.OPEN) {
      sock.send(JSON.stringify({ type: 'input', data: utf8ToB64(chunk) }))
    }
  }, seq)
}

function sendKey(seq: string) {
  sendInput(seq)
  // 按键栏点按后保持终端焦点，手机键盘不收起。
  focusTerm()
}

function sendResize() {
  if (!term || !ws || ws.readyState !== WebSocket.OPEN) return
  ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }))
}

function fitAndResize() {
  if (!term || !fit || disposed) return
  try {
    fit.fit()
  } catch {
    return
  }
  sendResize()
}

function scheduleFit() {
  if (fitTimer) clearTimeout(fitTimer)
  fitTimer = setTimeout(fitAndResize, 120)
}

// --- iOS 键盘：弹起时 visualViewport 缩小、layout viewport 不变，
// 100dvh 不跟着变，键盘会盖住终端底部。监听 visualViewport，键盘
// 弹起时把容器高度改成“可视高度 - 容器顶”，再 fit 并滚到底部，
// 保证输入行与按键栏可见；收起时恢复 CSS 高度。 ---
function applyKeyboardLayout() {
  const vv = window.visualViewport
  const root = rootEl.value
  if (!vv || !root) return
  const kbOpen = isKeyboardOpen(vv.height, window.innerHeight)
  document.documentElement.classList.toggle('terminal-kb-open', kbOpen)
  if (kbOpen) {
    // iOS 弹键盘聚焦输入框时会自动滚页面：rect.top 被滚掉后按它算出的
    // 容器高度会比可视区多出已滚的距离，文档仍可滚、屏幕右缘仍出现
    // 页面滚动指示条（白色细条）。先把页面滚回顶部再量，高度才正好
    // 贴合可视区（resetPageScroll 见 visualViewport.ts，有单测）。
    resetPageScroll(document)
    const rect = root.getBoundingClientRect()
    root.style.height = `${keyboardOpenHeight(vv.height, rect.top)}px`
    // 键盘 300ms 动画里 visualViewport 事件连发：直接 fitAndResize()
    // 每次都 fit + 发 resize，改走 120ms 防抖的 scheduleFit() 合并成一次。
    scheduleFit()
    term?.scrollToBottom()
  } else if (root.style.height) {
    root.style.height = ''
    scheduleFit()
  }
}

function scheduleViewportApply() {
  if (vvTimer) clearTimeout(vvTimer)
  vvTimer = setTimeout(applyKeyboardLayout, 80)
}

// 第一阶段 A/B 实验调试条：100ms 读一次 visualViewport，top 跟着
// offsetTop 走，调试条始终贴在可视区顶边（fixed 相对布局视口还是
// 可视视口，两种语义下都在屏内、键盘上方）。pointer-events: none，
// 不挡手势。实验结束删除。
function updateVvDebug() {
  const el = vvDebugEl.value
  const vv = window.visualViewport
  if (!el) return
  if (!vv) {
    el.textContent = t('terminal.viewportUnavailable')
    return
  }
  const kbOpen = isKeyboardOpen(vv.height, window.innerHeight)
  el.textContent = formatViewportDebug(vv.offsetTop, vv.height, window.innerHeight, kbOpen, touchVariant.value)
  el.style.top = `${Math.max(vv.offsetTop, 0) + 4}px`
}

function goBack() {
  router.push({ name: 'devices' })
}

function showNotice(msg: string, isError = false) {
  notice.value = msg
  noticeIsError.value = isError
  if (noticeTimer) clearTimeout(noticeTimer)
  noticeTimer = setTimeout(() => { notice.value = '' }, 4000)
}

function clearConnectTimer() {
  if (connectTimer) {
    clearTimeout(connectTimer)
    connectTimer = null
  }
}

// 认证失败/断开后回到密码框：把焦点还给密码输入框，用户直接重输。
function showPasswordPrompt() {
  needPassword.value = true
  nextTick(() => passwordInput.value?.focus())
}

function disconnect() {
  clearConnectTimer()
  status.value = 'closed'
  error.value = ''
  showPasswordPrompt()
  password.value = ''
  moreKeysOpen.value = false
  hideCopyBubble()
  pressing.value = false
  ws?.close()
  ws = null
}

async function loadDevice(): Promise<boolean> {
  const id = String(route.params.id ?? '')
  try {
    device.value = await api.getDevice(id)
  } catch (e) {
    error.value = e instanceof Error ? e.message : t('terminal.deviceNotFound')
    status.value = 'closed'
    return false
  }
  if (device.value.sleep_type !== 'ssh' || !device.value.ssh_password_set) {
    error.value = t('terminal.deviceNoSsh')
    status.value = 'closed'
    return false
  }
  return true
}

function submitPassword() {
  if (!password.value) return
  error.value = ''
  connect()
}

function connect() {
  if (!device.value || !term || !fit || disposed) return
  if (!password.value) {
    showPasswordPrompt()
    return
  }
  const pwd = password.value
  password.value = '' // 发完即清，不留存
  error.value = ''
  needPassword.value = false
  showPasteSheet.value = false
  pasteText.value = ''
  status.value = 'connecting'
  fit.fit()
  const url = terminalWsUrl(device.value.id, term.cols, term.rows)
  const sock = new WebSocket(url)
  ws = sock
  // 客户端连接超时兜底（F-07）：黑洞服务端下没有任何事件，状态会
  // 永久卡在 connecting；35s 后关 socket 并提示重连。连接成功/失败/
  // 断开时清掉（见各分支与 disconnect/onUnmounted）。
  clearConnectTimer()
  connectTimer = setTimeout(() => {
    if (ws === sock && status.value === 'connecting') {
      error.value = t('terminal.connectTimeout')
      status.value = 'closed'
      sock.close()
      ws = null
      showPasswordPrompt()
    }
    connectTimer = null
  }, CONNECT_TIMEOUT_MS)
  sock.onopen = () => {
    if (sock !== ws) return
    // 首条消息发 auth（SSH 密码），服务端收到后才拨 SSH。
    sock.send(JSON.stringify({ type: 'auth', password: pwd }))
  }
  sock.onmessage = (ev) => {
    // 旧 socket 的处理器不校验身份会覆盖新连接状态（F-06）：断开后
    // 毫秒内重连时，旧 socket 的 exit/error/onclose 可能晚到，直接
    // 把 ws 置 null、改 status——各处理器先验明身份。
    if (sock !== ws) return
    let msg: ServerMessage
    try {
      msg = JSON.parse(String(ev.data)) as ServerMessage
    } catch {
      return
    }
    switch (msg.type) {
      case 'ready':
        clearConnectTimer()
        status.value = 'connected'
        term?.clear()
        sendResize()
        focusTerm()
        break
      case 'output':
        if (msg.data) {
          // 输出洪泛时 xterm 写缓冲满了会 throw（F-03）：包住，丢分块
          // 只影响显示，不打断消息循环；写失败时提示用户。
          const result = writeOutputChunk((data) => term?.write(data), msg.data)
          if (result === 'write-error') {
            showNotice(t('terminal.outputOverflow'), true)
          }
        }
        break
      case 'ping':
        // 关闭竞态下无 readyState 检查会抛未捕获异常（F-08）。
        if (sock.readyState === WebSocket.OPEN) {
          sock.send(JSON.stringify({ type: 'pong' }))
        }
        break
      case 'exit':
        clearConnectTimer()
        status.value = 'closed'
        error.value = exitReasonLabel(msg.reason ?? '')
        ws = null
        showPasswordPrompt()
        break
      case 'error':
        clearConnectTimer()
        status.value = 'closed'
        error.value = msg.message || t('terminal.connectFailed')
        ws = null
        showPasswordPrompt()
        break
    }
  }
  sock.onerror = () => {
    if (sock !== ws) return
    clearConnectTimer()
    if (status.value === 'connecting') {
      status.value = 'closed'
      error.value = t('terminal.connectUnreachable')
      ws = null
      showPasswordPrompt()
    }
  }
  sock.onclose = () => {
    if (sock !== ws) return
    clearConnectTimer()
    if (status.value === 'connected' || status.value === 'connecting') {
      status.value = 'closed'
      if (!error.value) error.value = t('terminal.exitClosed')
      showPasswordPrompt()
    }
    if (ws === sock) ws = null
  }
}

function toggleFullscreen() {
  fullscreen.value = !fullscreen.value
  nextTick(() => scheduleFit())
}

// --- 复制：优先复制当前选中；无选中时复制全部回滚内容。选中不自动清掉。 ---
function getAllText(): string {
  if (!term) return ''
  const buf = term.buffer.active
  const lines: string[] = []
  for (let i = 0; i < buf.length; i++) {
    const line = buf.getLine(i)
    if (line) lines.push(line.translateToString(true))
  }
  while (lines.length > 0 && lines[lines.length - 1] === '') lines.pop()
  return lines.join('\n')
}

// 写剪贴板：优先 navigator.clipboard（须安全上下文），失败时用
// textarea + execCommand 回退（http 局域网访问下常用）。
async function writeClipboard(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // 走回退
  }
  try {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.setAttribute('readonly', '')
    ta.style.position = 'fixed'
    ta.style.top = '0'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.select()
    ta.setSelectionRange(0, text.length)
    const ok = document.execCommand('copy')
    document.body.removeChild(ta)
    return ok
  } catch {
    return false
  }
}

async function copySelection() {
  if (!term) return
  let text = term.getSelection()
  if (!text) {
    text = getAllText()
  }
  if (!text) {
    showNotice(t('terminal.nothingToCopy'), true)
    return
  }
  const ok = await writeClipboard(text)
  if (ok) {
    showNotice(t('terminal.copied'))
  } else {
    showNotice(t('terminal.copyFailed'), true)
  }
  // 不清掉选中（用户可能还要再看）。
}

// --- 粘贴：优先 navigator.clipboard.readText；不可用或被拒时改走
// 下方输入框回退（http 局域网访问下剪贴板 API 不可用，须给明确提示）。 ---
async function pasteFromClipboard() {
  if (!connected.value) return
  let text = ''
  try {
    if (!navigator.clipboard?.readText) {
      throw new Error('clipboard-unavailable')
    }
    text = await navigator.clipboard.readText()
  } catch {
    showPasteSheet.value = true
    showNotice(t('terminal.clipboardReadDenied'), true)
    nextTick(() => pasteInput.value?.focus())
    return
  }
  if (!text) {
    showNotice(t('terminal.clipboardEmpty'), true)
    return
  }
  sendInput(text)
  focusTerm()
}

function sendPasteText() {
  if (!pasteText.value || !connected.value) return
  sendInput(pasteText.value)
  pasteText.value = ''
  showPasteSheet.value = false
  focusTerm()
}

function closePasteSheet() {
  showPasteSheet.value = false
  pasteText.value = ''
  focusTerm()
}

// --- 长按选中（iOS 真机可靠版）：上一版只 500ms 后 selectAll，
// 没有即时反馈、选区是全屏高亮、长按结束后补发的 click 还会聚
// 焦弹键盘盖住复制入口，三处都不可靠。这一版：
//  1. 按住 250ms 先出按压圆环（即时反馈）；
//  2. 400ms 到了选中手指下的“词”（路径/命令/IP/URL 整体算一个
//     词；点在空白或行外回退到整行，再不行回退到全选）；
//  3. 选中后在手指附近弹出复制气泡，一点即复制；长按后的 click
//     不聚焦、不弹键盘；原生长按菜单用 @contextmenu.prevent 禁掉。
// 选区坐标：xterm 的 select()/selectLines() 用 buffer 坐标，可视
// 行要加 buffer.active.viewportY；列按 .xterm-screen 宽高换算。
// 2026-11-08 选择修复轮（用户真机反馈：长按选不中文字）：
//  4. 坐标换算改用 pointToCell，与 xterm 自身的取整（ceil + 半格
//     偏移）一致——旧版 floor 在词边界处差一列，手指落在词尾边
//     缘时误选相邻的单字词；
//  5. 长按后手指不松开拖动可扩选（handleLongPress 时挂一个非
//     passive 的 touchmove 监听，preventDefault 拦住终端滚动，
//     选区从初始词扩展到手指处；长按结束就摘掉——平时终端框
//     的 touchmove 是 passive，普通拖动直接原生滚动，不发滞）；
//  6. touchend 时 preventDefault 拦住 iOS 补发的兼容鼠标事件——
//     否则 mousedown（左键）进 xterm 的 _handleSingleClick 会把
//     刚选好的词清掉（selectionStartLength=0），手指抬起的微小
//     位移还会留下一个单格选区（实测只框住 “8” 一个字符）；
//     抬指后在抬指点重新弹出气泡。 ---
function screenCellAtPoint(clientX: number, clientY: number, clamp: boolean): Cell | null {
  if (!term || !termEl.value) return null
  const screen = termEl.value.querySelector('.xterm-screen') as HTMLElement | null
  if (!screen) return null
  // 与 xterm 自身的选区坐标换算一致（ceil + 半格偏移，见
  // terminalSelection.pointToCell）：旧版 floor 在词边界处会差
  // 一列，手指落在词尾边缘时误选相邻的单字词。xterm 换算会减掉
  // padding、格宽按内容区算，这里同样从计算样式取 padding 传进
  // 去（F-05），否则带 padding 的元素上最右列/最下列会差一格。
  const cs = getComputedStyle(screen)
  const padding: CellPadding = {
    left: parseFloat(cs.paddingLeft) || 0,
    top: parseFloat(cs.paddingTop) || 0,
    right: parseFloat(cs.paddingRight) || 0,
    bottom: parseFloat(cs.paddingBottom) || 0,
  }
  return pointToCell(clientX, clientY, screen.getBoundingClientRect(), term.cols, term.rows, clamp, padding)
}

function cellAtPoint(clientX: number, clientY: number): Cell | null {
  return screenCellAtPoint(clientX, clientY, false)
}

function showCopyBubble(clientX: number, clientY: number) {
  const below = clientY < 84 // 手指太靠上，气泡改放手指下方，免得被顶栏切掉
  const x = Math.min(Math.max(clientX, 96), window.innerWidth - 96) // 气泡三个按钮约 148px 宽（英文约 174px），半宽 74~87px，夹取留余量
  const y = below
    ? Math.min(clientY, window.innerHeight - 64)
    : Math.max(clientY, 56)
  copyBubble.value = { x, y, below }
}

function hideCopyBubble() {
  copyBubble.value = null
}

function handleLongPress(clientX: number, clientY: number) {
  if (!term) return
  longPressFired = true
  pressing.value = false
  suppressClickUntil = Date.now() + 800
  dragSelectionActive = false
  dragAnchorStart = null
  dragAnchorEnd = null
  const cell = cellAtPoint(clientX, clientY)
  let selected = false
  if (cell) {
    const buf = term.buffer.active
    const bufferRow = cell.row + buf.viewportY
    const line = buf.getLine(bufferRow)
    const text = line ? line.translateToString(true) : ''
    // cell.col 是格子列，findWordRange 要 JS 字符串下标：含宽字符的行
    // 须先按格宽反向换算（cellColToCharIndex），直接拿格子列当下标
    // 会选到隔壁词（F-02：点“文”第二格选中了 test）。
    const word = findWordRange(text, cellColToCharIndex(line, text, cell.col))
    if (word) {
      // 词区是字符下标，select 要的是格子列：含宽字符的行须按格宽
      // 换算（charRangeToCellRange），否则选区偏左、少选；拖动扩选
      // 的锚点同样记格子列，与 pointToCell 给的拖动坐标一致。
      const range = charRangeToCellRange(line, text, word.start, word.length)
      term.select(range.col, bufferRow, range.length)
      // 记下初始词区作拖动扩选的锚点（buffer 坐标）。
      dragAnchorStart = { col: range.col, row: bufferRow }
      dragAnchorEnd = { col: range.col + range.length - 1, row: bufferRow }
      dragSelectionActive = true
      selected = true
    } else if (text.trim() !== '') {
      term.selectLines(bufferRow, bufferRow)
      dragAnchorStart = { col: 0, row: bufferRow }
      dragAnchorEnd = { col: term.cols - 1, row: bufferRow }
      dragSelectionActive = true
      selected = true
    }
  }
  if (!selected) {
    term.selectAll()
  }
  if (dragSelectionActive) attachDragExtendListener()
  showCopyBubble(clientX, clientY)
}

async function copyFromBubble() {
  await copySelection()
  hideCopyBubble()
}

// 长按气泡里的粘贴：剪贴板 API 不可用时同样走下方输入框回退
// （pasteFromClipboard 里处理）；选区留着不动。
async function pasteFromBubble() {
  hideCopyBubble()
  await pasteFromClipboard()
}

function selectAllFromBubble() {
  term?.selectAll()
  showNotice(t('terminal.selectedAll'))
  // 气泡留着，用户接着点「复制」即可。
}

function clearLongPressTimers() {
  if (longPressTimer) {
    clearTimeout(longPressTimer)
    longPressTimer = null
  }
  if (pressRingTimer) {
    clearTimeout(pressRingTimer)
    pressRingTimer = null
  }
}

function onTouchStart(e: TouchEvent) {
  const t = e.touches[0]
  if (!t) return
  // 新一次触摸先收掉旧气泡与旧选区（点终端打字、开始新长按都一样）。
  if (copyBubble.value) {
    hideCopyBubble()
    term?.clearSelection()
  }
  touchStartX = t.clientX
  touchStartY = t.clientY
  edgeGuardLastY = null
  longPressFired = false
  dragSelectionActive = false
  pressX.value = t.clientX
  pressY.value = t.clientY
  clearLongPressTimers()
  pressRingTimer = setTimeout(() => { pressing.value = true }, PRESS_RING_DELAY_MS)
  longPressTimer = setTimeout(() => handleLongPress(t.clientX, t.clientY), LONG_PRESS_MS)
}

// touchmove 现在是 passive：普通拖动要第一时间交给浏览器原生
// 滚动，不能让 JS 监听挡在前面（上一版的非 passive 监听让 iOS
// 每次拖动都要先等 JS 跑完才开始滚，拖起来发滞；而且手指落在
// 滚动条轨道附近拖动时也一样被挡）。这里只做长按取消判断，绝
// 不 preventDefault。长按后拖动扩选需要 preventDefault 拦住
// 滚动，由 handleLongPress 时挂上的 onDragExtendTouchMove 专门
// 处理。
function onTouchMove(e: TouchEvent) {
  const t = e.touches[0]
  if (!t) return
  if (longPressFired) {
    // 拖动扩选由 onDragExtendTouchMove 处理；选了全部（无锚点）
    // 时拖动就是普通滚动，收掉气泡即可。
    if (!dragSelectionActive) hideCopyBubble()
    return
  }
  if (Math.abs(t.clientX - touchStartX) > MOVE_THRESHOLD_PX || Math.abs(t.clientY - touchStartY) > MOVE_THRESHOLD_PX) {
    clearLongPressTimers()
    pressing.value = false
  }
}

// 边界守卫：终端框上单独挂的非 passive touchmove 监听，只在回滚到
// 顶/到底后再往外拖时 preventDefault，拦住 iOS 可视区平移（页面晃
// 动 + 右缘指示条 + 顶栏滑出）。终端还能滚时完全不动手——原生滚动
// 照常走，模板上那个 passive 的 onTouchMove 不受影响。边界用 buffer
// 状态判定（viewportY/length/rows 是纯内存取值，不触发布局；
// .xterm-viewport 的 scrollTop 读不得——它只是外层容器，
// scrollHeight 恒等于 clientHeight，89d0e4a 已证实改它是空操作）。
// 处理函数必须极轻：上一版的非 passive 监听让 iOS 每次拖动都先等
// JS 跑完才开始滚，拖起来发滞，这里绝不能重蹈覆辙。长按扩选期间
// 不插手（onDragExtendTouchMove 负责）。
function onEdgeGuardTouchMove(e: TouchEvent) {
  if (longPressFired || dragSelectionActive || !term) return
  const t = e.touches[0]
  if (!t || !e.cancelable) return
  if (edgeGuardLastY === null) {
    edgeGuardLastY = t.clientY
    return
  }
  const dy = t.clientY - edgeGuardLastY
  edgeGuardLastY = t.clientY
  if (dy === 0) return
  const buf = term.buffer.active
  if (shouldBlockEdgeDrag(dy, buf.viewportY, buf.length, term.rows)) {
    e.preventDefault()
  }
}

// 仅长按后拖动扩选期间挂在终端框上的非 passive touchmove 监听：
// preventDefault 拦住终端原生滚动，选区从初始词/行扩展到手指处。
function onDragExtendTouchMove(e: TouchEvent) {
  if (!dragSelectionActive || !term || !termEl.value) return
  if (e.cancelable) e.preventDefault()
  const t = e.touches[0]
  if (!t) return
  if (dragAnchorStart && dragAnchorEnd) {
    const cell = screenCellAtPoint(t.clientX, t.clientY, true)
    if (cell) {
      const buf = term.buffer.active
      const cur: Cell = { col: cell.col, row: cell.row + buf.viewportY }
      const start = compareCells(dragAnchorStart, cur) <= 0 ? dragAnchorStart : cur
      const end = compareCells(dragAnchorEnd, cur) >= 0 ? dragAnchorEnd : cur
      const range = rangeBetween(term.cols, start, end)
      term.select(range.col, range.row, range.length)
    }
  }
  // 气泡位置过时了，收掉，抬指时再在抬指点弹出。
  hideCopyBubble()
}

function attachDragExtendListener() {
  termEl.value?.addEventListener('touchmove', onDragExtendTouchMove, { passive: false })
}

function detachDragExtendListener() {
  termEl.value?.removeEventListener('touchmove', onDragExtendTouchMove)
}

function onTouchEnd(e: TouchEvent) {
  clearLongPressTimers()
  pressing.value = false
  if (longPressFired) {
    // 关键：touchend 后 iOS 会补发兼容鼠标事件（mousemove → mousedown
    // 左键 → mouseup → click），xterm 的 _handleSingleClick 在
    // mousedown 里把 selectionStartLength 置 0——刚选好的词会被清
    // 掉，手指抬起的微小位移还会留下一个单格选区（实测只框住 “8”
    // 一个字符）。这里 preventDefault 拦住整组兼容事件，选区才
    // 保得住；只在长按已触发时拦，普通点按不受影响。
    if (e.cancelable) e.preventDefault()
    const t = e.changedTouches[0]
    if (t && term?.getSelection()) {
      showCopyBubble(t.clientX, t.clientY)
    }
  }
  dragSelectionActive = false
  dragAnchorStart = null
  dragAnchorEnd = null
  edgeGuardLastY = null
  detachDragExtendListener()
}

// --- 按键滚动（第一排的 上翻/下翻）：点一下滚一屏。---
// 自定义滚动条已删：用户说每次滑动几乎都是触发最右侧系统自带
// 的页面指示条，绿圈滑块没必要保留。滚动只走内容区手指拖动
// （原生滚动）+ 这两个按钮。触屏上原生滚动条仍隐藏（见下方非
// scoped style），电脑端不动。
//
// 根因（89d0e4a 的按钮点了没效果）：上一版 scrollPage 直接改
// .xterm-viewport 的 scrollTop，但 xterm.js 6.0 里 .xterm-viewport
// 是个空的覆盖层 div（CoreBrowserTerminal.ts 里建出来只给
// OverviewRuler/DomRenderer 用，本项目两个都没开），真正的滚动
// 由 Viewport 服务的 SmoothScrollableElement（.xterm-scrollable-element，
// 裹着 .xterm-screen）管，滚动状态存在 buffer 的 ydisp 里。空 div
// 的 scrollHeight == clientHeight，pageScrollTarget 夹取后永远是 0，
// 赋值是静默空操作——按钮看着能点，实际什么都没滚。修法：走
// Terminal 公开 API term.scrollLines（与键盘 PageUp 同一路，
// CoreBrowserTerminal.ts:877），由 xterm 内部夹取与同步滚动条。
function scrollPage(direction: 'up' | 'down') {
  if (!term) return
  term.scrollLines(pageScrollLines(term.rows, direction))
}

// 进设备页的收尾：设备加载成功后停在密码框等用户输密码，不自动连。
async function enterDevice() {
  const ok = await loadDevice()
  if (!ok || disposed) return
  status.value = 'closed'
  showPasswordPrompt()
}

// 同一组件内切到另一个设备的终端（地址栏改 /devices/:id，F-09）：
// 旧版 loadDevice 只在 onMounted 跑，复用组件时 disposed 不重置、
// connect() 首行拒绝，页面死掉。这里先断开旧会话、清掉旧终端内容，
// 再按新 id 重新进设备页。
watch(() => route.params.id, async (newId, oldId) => {
  if (!newId || newId === oldId) return
  disconnect()
  device.value = null
  error.value = ''
  term?.clear()
  await enterDevice()
})

onMounted(async () => {
  term = new Terminal({
    cursorBlink: true,
    fontSize: 12,
    fontFamily: 'ui-monospace, SFMono-Regular, Menlo, monospace',
    scrollback: 1000,
    theme: { background: '#000000', foreground: '#e5e7eb', cursor: '#e5e7eb' },
  })
  fit = new FitAddon()
  term.loadAddon(fit)
  if (termEl.value) {
    term.open(termEl.value)
    fit.fit()
    // 边界守卫：单独的非 passive touchmove 监听，只在回滚到顶/到底
    // 后再往外拖时拦住 iOS 可视区平移（见 onEdgeGuardTouchMove）。
    termEl.value.addEventListener('touchmove', onEdgeGuardTouchMove, { passive: false })
  }
  term.onData((data) => sendInput(data))
  term.onResize(() => sendResize())
  resizeObserver = new ResizeObserver(() => scheduleFit())
  if (termEl.value) resizeObserver.observe(termEl.value)
  window.addEventListener('resize', scheduleFit)
  // 键盘弹起/收起、页面滚动都可能改变可视区，跟着调容器高度。
  const vv = window.visualViewport
  if (vv) {
    vv.addEventListener('resize', scheduleViewportApply)
    vv.addEventListener('scroll', scheduleViewportApply)
  }
  // 终端页本身不滚（见下方 terminal-locked 的 CSS）：文档比可视区
  // 高，拖动就会带出页面滚动指示条；锁只在终端路由上生效，离开即摘。
  document.documentElement.classList.add('terminal-locked')

  // 第一阶段 A/B 实验：读 URL 参数，一次构建分别测 A/B；?vv=1 显示
  // 调试条。无参数时上面两行都不走，行为与现行完全一致。
  touchVariant.value = parseTouchExperiment(window.location.search)
  showVvDebug.value = hasViewportDebug(window.location.search)
  if (showVvDebug.value) {
    vvDebugTimer = setInterval(updateVvDebug, 100)
  }

  await enterDevice()
})

onUnmounted(() => {
  disposed = true
  clearConnectTimer()
  if (fitTimer) clearTimeout(fitTimer)
  if (noticeTimer) clearTimeout(noticeTimer)
  if (vvTimer) clearTimeout(vvTimer)
  if (vvDebugTimer) clearInterval(vvDebugTimer)
  clearLongPressTimers()
  detachDragExtendListener()
  if (termEl.value) termEl.value.removeEventListener('touchmove', onEdgeGuardTouchMove)
  edgeGuardLastY = null
  const vv = window.visualViewport
  if (vv) {
    vv.removeEventListener('resize', scheduleViewportApply)
    vv.removeEventListener('scroll', scheduleViewportApply)
  }
  document.documentElement.classList.remove('terminal-kb-open')
  document.documentElement.classList.remove('terminal-locked')
  resizeObserver?.disconnect()
  window.removeEventListener('resize', scheduleFit)
  ws?.close()
  ws = null
  term?.dispose()
  term = null
  fit = null
})
</script>

<style>
/* 键盘弹起时隐藏移动端底部导航：iOS 上 fixed 底栏可能被顶到键盘
   上方挤占终端空间；终端页内导航（返回/断开）已够用。 */
html.terminal-kb-open .mobile-bottom-nav { display: none !important; }
/* 全屏时手机按键栏贴着屏幕底边，底部留出 iPhone home indicator 安全区。 */
.terminal-fullscreen .key-bar-mobile { padding-bottom: env(safe-area-inset-bottom); }
/* 触屏上隐藏 xterm 原生滚动条（约 7px 宽的悬浮指示条，手指抓
   不住）；滚动只走内容区手指拖动 + 第一排的 上翻/下翻 按钮。
   自定义滚动条已删（用户说滑块没必要保留）；电脑端不动。
   注意：.xterm-viewport 只是外层容器（CSS 里虽写了 overflow-y:
   scroll，但装的内容不溢出、本身不滚——89d0e4a 已证实直接改它
   的 scrollTop 是静默空操作）；真正滚动的是它里面的
   .xterm-scrollable-element（VS Code SmoothScrollableElement，
   滚动位置存在 buffer 的 ydisp 里）。隐藏原生滚动条与
   overscroll-behavior 的规则两边都写，其中 scrollable-element
   上那条才是管滚动链的。 */
@media (pointer: coarse) {
  .terminal-box .xterm-scrollable-element::-webkit-scrollbar { width: 0; height: 0; }
  .terminal-box .xterm-scrollable-element { scrollbar-width: none; }
  /* xterm 自带的自定义滚动条（.scrollbar > .slider，VS Code 式淡入淡出、
     可拖动）：藏原生滚动条的规则对它无效，触屏上一直在右缘亮着、拖动
     几乎必触发。触屏只用手指拖动 + 上翻/下翻按钮滚动，不需要它。
     只在粗指针（触屏）下藏，电脑端保留。 */
  .terminal-box .xterm-scrollable-element > .scrollbar { display: none; }
  /* 真正带原生滚动条的是 .xterm-viewport（xterm.css 里 overflow-y:
     scroll），之前只写在 .xterm-scrollable-element 上等于没写。 */
  .terminal-box .xterm-viewport::-webkit-scrollbar { width: 0; height: 0; }
  .terminal-box .xterm-viewport { scrollbar-width: none; overscroll-behavior: none; }
}
/* 键盘弹起时页面本身不能滚：文档比可视区高时 iOS 会在屏幕右缘画出
   页面滚动指示条（截图里键盘弹出后那条白色细条就是它——它在终端框
   外、不属于自定义滚动条，9a4e67f 只藏了终端 viewport 的原生滚动
   条，没管文档这一层），拖它会滚整个页面。文档偏高的两处：.app-frame
   的 min-height: 100vh（键盘弹起后可视区只剩约 560px，文档仍按
   852px 算）与 .app-content 底部 88px 预留（给已藏起的移动端底栏
   留的）。键盘弹起时底栏已藏起、终端容器已按可视高度缩好，页面本
   就不该再滚：去掉 100vh 下限与底部预留，让文档高度正好等于可视
   高度，指示条消失。只在键盘弹起时生效（html.terminal-kb-open 由
   applyKeyboardLayout 切换），收起键盘后恢复原样。 */
/* 终端页本身不能滚：文档比可视区高时 iOS 会在屏幕右缘画出页面滚动
   指示条，拖动终端时它就跟着出来（2026-12-06 两次录屏复验）。
   键盘弹起时是一回事（可视区约 560px、文档按 852px 算）；键盘收起
   时文档仍比可视区高约 113px（容器 100dvh-7rem + 顶栏 + 底部 88px
   预留 + 页脚），一样能滚。所以锁不能只绑键盘弹起：挂载终端路由
   就加锁（html.terminal-locked 由 onMounted/onUnmounted 切换），
   离开路由即恢复，其他页不受影响。壳的 100vh 下限去掉、页脚不占位、
   文档滚动锁死；终端滚自己的回滚区，不受影响。2026-12-06 录屏复验
   补：光 overflow: hidden 不够——键盘弹起时拖动仍会整页回弹晃动，
   故文档层也加 overscroll-behavior: none（边界不串联也不回弹）。 */
html.terminal-locked .app-shell { min-height: 0; }
html.terminal-locked .app-footer { display: none; }
html.terminal-locked, html.terminal-locked body { overflow: hidden; overscroll-behavior: none; }
html.terminal-kb-open .app-frame { min-height: 0; }
html.terminal-kb-open .app-content { padding-bottom: 0; }
</style>

<style scoped>
/* 触摸滚动只走终端自己的回滚区，不带动页面；
   长按不唤起 iOS 原生选区/callout，选中由 xterm 自己画。 */
.terminal-box {
  position: relative;
  -webkit-touch-callout: none;
  -webkit-user-select: none;
  user-select: none;
  touch-action: pan-y;
}
/* 第一阶段 A/B 实验（2026-12-06，任务书 §四）：?touch=a / ?touch=b
   切换 .terminal-box 的 touch-action。A 保留横向平移与双指缩放，
   B 完全禁止浏览器接管该区域的触摸手势。实验结束删除。
   注意：A/B 下浏览器不再接管垂直手势，终端原生滚动随之停掉——
   这正是实验要验证的（只看竖条与顶栏是否还动，不要求内容能滚）。 */
.terminal-box.touch-exp-a {
  touch-action: pan-x pinch-zoom;
}
.terminal-box.touch-exp-b {
  touch-action: none;
}
/* visualViewport 调试条（?vv=1 才显示）：fixed + top 跟着 offsetTop
   走，始终贴在可视区顶边；pointer-events: none，不挡手势。
   实验结束删除。 */
.vv-debug-bar {
  position: fixed;
  left: 0;
  right: 0;
  z-index: 9999;
  padding: 2px 8px;
  background: rgba(0, 0, 0, 0.75);
  color: #fff;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 11px;
  line-height: 1.5;
  white-space: nowrap;
  overflow: hidden;
  pointer-events: none;
}
/* 防滚动链：终端滚到顶/到底再拖，不把页面一起带走。
   两边都写：xterm.css 里 overflow-y: scroll 的是 .xterm-viewport，
   它才是原生滚动的容器；.xterm-scrollable-element 是 position:
   relative 的容器。之前只写后者，页面照样跟着滚（2026-12-06
   用户 iPhone 真机反馈：最右侧页面指示条几乎每次拖动都触发）。
   2026-12-06 录屏复验：contain 只拦住了滚动串联，没拦住 iOS 的
   回弹——键盘弹起时可视区（约 560px）比布局区（852px）小，手指
   一拖页面就整页橡皮筋式地晃（顶栏滑出去、指示条出来，松手才弹
   回来）。改 none：边界处既不串联也不回弹，终端滚到头就停死。 */
.terminal-box :deep(.xterm-scrollable-element) {
  overscroll-behavior: none;
}
.terminal-box :deep(.xterm-viewport) {
  overscroll-behavior: none;
}
.terminal-box :deep(.xterm) {
  -webkit-touch-callout: none;
}

/* 一行收起的提示：占一行，点开看全文。 */
.hint-toggle {
  display: flex;
  width: 100%;
  align-items: center;
  gap: 8px;
  border: 0;
  background: transparent;
  padding: 0;
  color: var(--wh-muted);
  font-size: 12px;
  text-align: left;
  cursor: pointer;
}

/* 按键栏：大触点、点按有缩放反馈、禁双击缩放。 */
.key-btn {
  display: inline-flex;
  min-height: 48px;
  min-width: 0;
  align-items: center;
  justify-content: center;
  border: 1px solid var(--wh-border);
  border-radius: 8px;
  background: var(--wh-surface-soft);
  color: var(--wh-text);
  font-size: 12px;
  font-weight: 500;
  white-space: nowrap;
  touch-action: manipulation;
  -webkit-user-select: none;
  user-select: none;
  transition: transform 0.06s ease, background 0.12s ease;
}
.key-btn:active:not(:disabled) {
  transform: scale(0.95);
  background: var(--wh-primary-soft);
}
.key-btn:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}
.key-btn-main {
  min-height: 52px;
  font-size: 14px;
  font-weight: 600;
}

/* 手机主栏：6 个常用键等宽分满整行（iPhone 14 Pro 393px 上每键约 50px），
   12px 字 + 不换行，Ctrl+C 在窄屏上也不折行。 */
.key-btn-mobile {
  flex: 1 1 0;
  min-width: 0;
  font-size: 12px;
  white-space: nowrap;
}
/* “更多”入口：固定 40px 窄按钮，不挤占主栏键宽。 */
.key-btn-more {
  flex: 0 0 40px;
  font-size: 12px;
  white-space: nowrap;
}

/* 手机按键栏再缩小：主栏 40px、第二排 36px，省出终端行数；主栏
   6 个键（Esc、Ctrl+C、上翻、下翻、粘贴、“更多”），字 11px，
   高度 40px；第二排 8 个键，11px 字。只压 .key-bar-mobile 下
   的按钮，电脑端按键栏（52px/48px）不动；气泡按钮已是 36px，
   不再动。高度不低于 32px，仍点得准。
   （.key-btn-main 规则放后面：与 .key-btn 同为两类选择器，后者胜。） */
.key-bar-mobile .key-btn {
  min-height: 36px;
  font-size: 11px;
}
.key-bar-mobile .key-btn-main {
  min-height: 40px;
  font-size: 11px;
}

/* 长按进行中的圆环：按住即出现，脉冲提示“已识别，松手就选中”。 */
.press-ring {
  position: fixed;
  z-index: 60;
  width: 48px;
  height: 48px;
  margin: -24px 0 0 -24px;
  border: 2px solid #3b82f6;
  border-radius: 50%;
  background: rgba(59, 130, 246, 0.12);
  pointer-events: none;
  animation: pulse-ring 1s infinite;
}

/* 长按选中后的复制气泡：贴在手指附近，一点即复制。
   紧凑版：按钮 36px 高、13px 字，三个按钮一共约 148px 宽，
   不再占终端一大块；仍不小于 36px 触点，点得准。 */
.copy-bubble {
  position: fixed;
  z-index: 60;
  display: flex;
  gap: 4px;
  transform: translate(-50%, calc(-100% - 8px));
  border: 1px solid var(--wh-border);
  border-radius: 8px;
  background: var(--wh-surface);
  padding: 4px;
  box-shadow: var(--wh-shadow);
}
.copy-bubble.below {
  transform: translate(-50%, 10px);
}
.copy-bubble-btn {
  min-width: 44px;
  min-height: 36px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--wh-text);
  font-size: 13px;
  font-weight: 600;
  touch-action: manipulation;
}
.copy-bubble-btn.primary {
  background: var(--wh-primary);
  color: #fff;
}
.copy-bubble-btn:active {
  transform: scale(0.96);
}

</style>
