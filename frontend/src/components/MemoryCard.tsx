import { Card, Image, Tag, Typography } from 'antd'
import {
  CameraOutlined,
  CheckCircleFilled,
  ClockCircleOutlined,
  EnvironmentOutlined,
  TeamOutlined,
  TagOutlined,
} from '@ant-design/icons'
import dayjs from 'dayjs'
import type { Asset, Memory } from '../types'

function formatTakenAt(value: string | null): string | null {
  if (!value) return null
  const d = dayjs(value)
  return d.isValid() ? d.format('HH:mm DD/MM/YYYY') : null
}

function exifSummary(asset: Asset): string[] {
  const parts: string[] = []
  if (asset.camera) parts.push(asset.camera)
  const taken = formatTakenAt(asset.taken_at)
  if (taken) parts.push(taken)
  if (asset.width && asset.height) parts.push(`${asset.width}×${asset.height}`)
  if (asset.gps_lat != null && asset.gps_lon != null) {
    parts.push(`${asset.gps_lat.toFixed(4)}, ${asset.gps_lon.toFixed(4)}`)
  }
  return parts
}

interface Props {
  memory: Memory
}

export function MemoryCard({ memory }: Props) {
  const assets = memory.assets ?? []
  return (
    <Card className="memory-card" bordered>
      {memory.note?.trim() ? (
        <div className="memory-note">{memory.note}</div>
      ) : (
        <div className="memory-note empty">Kỷ niệm không có ghi chú.</div>
      )}

      {(memory.place || (memory.people?.length ?? 0) > 0 || (memory.tags?.length ?? 0) > 0) && (
        <div className="memory-meta">
          {memory.place ? (
            <Tag color="gold" icon={<EnvironmentOutlined />}>
              {memory.place.name}
            </Tag>
          ) : null}
          {memory.people?.map((person) => (
            <Tag key={person.id} color="cyan" icon={<TeamOutlined />}>
              {person.name}
            </Tag>
          ))}
          {memory.tags?.map((tag) => (
            <Tag key={tag.id} color="default" icon={<TagOutlined />}>
              {tag.name}
            </Tag>
          ))}
        </div>
      )}

      {assets.length > 0 ? (
        <Image.PreviewGroup>
          <div className="photo-grid">
            {assets.map((asset) => {
              const src = asset.thumb_url || asset.url
              if (!src) return null
              const exif = exifSummary(asset)
              return (
                <div className="photo-tile" key={asset.id}>
                  <Image
                    src={src}
                    preview={{ src: asset.url || src }}
                    alt={asset.original_filename || memory.note || 'Ảnh kỷ niệm'}
                    width="100%"
                    height="100%"
                    style={{ objectFit: 'cover', width: '100%', height: '100%' }}
                  />
                  {exif.length > 0 ? (
                    <div className="photo-caption">
                      {asset.camera ? (
                        <span>
                          <CameraOutlined /> {asset.camera}
                        </span>
                      ) : null}
                      {formatTakenAt(asset.taken_at) ? (
                        <span>
                          <ClockCircleOutlined /> {formatTakenAt(asset.taken_at)}
                        </span>
                      ) : null}
                    </div>
                  ) : null}
                </div>
              )
            })}
          </div>
        </Image.PreviewGroup>
      ) : null}

      {assets.some((a) => exifSummary(a).length > 0) ? (
        <div className="exif-line">
          {assets.map((asset) => {
            const exif = exifSummary(asset)
            if (exif.length === 0) return null
            return (
              <Tag key={`exif-${asset.id}`} icon={<CameraOutlined />} style={{ background: '#faf7f1', borderColor: '#e7e0d4' }}>
                {exif.join(' · ')}
              </Tag>
            )
          })}
        </div>
      ) : null}

      <div style={{ marginTop: 14, display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          <ClockCircleOutlined /> {dayjs(memory.created_at).format('HH:mm DD/MM/YYYY')}
        </Typography.Text>
        {assets.some((a) => a.status === 'verified') ? (
          <Typography.Text style={{ fontSize: 12, color: '#15803d' }}>
            <CheckCircleFilled /> Đã xác minh ảnh gốc
          </Typography.Text>
        ) : null}
      </div>
    </Card>
  )
}
