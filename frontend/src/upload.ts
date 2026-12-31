import { completeAsset, presignAsset } from './api'

export const MAX_UPLOAD_BYTES = 25 * 1024 * 1024
export const ALLOWED_MIME = ['image/jpeg', 'image/png', 'image/webp'] as const

export type UploadStep = 'hashing' | 'presigning' | 'uploading' | 'completing'

export interface UploadProgress {
  step: UploadStep
  percent: number
}

function toHex(buffer: ArrayBuffer): string {
  return Array.from(new Uint8Array(buffer))
    .map((b) => b.toString(16).padStart(2, '0'))
    .join('')
}

export async function sha256Hex(file: File): Promise<string> {
  if (!window.crypto?.subtle) {
    throw new Error('Trình duyệt cần HTTPS (hoặc localhost) để tính SHA-256. Hãy mở trang qua HTTPS.')
  }
  const buffer = await file.arrayBuffer()
  const digest = await window.crypto.subtle.digest('SHA-256', buffer)
  return toHex(digest)
}

export function validateFile(file: File): string | null {
  if (!ALLOWED_MIME.includes(file.type as (typeof ALLOWED_MIME)[number])) {
    return 'Chỉ hỗ trợ ảnh JPEG, PNG hoặc WebP.'
  }
  if (file.size <= 0) return 'Tệp rỗng.'
  if (file.size > MAX_UPLOAD_BYTES) return 'Ảnh vượt quá 25 MB.'
  return null
}

function putWithProgress(
  url: string,
  file: File,
  headers: Record<string, string>,
  onProgress: (percent: number) => void,
): Promise<void> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('PUT', url, true)
    xhr.timeout = 120_000
    Object.entries(headers).forEach(([key, value]) => {
      if (value) xhr.setRequestHeader(key, value)
    })
    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable) {
        onProgress(Math.min(99, Math.round((event.loaded / event.total) * 100)))
      }
    }
    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) {
        onProgress(100)
        resolve()
      } else {
        reject(new Error(`Tải ảnh lên storage thất bại (HTTP ${xhr.status}).`))
      }
    }
    xhr.onerror = () => reject(new Error('Không kết nối được storage. Kiểm tra CORS bucket hoặc mạng.'))
    xhr.ontimeout = () => reject(new Error('Tải ảnh quá lâu. Thử lại với ảnh nhỏ hơn.'))
    xhr.send(file)
  })
}

export async function uploadFile(file: File, onProgress: (progress: UploadProgress) => void): Promise<string> {
  const invalid = validateFile(file)
  if (invalid) throw new Error(invalid)

  onProgress({ step: 'hashing', percent: 0 })
  const sha256 = await sha256Hex(file)

  onProgress({ step: 'presigning', percent: 0 })
  const presign = await presignAsset({
    sha256,
    filename: file.name,
    content_type: file.type,
    size_bytes: file.size,
  })

  if (!presign.upload_required) {
    return presign.asset_id
  }
  if (!presign.upload_url) {
    throw new Error('Máy chủ không trả về URL tải ảnh lên.')
  }

  onProgress({ step: 'uploading', percent: 0 })
  const headers: Record<string, string> = { 'Content-Type': file.type, ...(presign.headers ?? {}) }
  await putWithProgress(presign.upload_url, file, headers, (percent) => {
    onProgress({ step: 'uploading', percent })
  })

  onProgress({ step: 'completing', percent: 100 })
  await completeAsset(presign.asset_id, file.size)
  return presign.asset_id
}
