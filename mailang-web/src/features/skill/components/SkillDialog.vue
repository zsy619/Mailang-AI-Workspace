<script setup lang="ts">
import { computed, reactive, watch } from 'vue'
import { Loader2 } from 'lucide-vue-next'

import ModalDialog from '@/components/ui/ModalDialog.vue'
import type { Skill, SkillInput } from '@/lib/types'
import type { ToolInfo } from '../api'

const props = defineProps<{
  modelValue: boolean
  /** 为 null 表示新建 */
  skill: Skill | null
  tools: ToolInfo[]
  saving?: boolean
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  submit: [input: SkillInput]
}>()

const form = reactive<SkillInput>({
  name: '',
  description: '',
  icon: '',
  category: '',
  kind: 'prompt',
  instruction: '',
  tool_name: '',
  enabled: true,
})

const errors = reactive<Record<string, string>>({ name: '', kind: '' })

watch(
  () => [props.modelValue, props.skill] as const,
  ([open, skill]) => {
    if (!open) return
    errors.name = ''
    errors.kind = ''
    if (skill) {
      form.name = skill.name
      form.description = skill.description
      form.icon = skill.icon
      form.category = skill.category
      form.kind = skill.kind
      form.instruction = skill.instruction
      form.tool_name = skill.tool_name
      form.enabled = skill.enabled
    } else {
      form.name = ''
      form.description = ''
      form.icon = ''
      form.category = ''
      form.kind = 'prompt'
      form.instruction = ''
      form.tool_name = props.tools[0]?.name ?? ''
      form.enabled = true
    }
  },
  { immediate: true },
)

const isPrompt = computed(() => form.kind === 'prompt')

const categories = ['研发', '产品', '写作', '运营', '其他']

function submit() {
  errors.name = ''
  errors.kind = ''
  if (!form.name.trim()) {
    errors.name = '名称不能为空'
    return
  }
  if (form.kind === 'prompt' && !form.instruction?.trim()) {
    errors.kind = '指令型 Skill 必须填写指令内容'
    return
  }
  if (form.kind === 'tool' && !form.tool_name) {
    errors.kind = '工具型 Skill 必须选择一个工具'
    return
  }
  emit('submit', {
    name: form.name.trim(),
    description: form.description?.trim() ?? '',
    icon: form.icon?.trim() ?? '',
    category: form.category?.trim() ?? '',
    kind: form.kind,
    instruction: form.kind === 'prompt' ? (form.instruction ?? '') : '',
    tool_name: form.kind === 'tool' ? form.tool_name : '',
    enabled: form.enabled ?? true,
  })
}
</script>

<template>
  <ModalDialog
    :model-value="modelValue"
    :title="skill ? '编辑 Skill' : '新建 Skill'"
    :description="
      form.kind === 'prompt'
        ? '指令型 Skill：内容会在 Bot 对话时注入系统提示词。'
        : '工具型 Skill：绑定后 Bot 可以调用这个只读工具。'
    "
    :width="600"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <form class="space-y-4" @submit.prevent="submit">
      <div class="grid gap-4 sm:grid-cols-[1fr_150px]">
        <div>
          <label class="ml-label">名称 <span class="text-red-500">*</span></label>
          <input v-model="form.name" class="ml-input" maxlength="64" placeholder="例如：竞品调研" />
          <p v-if="errors.name" class="ml-hint text-red-500">{{ errors.name }}</p>
        </div>
        <div>
          <label class="ml-label">图标</label>
          <input v-model="form.icon" class="ml-input" maxlength="32" placeholder="code / search" />
        </div>
      </div>

      <div>
        <label class="ml-label">简介</label>
        <input v-model="form.description" class="ml-input" maxlength="120" placeholder="一句话说明这个 Skill 做什么" />
      </div>

      <div class="grid gap-4 sm:grid-cols-2">
        <div>
          <label class="ml-label">类型</label>
          <select v-model="form.kind" class="ml-select">
            <option value="prompt">指令型（注入提示词）</option>
            <option value="tool">工具型（暴露只读工具）</option>
          </select>
        </div>
        <div>
          <label class="ml-label">分类</label>
          <select v-model="form.category" class="ml-select">
            <option value="">未分类</option>
            <option v-for="c in categories" :key="c" :value="c">{{ c }}</option>
          </select>
        </div>
      </div>

      <div v-if="isPrompt">
        <label class="ml-label">指令内容 <span class="text-red-500">*</span></label>
        <textarea
          v-model="form.instruction"
          class="ml-textarea min-h-[130px]"
          placeholder="写清楚执行步骤、输出结构与约束。例如：先给结论，再列三条依据，每条附证据。"
        />
      </div>

      <div v-else>
        <label class="ml-label">可用工具 <span class="text-red-500">*</span></label>
        <select v-model="form.tool_name" class="ml-select">
          <option value="" disabled>请选择工具</option>
          <option v-for="t in tools" :key="t.name" :value="t.name">{{ t.name }}</option>
        </select>
        <p class="ml-hint">工具全部是只读查询（不会写文件、不会执行命令）。</p>
      </div>

      <p v-if="errors.kind" class="text-[length:calc(12px*var(--ml-font-scale))] text-red-500">{{ errors.kind }}</p>

      <label class="flex cursor-pointer items-start gap-2.5 rounded-xl border border-line px-3 py-2.5">
        <input v-model="form.enabled" type="checkbox" class="mt-1 accent-[var(--ml-accent)]" />
        <span>
          <span class="block text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">启用</span>
          <span class="block text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2">
            停用后不会出现在 Bot 的可选列表里，已有的绑定也不会生效。
          </span>
        </span>
      </label>

      <footer class="flex items-center justify-end gap-2 pt-1">
        <button type="button" class="ml-btn" @click="emit('update:modelValue', false)">取消</button>
        <button type="submit" class="ml-btn ml-btn-primary" :disabled="saving">
          <Loader2 v-if="saving" :size="14" class="animate-spin" />
          {{ skill ? '保存' : '创建' }}
        </button>
      </footer>
    </form>
  </ModalDialog>
</template>
