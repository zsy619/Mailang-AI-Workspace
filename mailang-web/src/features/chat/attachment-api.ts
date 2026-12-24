import { http, requestBlob } from '@/lib/http'

/** 一张已上传的图片附件。 */
export interface Attachment {
  id: string
  filename: string
  mime: string
  size_bytes: number
  width: number
  height: number
  /** 服务端是否缩放过（长边超 1568px 或体积超 1MB） */
  resized: boolean
  /** 上传时的原始尺寸（未缩放时与 width/height 相同） */
  original_width: number
  original_height: number
  /** 可直接用于 <img src> 的地址 */
  url: string
  sha256: string
  created_at: string
}

/** 单张图片的上限，与后端一致。 */
export const MAX_IMAGE_BYTES = 5 * 1024 * 1024

/** 单条消息的图片数量上限，与后端一致。 */
export const MAX_ATTACHMENTS = 4

/** 后端接受的图片类型，与后端白名单一致。 */
export const ACCEPTED_IMAGE_TYPES = ['image/png', 'image/jpeg', 'image/gif', 'image/webp']

/**
 * 上传一张图片。
 *
 * 前端先按大小与类型挡一次，避免用户传了 20MB 才发现失败——
 * 但那只是体验优化，真正的校验在后端（嗅探字节）。
 */
export function uploadImage(file: File): Promise<Attachment> {
  const form = new FormData()
  form.append('file', file)
  return http.postForm<Attachment>('/attachments', form)
}

/**
 * 取回附件内容（Blob）。
 *
 * `<img src>` 带不了 Authorization 头，所以不能直接用它指向接口。
 * 正确做法：带 token fetch → createObjectURL → 用完 revoke。
 */
export function fetchAttachmentBlob(id: string): Promise<Blob> {
  return requestBlob(`/attachments/${id}`)
}
