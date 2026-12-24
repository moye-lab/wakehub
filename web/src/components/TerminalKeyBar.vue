<template>
  <div class="kb" role="toolbar" :aria-label="t('terminal.keyBarAria')">
    <!-- 第一排：Esc Tab Ctrl Alt ← ↓ ↑ → ⋯（极简核心键，默认单排约 36px，把竖向空间全留给终端）。
         Ctrl / Alt 是粘滞键：点一下只管下一次输入，再点一下锁定，第三下关闭。
         所有键用 pointerdown + preventDefault 触发：响应即时，不抢走终端焦点。 -->
    <div class="kb-row kb-main">
      <button
        v-for="k in MOBILE_ROW1_KEYS"
        :key="k.label"
        type="button"
        class="kb-key kb-mono"
        :disabled="!connected"
        @pointerdown.prevent="onDown($event, k.seq, false)"
        @keydown.enter.prevent="fire(k.seq)"
        @keydown.space.prevent="fire(k.seq)"
        @contextmenu.prevent
      >{{ k.label }}</button>

      <button
        type="button"
        class="kb-key kb-mod kb-mono"
        :class="modClass(ctrl)"
        :aria-pressed="ctrl !== 'off'"
        :disabled="!connected"
        @pointerdown.prevent="onModDown($event, 'ctrl')"
        @keydown.enter.prevent="emit('toggle-mod', 'ctrl')"
        @keydown.space.prevent="emit('toggle-mod', 'ctrl')"
        @contextmenu.prevent
      >Ctrl</button>
      <button
        type="button"
        class="kb-key kb-mod kb-mono"
        :class="modClass(alt)"
        :aria-pressed="alt !== 'off'"
        :disabled="!connected"
        @pointerdown.prevent="onModDown($event, 'alt')"
        @keydown.enter.prevent="emit('toggle-mod', 'alt')"
        @keydown.space.prevent="emit('toggle-mod', 'alt')"
        @contextmenu.prevent
      >Alt</button>

      <button
        v-for="k in MOBILE_ARROWS"
        :key="k.label"
        type="button"
        class="kb-key kb-arrow"
        :disabled="!connected"
        :aria-label="k.label"
        @pointerdown.prevent="onDown($event, k.seq, true)"
        @pointerup="stopRepeat"
        @pointercancel="stopRepeat"
        @keydown.enter.prevent="fire(k.seq)"
        @keydown.space.prevent="fire(k.seq)"
        @contextmenu.prevent
      >{{ k.label }}</button>

      <button
        type="button"
        class="kb-key kb-more"
        :class="{ 'is-expanded': expanded }"
        :aria-expanded="expanded"
        :aria-label="expanded ? t('terminal.collapseKeys') : t('terminal.expandKeys')"
        :title="expanded ? t('terminal.collapseKeys') : t('terminal.expandKeys')"
        @pointerdown.prevent="onToggleExpand($event)"
        @keydown.enter.prevent="emit('toggle-expand')"
        @keydown.space.prevent="emit('toggle-expand')"
        @contextmenu.prevent
      >⋯</button>
    </div>

    <!-- 第二排：默认折叠，点 ⋯ 展开。横向滑动工具条：片段、粘贴、^C 等快捷键、编辑键、符号、翻页、复制、字号、全屏。 -->
    <div v-if="expanded" class="kb-row kb-chips" @mousedown.prevent>
      <button type="button" class="kb-chip kb-chip-action" :disabled="!connected" @click="emit('snippets')">{{ t('terminal.snippets') }}</button>
      <button type="button" class="kb-chip kb-chip-action" :disabled="!connected" @click="emit('paste')">{{ t('terminal.paste') }}</button>
      <span class="kb-sep" aria-hidden="true" />
      <button
        v-for="k in CTRL_SHORTCUT_KEYS"
        :key="k.label"
        type="button"
        class="kb-chip kb-mono"
        :disabled="!connected"
        @click="fire(k.seq)"
      >{{ k.label }}</button>
      <span class="kb-sep" aria-hidden="true" />
      <button
        v-for="k in EDIT_KEYS"
        :key="k.label"
        type="button"
        class="kb-chip kb-mono"
        :disabled="!connected"
        @click="fire(k.seq)"
      >{{ k.label }}</button>
      <span class="kb-sep" aria-hidden="true" />
      <button
        v-for="k in SYMBOL_KEYS"
        :key="k.label"
        type="button"
        class="kb-chip kb-chip-sym kb-mono"
        :disabled="!connected"
        @click="fire(k.seq)"
      >{{ k.label }}</button>
      <span class="kb-sep" aria-hidden="true" />
      <button type="button" class="kb-chip" @click="emit('scroll', 'up')">{{ t('terminal.scrollUp') }}</button>
      <button type="button" class="kb-chip" @click="emit('scroll', 'down')">{{ t('terminal.scrollDown') }}</button>
      <button type="button" class="kb-chip" @click="emit('copy')">{{ t('common.copy') }}</button>
      <button type="button" class="kb-chip kb-mono" :aria-label="t('terminal.fontSmaller')" @click="emit('font', -1)">A−</button>
      <button type="button" class="kb-chip kb-mono" :aria-label="t('terminal.fontLarger')" @click="emit('font', 1)">A+</button>
      <button type="button" class="kb-chip" @click="emit('fullscreen')">{{ fullscreen ? t('terminal.exitFullscreen') : t('terminal.fullscreen') }}</button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount } from 'vue'
