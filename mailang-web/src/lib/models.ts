import type { ModelCategory, ModelConfig } from '@/lib/types'

export const MODEL_CATEGORIES: { key: ModelCategory; label: string; hint: string }[] = [
  { key: 'chat', label: '模型', hint: '对话与文本生成' },
  { key: 'image', label: '图像', hint: '图片生成' },
  { key: 'video', label: '视频', hint: '视频生成' },
]

export function categoryOf(cfg: Pick<ModelConfig, 'category'> | null | undefined): ModelCategory {
  if (cfg?.category === 'image' || cfg?.category === 'video') return cfg.category
  return 'chat'
}

export function configsByCategory(configs: ModelConfig[], category: ModelCategory, enabledOnly = true): ModelConfig[] {
  return configs.filter((cfg) => categoryOf(cfg) === category && (!enabledOnly || cfg.enabled))
}

export function categoryLabel(category: ModelCategory): string {
  return MODEL_CATEGORIES.find((item) => item.key === category)?.label ?? '模型'
}
