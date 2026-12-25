<!-- 统一的加载失败状态（v0.2.9 问题 16）：接口失败不白屏、不用假数据。
     完整版居中展示（列表为空时替代空状态）；compact 版为一行横条
     （列表已有旧数据时置顶提示，不遮住旧数据）。 -->
<template>
  <div v-if="compact" class="alert alert-danger flex flex-wrap items-center justify-between gap-3">
    <span class="min-w-0">{{ t('devices.loadFailedTitle') }}：{{ message }}</span>
    <button type="button" class="btn-secondary shrink-0" @click="$emit('retry')">{{ t('common.retry') }}</button>
  </div>
  <div v-else class="flex flex-col items-center justify-center px-4 py-12 text-center">
    <p class="font-semibold text-danger">{{ t('devices.loadFailedTitle') }}</p>
    <p class="subtle mt-1 max-w-sm">{{ message }}</p>
    <button type="button" class="btn-secondary mt-4" @click="$emit('retry')">{{ t('common.retry') }}</button>
  </div>
</template>

<script setup lang="ts">
import { t } from '../locales'

withDefaults(defineProps<{ message: string; compact?: boolean }>(), { compact: false })
defineEmits<{ (e: 'retry'): void }>()
</script>
