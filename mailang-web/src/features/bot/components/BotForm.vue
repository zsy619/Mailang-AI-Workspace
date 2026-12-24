<script setup lang="ts">
import { computed, ref } from 'vue'

import type { BotInput, ModelConfig } from '@/lib/types'
import { configsByCategory } from '@/lib/models'

const props = defineProps<{
  configs: ModelConfig[]
}>()
const form = defineModel<BotInput>({ required: true })
const tagDraft = ref('')

const temperature = computed({
  get: () => form.value.temperature ?? 0.7,
  set: (value: number) => (form.value.temperature = value),
})

function addTag() {
  const value = tagDraft.value.trim()
  if (!value) return
  const tags = form.value.tags ?? []
  if (!tags.includes(value)) form.value.tags = [...tags, value]
  tagDraft.value = ''
}

function removeTag(tag: string) {
  form.value.tags = (form.value.tags ?? []).filter((t) => t !== tag)
}

const emojiChoices = ['🧠', '🧭', '✍️', '🤖', '📊', '⚙️', '🎨', '🔍']

const chatConfigs = computed(() => configsByCategory(props.configs, 'chat'))
const imageConfigs = computed(() => configsByCategory(props.configs, 'image'))
const videoConfigs = computed(() => configsByCategory(props.configs, 'video'))

const maxTokensHint = computed(() => {
  const cfg = props.configs.find((c) => c.id === form.value.model_config_id)
  return cfg ? `${cfg.display_name} · ${cfg.max_tokens} tokens` : '空间默认模型'
})
</script>

