export interface User {
  id: string
  email: string
  display_name: string
}

export interface Location {
  provider: string
  bucket: string
  object_key: string
  variant: string
  size_bytes: number
}

export interface Asset {
  id: string
  sha256: string
  mime: string
  ext?: string
  size_bytes: number
  original_filename?: string
  status: string
  taken_at: string | null
  camera?: string | null
  gps_lat?: number | null
  gps_lon?: number | null
  width?: number | null
  height?: number | null
  verification_error?: string | null
  verified_at?: string | null
  created_at: string
  updated_at: string
  locations?: Location[]
  url?: string
  thumb_url?: string
}

export interface Place {
  id: string
  name: string
}

export interface Person {
  id: string
  name: string
}

export interface Tag {
  id: string
  name: string
}

export interface Memory {
  id: string
  date: string
  note: string
  place: Place | null
  people: Person[]
  tags: Tag[]
  assets: Asset[]
  created_at: string
  updated_at: string
}

export interface DayResponse {
  date: string
  memories: Memory[]
}

export interface PresignResponse {
  asset_id: string
  upload_required: boolean
  upload_url?: string
  method?: string
  headers?: Record<string, string>
  expires_at?: string
  provider?: string
  asset?: Asset
}

export interface CreateMemoryPayload {
  date: string
  note: string
  place: string
  people: string[]
  tags: string[]
  asset_ids: string[]
}
