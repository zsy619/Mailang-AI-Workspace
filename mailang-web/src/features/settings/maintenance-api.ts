import { http } from '@/lib/http'

/** janitor 的清洁任务统计（只统计，不做任何修改）。 */
export interface MaintenanceStats {
  orphan_runs: number
  zombie_messages: number
  expired_trash: number
  purged_messages: number
  purged_parts: number
  purged_runs: number
  expired_skill_trash: number
  purged_skills: number
}

export interface MaintenanceStatsResponse {
  stats: MaintenanceStats
  retention_days: number
}

/** 巡检报告里的一项。 */
export interface OrphanItem {
  table: string
  desc: string
  count: number
  query: string
}

export interface OrphanReport {
  items: OrphanItem[]
  total: number
  clean: boolean
}

/** 清理报告里的一项。 */
export interface CleanupItem {
  table: string
  desc: string
  count: number
}

export interface CleanupReport {
  items: CleanupItem[]
  total: number
  dry_run: boolean
}

export interface BackupResult {
  path: string
  size_bytes: number
  sha256: string
  removed: number[] | null
}

export function fetchMaintenanceStats(): Promise<MaintenanceStatsResponse> {
  return http.get<MaintenanceStatsResponse>('/maintenance/stats')
}

/** 孤儿行巡检：只读，不改任何数据。 */
export function inspectOrphans(): Promise<OrphanReport> {
  return http.get<OrphanReport>('/maintenance/orphans')
}

/**
 * 清理孤儿行。
 *
 * 不传 confirm 是试运行（只统计不删除）。
 * 真正删除需要 confirm=true —— 清理不可逆。
 */
export function cleanupOrphans(confirm: boolean): Promise<CleanupReport> {
  return http.post<CleanupReport>(`/maintenance/orphans/cleanup${confirm ? '?confirm=1' : ''}`)
}

/** 手动备份。不传 confirm 是试运行。 */
export function runBackup(confirm: boolean): Promise<{ dry_run: boolean; result: BackupResult }> {
  return http.post<{ dry_run: boolean; result: BackupResult }>(
    `/maintenance/backup${confirm ? '?confirm=1' : ''}`,
  )
}
