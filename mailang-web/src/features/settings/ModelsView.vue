<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  Check,
  Coins,
  Cpu,
  Image,
  KeyRound,
  Loader2,
  Pencil,
  Plug,
  Plus,
  Star,
  Trash2,
  Video,
} from 'lucide-vue-next'

import PageHeader from '@/components/layout/PageHeader.vue'
import ModalDialog from '@/components/ui/ModalDialog.vue'
import PriceDialog from './components/PriceDialog.vue'
import {
  createConfig,
  createProvider,
  deleteConfig,
  deleteProvider,
  listConfigs,
  listModels,
  listProviders,
  testConfig,
  updateConfig,
} from './api'
import type { ModelCategory, ModelConfig, ModelConfigInput, ModelInfo, Provider, ProviderInput } from '@/lib/types'
import { MODEL_CATEGORIES, categoryLabel, categoryOf, configsByCategory } from '@/lib/models'
import { formatUnitPrice, isPriced } from '@/lib/cost'
import { useAppStore } from '@/stores/app'
import { useToast } from '@/lib/toast'

const app = useAppStore()
const toast = useToast()

const configs = ref<ModelConfig[]>([])
const providers = ref<Provider[]>([])
const models = ref<ModelInfo[]>([])
const loading = ref(true)
const activeCategory = ref<ModelCategory>('chat')

const dialogOpen = ref(false)
const editing = ref<ModelConfig | null>(null)
const saving = ref(false)
const testingId = ref<string | null>(null)
const deleting = ref<ModelConfig | null>(null)
const priceTarget = ref<ModelConfig | null>(null)
const priceOpen = ref(false)
const customModel = ref(false)

const providerDialogOpen = ref(false)
const providerSaving = ref(false)
const deletingProvider = ref<Provider | null>(null)
const providerForm = ref<ProviderInput>({
  name: '',
  protocol: 'openai',
  base_url: '',
  description: '',
})

const form = ref<ModelConfigInput>({
  provider_id: '',
  model_code: '',
  display_name: '',
  category: 'chat',
  base_url: '',
  api_key: '',
  temperature: 0.7,
  max_tokens: 4096,
  is_default: false,
  enabled: true,
})

const currentProvider = computed(() => providers.value.find((p) => p.id === form.value.provider_id))
const isMock = computed(() => currentProvider.value?.protocol === 'mock')
const visibleConfigs = computed(() => configsByCategory(configs.value, activeCategory.value, false))
const categoryIcons = { chat: Cpu, image: Image, video: Video }

async function load() {
  loading.value = true
  try {
    const [cfg, prov] = await Promise.all([listConfigs(), listProviders()])
    configs.value = cfg
    providers.value = prov
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    loading.value = false
  }
}

async function loadModels(providerId: string, category?: ModelCategory) {
  models.value = []
  if (!providerId) return
  try {
    models.value = await listModels(providerId, category)
  } catch (err) {
    toast.error((err as Error).message)
  }
}

watch(
  () => [form.value.provider_id, form.value.category] as const,
  async ([providerId, category]) => {
    if (!dialogOpen.value) return
    await loadModels(providerId, category)
    if (!editing.value && !customModel.value) {
      const first = models.value[0]
      form.value.model_code = first?.model_code ?? ''
      form.value.display_name = first?.display_name ?? ''
      form.value.base_url = currentProvider.value?.base_url ?? ''
    }
  },
)

watch(
  () => form.value.model_code,
  (code) => {
    const model = models.value.find((m) => m.model_code === code)
    if (model && !editing.value) form.value.display_name = model.display_name
  },
)

function openCreate() {
  editing.value = null
  customModel.value = false
  const defaultProvider = providers.value.find((p) => p.protocol === 'mock') ?? providers.value[1] ?? providers.value[0]
  form.value = {
    provider_id: defaultProvider?.id ?? '',
    model_code: '',
    display_name: '',
    category: activeCategory.value,
    base_url: defaultProvider?.base_url ?? '',
    api_key: '',
    temperature: 0.7,
    max_tokens: 4096,
    is_default: configsByCategory(configs.value, activeCategory.value, false).length === 0,
    enabled: true,
  }
  dialogOpen.value = true
  void loadModels(form.value.provider_id, form.value.category)
}