<template>
  <div class="space-y-7">
    <!-- 1. 基础信息 -->
    <section>
      <h3 class="mb-3 text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">基础信息</h3>
      <div class="grid gap-4 sm:grid-cols-[96px_1fr]">
        <div>
          <label class="ml-label">头像</label>
          <div class="flex h-[76px] w-[76px] items-center justify-center rounded-2xl border border-line bg-hover text-[length:calc(26px*var(--ml-font-scale))]">
            {{ form.avatar || '🤖' }}
          </div>
          <div class="mt-2 flex flex-wrap gap-1">
            <button
              v-for="emoji in emojiChoices"
              :key="emoji"
              type="button"
              class="rounded-md px-1.5 py-1 text-[length:calc(14px*var(--ml-font-scale))] transition hover:bg-hover"
              :class="form.avatar === emoji ? 'bg-active' : ''"
              @click="form.avatar = emoji"
            >
              {{ emoji }}
            </button>
          </div>
        </div>
        <div class="space-y-4">
          <div>
            <label class="ml-label">名称 <span class="text-red-500">*</span></label>
            <input v-model="form.name" class="ml-input" placeholder="例如：技术分析专家" maxlength="32" />
          </div>
          <div>
            <label class="ml-label">简介</label>
            <input v-model="form.description" class="ml-input" placeholder="一句话说明这个 Bot 擅长什么" maxlength="80" />
          </div>
          <div>
            <label class="ml-label">标签</label>
            <div class="flex flex-wrap items-center gap-1.5">
              <span v-for="tag in form.tags ?? []" :key="tag" class="ml-chip">
                {{ tag }}
                <button type="button" class="ml-0.5 text-dim2 hover:text-ink" @click="removeTag(tag)">×</button>
              </span>
              <input
                v-model="tagDraft"
                class="ml-input h-7 w-[110px] py-0 text-[length:calc(12px*var(--ml-font-scale))]"
                placeholder="添加标签"
                @keydown.enter.prevent="addTag"
              />
            </div>
          </div>
        </div>
      </div>
    </section>

    <!-- 2. 模型配置 -->
    <section class="border-t border-line pt-6">
      <h3 class="mb-3 text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">模型配置</h3>
      <div class="grid gap-4 sm:grid-cols-2">
        <div class="sm:col-span-2">
          <label class="ml-label">使用模型</label>
          <select v-model="form.model_config_id" class="ml-select">
            <option value="">使用空间默认模型</option>
            <option v-for="cfg in chatConfigs" :key="cfg.id" :value="cfg.id">
              {{ cfg.provider_name }} · {{ cfg.display_name }}{{ cfg.is_default ? '（默认）' : '' }}
            </option>
          </select>
          <p class="ml-hint">对话使用「模型」分类。之后可以在「设置 → 模型」里随时更换而不影响历史会话。</p>
        </div>
        <div>
          <label class="ml-label">图像模型</label>
          <select v-model="form.image_model_config_id" class="ml-select">
            <option value="">不绑定</option>
            <option v-for="cfg in imageConfigs" :key="cfg.id" :value="cfg.id">
              {{ cfg.provider_name }} · {{ cfg.display_name }}{{ cfg.is_default ? '（默认）' : '' }}
            </option>
          </select>
        </div>
        <div>
          <label class="ml-label">视频模型</label>
          <select v-model="form.video_model_config_id" class="ml-select">
            <option value="">不绑定</option>
            <option v-for="cfg in videoConfigs" :key="cfg.id" :value="cfg.id">
              {{ cfg.provider_name }} · {{ cfg.display_name }}{{ cfg.is_default ? '（默认）' : '' }}
            </option>
          </select>
        </div>
        <div>
          <label class="ml-label">Temperature · {{ temperature.toFixed(1) }}</label>
          <input v-model.number="temperature" type="range" min="0" max="1.4" step="0.1" class="w-full accent-[var(--ml-accent)]" />
          <p class="ml-hint">越低越稳定，越高越发散。</p>
        </div>
        <div>
          <label class="ml-label">最大输出 Tokens</label>
          <div class="flex h-[34px] items-center rounded-[9px] border border-line bg-hover px-2.5 text-[length:calc(12px*var(--ml-font-scale))] text-dim">
            由模型配置决定（{{ maxTokensHint }}）
          </div>
          <p class="ml-hint">在「设置 → 模型」里调整，Bot 侧不再重复设置。</p>
        </div>
      </div>
    </section>

    <!-- 3. 角色设定 -->
    <section class="border-t border-line pt-6">
      <h3 class="mb-3 text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">角色设定（System Prompt）</h3>
      <textarea
        v-model="form.system_prompt"
        class="ml-textarea min-h-[140px]"
        placeholder="你是一位……回答时先给结论，再给依据。"
      />
      <p class="ml-hint">提示词会作为系统消息注入每次对话，建议写清身份、输出结构与约束。</p>
    </section>

    <!-- 4. 高级配置 -->
    <section class="border-t border-line pt-6">
      <h3 class="mb-3 text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">高级配置</h3>
      <div class="space-y-4">
        <div>
          <label class="ml-label">欢迎语</label>
          <input v-model="form.welcome_message" class="ml-input" placeholder="进入会话时展示的第一句话" maxlength="200" />
        </div>
        <label class="flex cursor-pointer items-start gap-2.5 rounded-xl border border-line px-3 py-2.5">
          <input v-model="form.allow_tools" type="checkbox" class="mt-1 accent-[var(--ml-accent)]" />
          <span>
            <span class="block text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">允许工具调用</span>
            <span class="block text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2">P1 能力预留：开启后 Agent 引擎可调用已启用 Skills。</span>
          </span>
        </label>
        <label class="flex cursor-pointer items-start gap-2.5 rounded-xl border border-line px-3 py-2.5">
          <input v-model="form.require_review" type="checkbox" class="mt-1 accent-[var(--ml-accent)]" />
          <span>
            <span class="block text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">生成后需人工确认</span>
            <span class="block text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2">
              每条回答标记为「待审核」并进入待审核收件箱；采纳或驳回会记录验收时间与人。
            </span>
          </span>
        </label>
      </div>
    </section>
  </div>
</template>
