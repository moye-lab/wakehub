<template>
  <div class="snip-backdrop" @click.self="emit('close')">
    <section class="snip-sheet" role="dialog" aria-modal="true" :aria-label="t('terminal.snippets')">
      <div class="snip-handle" aria-hidden="true" />
      <div class="snip-head">
        <strong>{{ t('terminal.snippetsTitle') }}</strong>
        <button type="button" class="snip-close" :aria-label="t('common.close')" @click="emit('close')">✕</button>
      </div>
      <p class="snip-hint">{{ t('terminal.snippetsHint') }}</p>

      <label class="snip-auto">
        <input type="checkbox" :checked="autoEnter" @change="emit('update:autoEnter', ($event.target as HTMLInputElement).checked)" />
        <span>{{ t('terminal.snippetsAutoEnter') }}</span>
      </label>

      <ul v-if="snippets.length > 0" class="snip-list">
        <li v-for="s in snippets" :key="s.id" class="snip-item">
          <button type="button" class="snip-run" :disabled="!connected" @click="emit('run', s.text)">
            <code>{{ s.text }}</code>
          </button>
          <button type="button" class="snip-del" :aria-label="t('common.delete')" @click="remove(s.id)">✕</button>
        </li>
      </ul>
      <p v-else class="snip-empty">{{ t('terminal.snippetsEmpty') }}</p>

      <form class="snip-add" @submit.prevent="add">
        <input
          v-model="draft"
          class="input"
          type="text"
          autocapitalize="off"
          autocorrect="off"
          spellcheck="false"
          :maxlength="MAX_SNIPPET_LENGTH"
          :placeholder="t('terminal.snippetsPlaceholder')"
        />
        <button type="submit" class="btn-primary shrink-0" :disabled="!draft.trim() || snippets.length >= MAX_SNIPPETS">{{ t('terminal.snippetsAdd') }}</button>
      </form>
    </section>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { t } from '../locales'
import { MAX_SNIPPETS, MAX_SNIPPET_LENGTH, newSnippetId, type Snippet } from '../utils/terminalPrefs'

const props = defineProps<{
  snippets: Snippet[]
  autoEnter: boolean
  connected: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'run', text: string): void
  (e: 'update:snippets', value: Snippet[]): void
  (e: 'update:autoEnter', value: boolean): void
}>()

const draft = ref('')

function add() {
  const text = draft.value.trim()
  if (!text || props.snippets.length >= MAX_SNIPPETS) return
  emit('update:snippets', [...props.snippets, { id: newSnippetId(), text }])
  draft.value = ''
}

function remove(id: string) {
  emit('update:snippets', props.snippets.filter((s) => s.id !== id))
}
</script>

<style scoped>
.snip-backdrop {
  position: fixed;
  z-index: 90;
  inset: 0;
  display: flex;
  align-items: flex-end;
  justify-content: center;
  background: rgba(4, 12, 25, 0.5);
}
.snip-sheet {
  display: flex;
  width: 100%;
  max-width: 560px;
  max-height: 78dvh;
  flex-direction: column;
  gap: 10px;
  overflow-y: auto;
  border: 1px solid var(--wh-border);
  border-bottom: 0;
  border-radius: 18px 18px 0 0;
  background: var(--wh-surface);
  padding: 8px 16px calc(16px + env(safe-area-inset-bottom));
  color: var(--wh-text);
}
.snip-handle {
  width: 38px;
  height: 4px;
  margin: 0 auto 2px;
  border-radius: 99px;
  background: var(--wh-border);
}
.snip-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 15px;
}
.snip-close,
.snip-del {
  display: inline-grid;
  width: 36px;
  height: 36px;
  place-items: center;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--wh-muted);
}
.snip-hint {
  margin: 0;
  color: var(--wh-muted);
  font-size: 12px;
}
.snip-auto {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
}
.snip-auto input {
  width: 18px;
  height: 18px;
  accent-color: var(--wh-primary);
}
.snip-list {
  display: grid;
  gap: 6px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.snip-item {
  display: flex;
  align-items: center;
  gap: 6px;
}
.snip-run {
  min-width: 0;
  min-height: 44px;
  flex: 1;
  border: 1px solid var(--wh-border);
  border-radius: 9px;
  background: var(--wh-surface-soft);
  padding: 0 12px;
  color: var(--wh-text);
  text-align: left;
  touch-action: manipulation;
}
.snip-run:active:not(:disabled) {
  background: var(--wh-primary-soft);
}
.snip-run:disabled {
  opacity: 0.5;
}
.snip-run code {
  display: block;
  overflow: hidden;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 13px;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.snip-empty {
  margin: 4px 0;
  color: var(--wh-subtle);
  font-size: 13px;
  text-align: center;
}
.snip-add {
  display: flex;
  gap: 8px;
}
</style>
