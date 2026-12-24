<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Coins, Loader2 } from 'lucide-vue-next'

import ModalDialog from '@/components/ui/ModalDialog.vue'
import { updateModelPrice } from '../api'
import type { ModelConfig } from '@/lib/types'
import { formatCostCompact, formatUnitPrice, isPriced } from '@/lib/cost'
import { useToast } from '@/lib/toast'

const props = defineProps<{
  modelValue: boolean
  config: ModelConfig | null
}>()

const emit = defineEmits<{ 'update:modelValue': [value: boolean]; updated: [] }>()

const toast = useToast()

const inputPrice = ref<number | string>(0)
const outputPrice = ref<number | string>(0)
const saving = ref(false)

const canEdit = computed(() => Boolean(props.config?.model_id))
const priced = computed(() => isPriced(props.config?.price_input, props.config?.price_output))

/** 用 1000 次典型调用估算，让「每百万 token 多少钱」变成可感知的数字 */
const sample = computed(() => {
  const input = Number(inputPrice.value) || 0
  const output = Number(outputPrice.value) || 0
  // 假设一次对话 1500 输入 / 500 输出 token
  const micros = 1500 * input + 500 * output
  return formatCostCompact(micros)
})

watch(
  () => [props.modelValue, props.config?.id],
  () => {
    if (!props.modelValue || !props.config) return
    inputPrice.value = props.config.price_input ?? 0
    outputPrice.value = props.config.price_output ?? 0
  },
  { immediate: true },
)

async function save() {
  if (!props.config?.model_id) {
    toast.error('该配置没有关联模型记录，无法改价')
    return
  }
  const input = Number(inputPrice.value)
  const output = Number(outputPrice.value)
  if (!Number.isFinite(input) || !Number.isFinite(output)) {
    toast.error('请填写有效数字')
    return
  }
  if (input < 0 || output < 0) {
    toast.error('单价不能为负数')
    return
  }

  saving.value = true
  try {
    await updateModelPrice(props.config.model_id, {
      price_input: input,
      price_output: output,
    })
    toast.success('单价已更新')
    emit('updated')
    emit('update:modelValue', false)
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <ModalDialog
    :model-value="modelValue"
    title="修改参考单价"
    description="用于估算成本，不参与实际计费"
    :width="520"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <div v-if="!canEdit" class="rounded-xl border border-dashed border-line px-4 py-6 text-center">
      <p class="text-[12.5px] text-dim">该配置没有关联的模型记录，无法改价。</p>
      <p class="mt-1 text-[11.5px] text-dim2">
        价格挂在模型上；这条配置是早期创建的，缺少 model_id。重新创建一次配置即可正常改价。
      </p>
    </div>

    <div v-else class="space-y-4">
      <div class="rounded-xl border border-line bg-sidebar px-3.5 py-2.5">
        <div class="flex items-center gap-2">
          <Coins :size="14" class="text-accent" />
          <span class="text-[12.5px] font-medium text-ink">{{ config?.display_name }}</span>
          <span class="ml-chip">{{ config?.model_code }}</span>
        </div>
        <p class="mt-1 text-[11px] text-dim2">
          当前：{{ priced ? `入 ${formatUnitPrice(config?.price_input)} · 出 ${formatUnitPrice(config?.price_output)} /M` : '未定价' }}
        </p>
      </div>

      <div class="grid gap-3 sm:grid-cols-2">
        <div>
          <label class="ml-label">输入单价（元 / 百万 token）</label>
          <input v-model="inputPrice" type="number" min="0" step="0.1" class="ml-input tabular-nums" />
        </div>
        <div>
          <label class="ml-label">输出单价（元 / 百万 token）</label>
          <input v-model="outputPrice" type="number" min="0" step="0.1" class="ml-input tabular-nums" />
        </div>
      </div>

      <div class="rounded-xl border border-line px-3.5 py-2.5">
        <p class="text-[11.5px] text-dim">
          按一次对话约 <span class="tabular-nums text-ink">1500 输入 / 500 输出</span> token 估算，单次成本约
          <span class="ml-0.5 font-medium tabular-nums text-ink">{{ sample }}</span>
        </p>
      </div>

      <p class="rounded-lg bg-hover px-3 py-2 text-[11px] leading-relaxed text-dim">
        价格存在「模型」上而不是「配置」上：修改后，所有共用
        <span class="font-medium text-ink">{{ config?.model_code }}</span>
        的配置都会用新单价。历史消息的成本是写入时的快照，不会回溯改变。
      </p>
    </div>

    <template #footer>
      <button type="button" class="ml-btn" @click="emit('update:modelValue', false)">取消</button>
      <button v-if="canEdit" type="button" class="ml-btn ml-btn-primary" :disabled="saving" @click="save">
        <Loader2 v-if="saving" :size="14" class="animate-spin" />
        保存单价
      </button>
    </template>
  </ModalDialog>
</template>