function openEdit(cfg: ModelConfig) {
  editing.value = cfg
  customModel.value = false
  form.value = {
    provider_id: cfg.provider_id,
    model_code: cfg.model_code,
    display_name: cfg.display_name,
    category: categoryOf(cfg),
    base_url: cfg.base_url,
    api_key: '',
    temperature: cfg.temperature,
    max_tokens: cfg.max_tokens,
    is_default: cfg.is_default,
    enabled: cfg.enabled,
  }
  dialogOpen.value = true
  void loadModels(cfg.provider_id, categoryOf(cfg)).then(() => {
    customModel.value = !models.value.some((m) => m.model_code === cfg.model_code)
  })
}

async function save() {
  if (!form.value.provider_id || !form.value.model_code) {
    toast.error('请选择供应商与模型')
    return
  }
  saving.value = true
  try {
    if (editing.value) {
      await updateConfig(editing.value.id, form.value)
      toast.success('配置已更新')
    } else {
      await createConfig(form.value)
      toast.success('配置已添加')
    }
    dialogOpen.value = false
    await load()
    app.bump()
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    saving.value = false
  }
}

async function runTest(cfg: ModelConfig) {
  testingId.value = cfg.id
  try {
    const res = await testConfig(cfg.id)
    if (res.ok) toast.success(`${res.message}（${res.latency_ms} ms）`)
    else toast.error(res.message || '连接失败')
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    testingId.value = null
  }
}

async function setDefault(cfg: ModelConfig) {
  try {
    await updateConfig(cfg.id, {
      provider_id: cfg.provider_id,
      model_code: cfg.model_code,
      category: categoryOf(cfg),
      is_default: true,
    })
    toast.success(`已设为默认${categoryLabel(categoryOf(cfg))}`)
    await load()
    app.bump()
  } catch (err) {
    toast.error((err as Error).message)
  }
}

async function remove() {
  if (!deleting.value) return
  try {
    await deleteConfig(deleting.value.id)
    toast.success('配置已删除')
    deleting.value = null
    await load()
    app.bump()
  } catch (err) {
    toast.error((err as Error).message)
  }
}

function openProviderCreate() {
  providerForm.value = { name: '', protocol: 'openai', base_url: '', description: '' }
  providerDialogOpen.value = true
}

async function saveProvider() {
  if (!providerForm.value.name.trim()) {
    toast.error('请填写供应商名称')
    return
  }
  providerSaving.value = true
  try {
    await createProvider(providerForm.value)
    toast.success('供应商已添加')
    providerDialogOpen.value = false
    await load()
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    providerSaving.value = false
  }
}

async function removeProvider() {
  if (!deletingProvider.value) return
  try {
    await deleteProvider(deletingProvider.value.id)
    toast.success('供应商已删除')
    deletingProvider.value = null
    await load()
  } catch (err) {
    toast.error((err as Error).message)
  }
}

function openPrice(cfg: ModelConfig) {
  priceTarget.value = cfg
  priceOpen.value = true
}

