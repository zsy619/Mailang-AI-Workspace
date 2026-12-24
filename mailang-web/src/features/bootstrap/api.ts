import { http } from '@/lib/http'
import type { BootstrapData } from '@/lib/types'

/**
 * 首屏聚合：一次拿到侧栏（Bot/联系人/最近会话）与会话所需的模型、Skill 目录。
 * 取代过去 /session + /bots + /contacts + /conversations + /model-configs 的瀑布。
 */
export function fetchBootstrap(): Promise<BootstrapData> {
  return http.get<BootstrapData>('/bootstrap')
}
