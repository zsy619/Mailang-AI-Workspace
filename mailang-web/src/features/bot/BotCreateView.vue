<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ArrowLeft, Check, Loader2 } from 'lucide-vue-next'

import PageHeader from '@/components/layout/PageHeader.vue'
import BotForm from './components/BotForm.vue'
import { createBot } from './api'
import { listConfigs } from '@/features/settings/api'
import type { BotInput, ModelConfig } from '@/lib/types'
import { useAppStore } from '@/stores/app'
import { useToast } from '@/lib/toast'

const router = useRouter()
const app = useAppStore()
const toast = useToast()

const configs = ref<ModelConfig[]>([])
const saving = ref(false)
const form = ref<BotInput>({
  name: '',
  avatar: '🧠',
  description: '',
  system_prompt: '',
  model_config_id: '',
  image_model_config_id: '',
  video_model_config_id: '',
  temperature: 0.7,
  max_tokens: 4096,
  welcome_message: '',
  allow_tools: false,
  require_review: false,
  tags: [],
})

const canSubmit = computed(() => form.value.name.trim().length > 0 && !saving.value)

onMounted(async () => {
  try {
    configs.value = await listConfigs()
  } catch (err) {
    toast.error((err as Error).message)
  }
})

watch(
  () => configs.value.length,
  () => {
    if (!form.value.model_config_id) {
      form.value.model_config_id =
        configs.value.find((c) => (c.category === 'chat' || !c.category) && c.is_default)?.id ??
        configs.value.find((c) => c.category === 'chat' || !c.category)?.id ??
        ''
    }
    if (!form.value.image_model_config_id) {
      form.value.image_model_config_id = configs.value.find((c) => c.category === 'image' && c.is_default)?.id ?? ''
    }
    if (!form.value.video_model_config_id) {
      form.value.video_model_config_id = configs.value.find((c) => c.category === 'video' && c.is_default)?.id ?? ''
    }
  },
)

async function submit() {
  if (!canSubmit.value) return
  saving.value = true
  try {
    const bot = await createBot(form.value)
    app.bump()
    toast.success('Bot 已创建')
    router.push(`/bots/${bot.id}`)
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <PageHeader title="新建 Bot" description="配置一个只属于你的 AI 智能体">
      <template #actions>
        <button type="button" class="ml-btn text-dim" @click="router.push('/bots')">
          <ArrowLeft :size="14" />
          返回
        </button>
        <button type="button" class="ml-btn ml-btn-primary" :disabled="!canSubmit" @click="submit">
          <Loader2 v-if="saving" :size="14" class="animate-spin" />
          <Check v-else :size="14" />
          创建 Bot
        </button>
      </template>
    </PageHeader>

    <div class="min-h-0 flex-1 overflow-y-auto">
      <div class="mx-auto w-full max-w-[760px] px-8 py-8 pb-16">
        <BotForm v-model="form" :configs="configs" />
      </div>
    </div>
  </div>
</template>
