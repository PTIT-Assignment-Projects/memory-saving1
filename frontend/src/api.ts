import type { Asset, CreateMemoryPayload, DayResponse, Memory, PresignResponse, User } from './types'

const API_BASE = (import.meta.env.VITE_API_BASE_URL ?? '').replace(/\/$/, '')

export class ApiError extends Error {
  status: number
  code: string

  constructor(status: number, code: string, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}

async function parseError(res: Response): Promise<ApiError> {
  let code = 'http_error'
  let message = `HTTP ${res.status}`
  try {
    const data = (await res.json()) as { error?: { code?: string; message?: string } }
    if (data?.error?.code) code = data.error.code
    if (data?.error?.message) message = data.error.message
  } catch {
    // body không phải JSON
  }
  return new ApiError(res.status, code, message)
}

async function apiFetch<T>(path: string, init?: RequestInit): Promise<T> {
  let res: Response
  try {
    res = await fetch(`${API_BASE}${path}`, {
      credentials: 'include',
      ...init,
      headers: {
        ...(init?.body ? { 'Content-Type': 'application/json' } : {}),
        ...(init?.headers ?? {}),
      },
    })
  } catch {
    throw new ApiError(0, 'network_error', 'Không kết nối được máy chủ. Kiểm tra mạng rồi thử lại.')
  }
  if (!res.ok) throw await parseError(res)
  if (res.status === 204) return undefined as T
  return (await res.json()) as T
}

export async function getMe(): Promise<User> {
  const data = await apiFetch<{ user: User }>('/api/v1/auth/me')
  return data.user
}

export async function login(email: string, password: string): Promise<User> {
  const data = await apiFetch<{ user: User; token: string }>('/api/v1/auth/login', {
    method: 'POST',
    body: JSON.stringify({ email, password }),
  })
  return data.user
}

export async function logout(): Promise<void> {
  await apiFetch<void>('/api/v1/auth/logout', { method: 'POST' })
}

export async function listDay(date: string): Promise<DayResponse> {
  return apiFetch<DayResponse>(`/api/v1/memories?date=${encodeURIComponent(date)}`)
}

export async function createMemory(payload: CreateMemoryPayload): Promise<Memory> {
  const data = await apiFetch<{ memory: Memory }>('/api/v1/memories', {
    method: 'POST',
    body: JSON.stringify(payload),
  })
  return data.memory
}

export async function presignAsset(input: {
  sha256: string
  filename: string
  content_type: string
  size_bytes: number
}): Promise<PresignResponse> {
  return apiFetch<PresignResponse>('/api/v1/assets/presign', {
    method: 'POST',
    body: JSON.stringify(input),
  })
}

export async function completeAsset(assetId: string, sizeBytes: number): Promise<Asset> {
  const data = await apiFetch<{ asset: Asset }>(`/api/v1/assets/${encodeURIComponent(assetId)}/complete`, {
    method: 'POST',
    body: JSON.stringify({ size_bytes: sizeBytes }),
  })
  return data.asset
}

export function apiBaseUrl(): string {
  return API_BASE
}
