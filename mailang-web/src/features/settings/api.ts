import { http, qs } from '@/lib/http'
import type { ModelCategory, ModelConfig, ModelConfigInput, ModelInfo, Provider, ProviderInput } from '@/lib/types'

export function listProviders(): Promise<Provider[]> {
  return http.get<Provider[]>('/providers')
}

export function createProvider(input: ProviderInput): Promise<Provider> {
  return http.post<Provider>('/providers', input)
}

export function updateProvider(id: string, input: ProviderInput): Promise<Provider> {
  return http.put<Provider>(`/providers/${id}`, input)
}

export function deleteProvider(id: string): Promise<{ deleted: boolean }> {
  return http.del<{ deleted: boolean }>(`/providers/${id}`)
}

export function listModels(providerId?: string, category?: ModelCategory): Promise<ModelInfo[]> {
  return http.get<ModelInfo[]>(`/models${qs({ provider_id: providerId, category })}`)
}

export function listConfigs(): Promise<ModelConfig[]> {
  return http.get<ModelConfig[]>('/model-configs')
}

export function createConfig(input: ModelConfigInput): Promise<ModelConfig> {
  return http.post<ModelConfig>('/model-configs', input)
}

export function updateConfig(id: string, input: ModelConfigInput): Promise<ModelConfig> {
  return http.put<ModelConfig>(`/model-configs/${id}`, input)
}

export function deleteConfig(id: string): Promise<{ deleted: boolean }> {
  return http.del<{ deleted: boolean }>(`/model-configs/${id}`)
}

export function testConfig(id: string): Promise<{ ok: boolean; latency_ms: number; message: string }> {
  return http.post<{ ok: boolean; latency_ms: number; message: string }>(`/model-configs/${id}/test`)
}

/** 修改模型参考单价（元 / 百万 token）。价格挂在模型上，影响所有共用该模型的配置。 */
export function updateModelPrice(
  modelId: string,
  input: { price_input?: number; price_output?: number },
): Promise<ModelInfo> {
  return http.patch<ModelInfo>(`/models/${modelId}`, input)
}
