import { http, qs } from '@/lib/http'
import type { ModelConfig, ModelConfigInput, ModelInfo, Provider } from '@/lib/types'

export function listProviders(): Promise<Provider[]> {
  return http.get<Provider[]>('/providers')
}

export function listModels(providerId?: string): Promise<ModelInfo[]> {
  return http.get<ModelInfo[]>(`/models${qs({ provider_id: providerId })}`)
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