import { t } from '../locales'
import {
  CTRL_SHORTCUT_KEYS,
  EDIT_KEYS,
  MOBILE_ARROWS,
  MOBILE_ROW1_KEYS,
  SYMBOL_KEYS,
} from '../utils/terminalKeys'
import type { ModMode } from '../utils/terminalModifiers'

withDefaults(defineProps<{
  connected: boolean
  ctrl: ModMode
  alt: ModMode
  fullscreen: boolean
  expanded?: boolean
}>(), {
  expanded: false,
})

const emit = defineEmits<{
  (e: 'send', seq: string): void
  (e: 'toggle-mod', which: 'ctrl' | 'alt'): void
  (e: 'toggle-expand'): void
  (e: 'paste'): void
  (e: 'scroll', dir: 'up' | 'down'): void
  (e: 'copy'): void
  (e: 'snippets'): void
  (e: 'font', delta: number): void
  (e: 'fullscreen'): void
}>()

// 长按方向键连发：按下立刻发一次，400ms 后每 70ms 发一次，抬手/取消即停。
const REPEAT_DELAY_MS = 400
const REPEAT_INTERVAL_MS = 70
let repeatDelay: ReturnType<typeof setTimeout> | null = null
let repeatTimer: ReturnType<typeof setInterval> | null = null

function stopRepeat() {
  if (repeatDelay) {
    clearTimeout(repeatDelay)
    repeatDelay = null
  }
  if (repeatTimer) {
    clearInterval(repeatTimer)
    repeatTimer = null
  }
}

function buzz() {
  try {
    navigator.vibrate?.(6)
  } catch {
    // 不支持就算了
  }
}

function fire(seq: string) {
  buzz()
  emit('send', seq)
}

function onDown(e: PointerEvent, seq: string, repeat: boolean) {
  if (e.pointerType === 'mouse' && e.button !== 0) return
  stopRepeat()
  fire(seq)
  if (repeat) {
    repeatDelay = setTimeout(() => {
      repeatTimer = setInterval(() => emit('send', seq), REPEAT_INTERVAL_MS)
    }, REPEAT_DELAY_MS)
  }
}

function onModDown(e: PointerEvent, which: 'ctrl' | 'alt') {
  if (e.pointerType === 'mouse' && e.button !== 0) return
  buzz()
  emit('toggle-mod', which)
}