onMounted(() => void load())
watch(() => app.revision, () => void load())
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <PageHeader title="模型设置" description="管理供应商、多模型与分类（模型 / 图像 / 视频），API Key 密文存储">
      <template #actions>
        <button type="button" class="ml-btn" @click="openProviderCreate">
          <Plus :size="14" />
          新增供应商
        </button>
        <button type="button" class="ml-btn ml-btn-primary" @click="openCreate">
          <Plus :size="14" />
          新增模型配置
        </button>
      </template>
    </PageHeader>

    <div class="min-h-0 flex-1 overflow-y-auto">
      <div class="mx-auto w-full max-w-[960px] px-8 py-7 pb-16">
        <section class="mb-6">
          <div class="mb-3 flex items-center justify-between">
            <h2 class="text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">供应商</h2>
          </div>
          <div class="grid gap-2.5 sm:grid-cols-2">
            <article v-for="item in providers" :key="item.id" class="ml-card flex items-start gap-3 p-3.5">
              <span class="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-hover text-dim">
                <Plug :size="15" />
              </span>
              <div class="min-w-0 flex-1">
                <div class="flex flex-wrap items-center gap-1.5">
                  <h3 class="truncate text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">{{ item.name }}</h3>
                  <span class="ml-chip">{{ item.protocol }}</span>
                  <span v-if="item.builtin" class="ml-chip">内置</span>
                </div>
                <p class="mt-1 truncate text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2">
                  {{ item.base_url || item.description || '未设置 Base URL' }}
                </p>
              </div>
              <button
                v-if="!item.builtin"
                type="button"
                class="ml-btn ml-btn-sm ml-btn-danger"
                title="删除供应商"
                @click="deletingProvider = item"
              >
                <Trash2 :size="13" />
              </button>
            </article>
          </div>
        </section>

        <div class="mb-4 flex flex-wrap gap-2">
          <button
            v-for="item in MODEL_CATEGORIES"
            :key="item.key"
            type="button"
            class="rounded-xl border px-3 py-2 text-left transition"
            :class="activeCategory === item.key ? 'border-accent bg-accent-soft' : 'border-line hover:bg-hover'"
            @click="activeCategory = item.key"
          >
            <div class="text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">{{ item.label }}</div>
            <div class="text-[length:calc(11px*var(--ml-font-scale))] text-dim2">{{ item.hint }}</div>
          </button>
        </div>

        <div v-if="loading && !configs.length" class="space-y-2">
          <div v-for="i in 3" :key="i" class="ml-skeleton h-[92px]" />
        </div>

        <div v-else-if="!visibleConfigs.length" class="rounded-xl border border-dashed border-line px-4 py-8 text-center text-[length:calc(12.5px*var(--ml-font-scale))] text-dim2">
          还没有{{ categoryLabel(activeCategory) }}配置，点击右上角新增。
        </div>

        <div v-else class="space-y-3">
          <article
            v-for="cfg in visibleConfigs"
            :key="cfg.id"
            class="ml-card flex flex-col gap-3 p-4 sm:flex-row sm:items-center"
          >
            <span class="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-accent-soft text-accent">
              <component :is="categoryIcons[categoryOf(cfg)]" :size="17" />
            </span>

            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-1.5">
                <h3 class="truncate text-[length:calc(13.5px*var(--ml-font-scale))] font-semibold text-ink">{{ cfg.display_name }}</h3>
                <span v-if="cfg.is_default" class="ml-chip ml-chip-accent">
                  <Star :size="10" class="fill-current" /> 默认
                </span>
                <span v-if="!cfg.enabled" class="ml-chip">已禁用</span>
                <span class="ml-chip">{{ categoryLabel(categoryOf(cfg)) }}</span>
                <span class="ml-chip">{{ cfg.provider_name }}</span>
                <span class="ml-chip">{{ cfg.protocol }}</span>
              </div>
              <div class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2">
                <span class="font-mono">{{ cfg.model_code }}</span>
                <span v-if="cfg.capabilities.vision" class="ml-chip">Vision</span>
                <span v-if="cfg.capabilities.tool_calling" class="ml-chip">Tools</span>
                <span v-if="cfg.capabilities.reasoning" class="ml-chip">Reasoning</span>
                <span class="inline-flex items-center gap-1">
                  <KeyRound :size="11" />
                  {{ cfg.api_key_set ? cfg.api_key_hint : '未配置 API Key' }}
                </span>
                <span v-if="categoryOf(cfg) === 'chat'">Temp {{ cfg.temperature }}</span>
                <button
                  v-if="categoryOf(cfg) === 'chat'"
                  type="button"
                  class="inline-flex items-center gap-1 rounded px-1 -mx-1 transition hover:bg-hover hover:text-ink"
                  :title="isPriced(cfg.price_input, cfg.price_output)
                    ? '参考单价（元 / 百万 token），点击修改'
                    : '未配置单价，点击填写'"
                  @click="openPrice(cfg)"
                >
                  <Coins :size="11" />
                  <template v-if="isPriced(cfg.price_input, cfg.price_output)">
                    入 {{ formatUnitPrice(cfg.price_input) }} · 出 {{ formatUnitPrice(cfg.price_output) }} /M
                  </template>
                  <template v-else>未定价</template>
                </button>
              </div>
            </div>

            <div class="flex shrink-0 items-center gap-1.5">
              <button
                type="button"
                class="ml-btn ml-btn-sm"
                :disabled="testingId === cfg.id"
                @click="runTest(cfg)"
              >
                <Loader2 v-if="testingId === cfg.id" :size="13" class="animate-spin" />
                <Plug v-else :size="13" />
                测试连接
              </button>
              <button
                v-if="!cfg.is_default"
                type="button"
                class="ml-btn ml-btn-sm text-dim"
                title="设为默认"
                @click="setDefault(cfg)"
              >
                <Check :size="13" />
              </button>
              <button type="button" class="ml-btn ml-btn-sm text-dim" title="编辑" @click="openEdit(cfg)">
                <Pencil :size="13" />
              </button>
              <button type="button" class="ml-btn ml-btn-sm ml-btn-danger" title="删除" @click="deleting = cfg">
                <Trash2 :size="13" />
              </button>
            </div>
          </article>
        </div>

        <section class="mt-8 rounded-xl border border-line bg-sidebar p-4">
          <h3 class="text-[length:calc(12.5px*var(--ml-font-scale))] font-semibold text-ink">如何接入真实模型</h3>
          <ol class="mt-2 space-y-1 pl-4 text-[length:calc(12px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">
            <li>先添加供应商，再为该供应商配置多个模型，并选择分类：模型、图像或视频。</li>
            <li>DeepSeek：供应商选「DeepSeek」，模型 <code class="rounded bg-hover px-1">deepseek-chat</code>，填入 API Key。</li>
            <li>OpenAI：供应商选「OpenAI 兼容」，对话用 <code class="rounded bg-hover px-1">gpt-4o-mini</code>，图像可用 <code class="rounded bg-hover px-1">dall-e-3</code>。</li>
            <li>自建 / Ollama / vLLM：新增 OpenAI 兼容供应商，把 Base URL 改成你的地址即可。</li>
          </ol>
        </section>
      </div>
    </div>

    <ModalDialog
      v-model="dialogOpen"
      :title="editing ? '编辑模型配置' : '新增模型配置'"
      description="同一供应商可配置多个模型；分类决定它能被 Bot 和对话用在哪里"
      :width="600"
    >
      <div class="space-y-4">
        <div class="grid gap-4 sm:grid-cols-2">
          <div>
            <label class="ml-label">分类</label>
            <select v-model="form.category" class="ml-select">
              <option v-for="item in MODEL_CATEGORIES" :key="item.key" :value="item.key">{{ item.label }}</option>
            </select>
          </div>
          <div>
            <label class="ml-label">供应商</label>
            <select v-model="form.provider_id" class="ml-select" :disabled="!!editing">
              <option v-for="p in providers" :key="p.id" :value="p.id">{{ p.name }}</option>
            </select>
          </div>
          <div class="sm:col-span-2">
            <label class="ml-label">模型</label>
            <select v-if="!customModel" v-model="form.model_code" class="ml-select">
              <option v-for="m in models" :key="m.id" :value="m.model_code">
                {{ m.display_name }}（{{ m.model_code }}）
              </option>
              <option v-if="!models.length" :value="form.model_code || ''">请选择模型</option>
            </select>
            <input
              v-else
              v-model="form.model_code"
              class="ml-input font-mono"
              placeholder="例如：qwen-plus 或自定义模型代码"
            />
            <button
              type="button"
              class="mt-1.5 text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2 transition hover:text-ink"
              @click="customModel = !customModel"
            >
              {{ customModel ? '改回目录选择' : '目录里没有？手动填写模型代码' }}
            </button>
          </div>
          <div class="sm:col-span-2">
            <label class="ml-label">显示名称</label>
            <input v-model="form.display_name" class="ml-input" placeholder="在界面上展示的模型名称" />
          </div>
          <div class="sm:col-span-2">
            <label class="ml-label">API Base URL</label>
            <input v-model="form.base_url" class="ml-input font-mono text-[length:calc(12px*var(--ml-font-scale))]" placeholder="https://api.deepseek.com/v1" />
            <p class="ml-hint">留空则使用供应商默认地址。</p>
          </div>
          <div class="sm:col-span-2">
            <label class="ml-label">API Key {{ isMock ? '（演示模型无需 Key）' : '' }}</label>
            <input
              v-model="form.api_key"
              type="password"
              class="ml-input font-mono text-[length:calc(12px*var(--ml-font-scale))]"
              :placeholder="editing?.api_key_set ? `已保存 ${editing.api_key_hint}，留空则不修改` : 'sk-...'"
              :disabled="isMock"
              autocomplete="off"
            />
            <p class="ml-hint">使用 AES-GCM 加密后存储，接口只返回掩码。</p>
          </div>
          <div v-if="form.category === 'chat'">
            <label class="ml-label">Temperature</label>
            <input v-model.number="form.temperature" type="number" min="0" max="2" step="0.1" class="ml-input" />
          </div>
          <div v-if="form.category === 'chat'">
            <label class="ml-label">最大输出 Tokens</label>
            <input v-model.number="form.max_tokens" type="number" min="256" max="32000" step="256" class="ml-input" />
          </div>
        </div>

        <div class="flex flex-wrap gap-4 border-t border-line pt-3">
          <label class="flex cursor-pointer items-center gap-2 text-[length:calc(12.5px*var(--ml-font-scale))] text-ink">
            <input v-model="form.is_default" type="checkbox" class="accent-[var(--ml-accent)]" />
            设为该分类默认
          </label>
          <label class="flex cursor-pointer items-center gap-2 text-[length:calc(12.5px*var(--ml-font-scale))] text-ink">
            <input v-model="form.enabled" type="checkbox" class="accent-[var(--ml-accent)]" />
            启用
          </label>
        </div>
      </div>

      <template #footer>
        <button type="button" class="ml-btn" @click="dialogOpen = false">取消</button>
        <button type="button" class="ml-btn ml-btn-primary" :disabled="saving" @click="save">
          <Loader2 v-if="saving" :size="14" class="animate-spin" />
          保存
        </button>
      </template>
    </ModalDialog>

    <ModalDialog v-model="providerDialogOpen" title="新增供应商" description="自定义供应商可接入任意兼容协议的服务" :width="520">
      <div class="space-y-4">
        <div>
          <label class="ml-label">名称</label>
          <input v-model="providerForm.name" class="ml-input" placeholder="例如：Moonshot" />
        </div>
        <div>
          <label class="ml-label">协议</label>
          <select v-model="providerForm.protocol" class="ml-select">
            <option value="openai">OpenAI 兼容</option>
            <option value="anthropic">Anthropic</option>
            <option value="gemini">Gemini</option>
          </select>
        </div>
        <div>
          <label class="ml-label">API Base URL</label>
          <input v-model="providerForm.base_url" class="ml-input font-mono" placeholder="https://api.moonshot.cn/v1" />
        </div>
        <div>
          <label class="ml-label">说明</label>
          <input v-model="providerForm.description" class="ml-input" placeholder="可选" />
        </div>
      </div>
      <template #footer>
        <button type="button" class="ml-btn" @click="providerDialogOpen = false">取消</button>
        <button type="button" class="ml-btn ml-btn-primary" :disabled="providerSaving" @click="saveProvider">
          <Loader2 v-if="providerSaving" :size="14" class="animate-spin" />
          保存
        </button>
      </template>
    </ModalDialog>

    <Teleport to="body">
      <div v-if="deleting" class="fixed inset-0 z-50 flex items-center justify-center p-4">
        <div class="fixed inset-0 bg-black/30 backdrop-blur-[2px]" @click="deleting = null" />
        <div class="relative z-10 w-full max-w-[400px] rounded-2xl border border-line bg-surface p-5 shadow-[var(--ml-shadow-lift)]">
          <h3 class="text-[length:calc(15px*var(--ml-font-scale))] font-semibold text-ink">删除模型配置？</h3>
          <p class="mt-1.5 text-[length:calc(12.5px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">
            「{{ deleting.display_name }}」的凭证与参数将被删除。使用该配置的 Bot 和对话需要重新指定模型。
          </p>
          <div class="mt-5 flex justify-end gap-2">
            <button type="button" class="ml-btn" @click="deleting = null">取消</button>
            <button type="button" class="ml-btn ml-btn-danger" @click="remove">删除</button>
          </div>
        </div>
      </div>
      <div v-if="deletingProvider" class="fixed inset-0 z-50 flex items-center justify-center p-4">
        <div class="fixed inset-0 bg-black/30 backdrop-blur-[2px]" @click="deletingProvider = null" />
        <div class="relative z-10 w-full max-w-[400px] rounded-2xl border border-line bg-surface p-5 shadow-[var(--ml-shadow-lift)]">
          <h3 class="text-[length:calc(15px*var(--ml-font-scale))] font-semibold text-ink">删除供应商？</h3>
          <p class="mt-1.5 text-[length:calc(12.5px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">
            「{{ deletingProvider.name }}」将被删除。若仍有模型配置，需要先删掉那些配置。
          </p>
          <div class="mt-5 flex justify-end gap-2">
            <button type="button" class="ml-btn" @click="deletingProvider = null">取消</button>
            <button type="button" class="ml-btn ml-btn-danger" @click="removeProvider">删除</button>
          </div>
        </div>
      </div>
    </Teleport>
  </div>

    <PriceDialog v-model="priceOpen" :config="priceTarget" @updated="load" />
</template>