function onToggleExpand(e: PointerEvent) {
  if (e.pointerType === 'mouse' && e.button !== 0) return
  buzz()
  emit('toggle-expand')
}

function modClass(mode: ModMode): Record<string, boolean> {
  return { 'is-once': mode === 'once', 'is-lock': mode === 'lock' }
}

onBeforeUnmount(stopRepeat)
</script>

<style scoped>
.kb {
  display: flex;
  flex-direction: column;
  gap: 4px;
  border-top: 1px solid #232732;
  background: #13141c;
  padding: 4px 5px calc(4px + env(safe-area-inset-bottom));
  user-select: none;
  -webkit-user-select: none;
  -webkit-touch-callout: none;
}
.kb-row {
  display: flex;
  gap: 4px;
}
.kb-main > .kb-key {
  flex: 1 1 0;
  min-width: 0;
}

.kb-key {
  display: inline-flex;
  min-height: 34px;
  align-items: center;
  justify-content: center;
  border: 1px solid #292e42;
  border-radius: 7px;
  background: #1f2335;
  color: #c0caf5;
  font-size: 11.5px;
  font-weight: 600;
  line-height: 1;
  touch-action: manipulation;
  transition: transform 0.05s ease, background 0.1s ease, border-color 0.1s ease;
}
.kb-key:active:not(:disabled) {
  transform: scale(0.94);
  background: rgba(99, 102, 241, 0.24);
}
.kb-key:disabled {
  cursor: not-allowed;
  opacity: 0.42;
}
.kb-arrow {
  font-size: 15px;
  font-weight: 500;
}
.kb-more {
  flex: 0 0 34px !important;
  font-size: 15px;
  letter-spacing: 0.5px;
}
.kb-more.is-expanded {
  border-color: #6366f1;
  background: rgba(99, 102, 241, 0.22);
  color: #a5b4fc;
}

.kb-mod.is-once {
  border-color: #6366f1;
  background: rgba(99, 102, 241, 0.22);
  color: #a5b4fc;
}
.kb-mod.is-lock {
  position: relative;
  border-color: #6366f1;
  background: #6366f1;
  color: #fff;
}
.kb-mod.is-lock::after {
  position: absolute;
  right: 28%;
  bottom: 4px;
  left: 28%;
  height: 2px;
  border-radius: 2px;
  background: currentColor;
  content: '';
  opacity: 0.88;
}

.kb-chips {
  align-items: center;
  overflow-x: auto;
  overscroll-behavior-x: contain;
  padding: 1px 0;
  scrollbar-width: none;
  -webkit-overflow-scrolling: touch;
  mask-image: linear-gradient(to right, #000 calc(100% - 20px), transparent);
  -webkit-mask-image: linear-gradient(to right, #000 calc(100% - 20px), transparent);
}
.kb-chips::-webkit-scrollbar {
  display: none;
}
.kb-chip {
  display: inline-flex;
  min-height: 32px;
  min-width: 36px;
  flex: 0 0 auto;
  align-items: center;
  justify-content: center;
  border: 1px solid #292e42;
  border-radius: 7px;
  background: #1a1b26;
  padding: 0 10px;
  color: #c0caf5;
  font-size: 11.5px;
  font-weight: 600;
  white-space: nowrap;
  touch-action: manipulation;
}
.kb-chip:active:not(:disabled) {
  background: rgba(99, 102, 241, 0.24);
}
.kb-chip:disabled {
  cursor: not-allowed;
  opacity: 0.42;
}
.kb-chip-action {
  border-color: rgba(99, 102, 241, 0.45);
  background: rgba(99, 102, 241, 0.14);
  color: #a5b4fc;
}
.kb-chip-sym {
  min-width: 34px;
  padding: 0 8px;
  font-size: 14px;
}
.kb-sep {
  width: 1px;
  height: 20px;
  flex: 0 0 1px;
  margin: 0 2px;
  background: #292e42;
}
.kb-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
}
</style>
