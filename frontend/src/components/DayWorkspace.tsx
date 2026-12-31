import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  Alert,
  App as AntdApp,
  Button,
  DatePicker,
  Empty,
  Skeleton,
  Tooltip,
  Typography,
} from 'antd'
import {
  CalendarOutlined,
  CameraOutlined,
  LeftOutlined,
  PlusOutlined,
  ReloadOutlined,
  RightOutlined,
} from '@ant-design/icons'
import dayjs, { type Dayjs } from 'dayjs'
import { listDay } from '../api'
import { describeError } from '../errors'
import type { DayResponse } from '../types'
import { AddMemoryModal } from './AddMemoryModal'
import { MemoryCard } from './MemoryCard'

export function DayWorkspace() {
  const { message } = AntdApp.useApp()
  const [selectedDate, setSelectedDate] = useState<Dayjs>(() => dayjs().startOf('day'))
  const [day, setDay] = useState<DayResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [modalOpen, setModalOpen] = useState(false)
  const [reloadTick, setReloadTick] = useState(0)

  const dateStr = useMemo(() => selectedDate.format('YYYY-MM-DD'), [selectedDate])
  const today = dayjs().startOf('day')
  const isToday = selectedDate.isSame(today, 'day')

  const load = useCallback(
    async (date: string) => {
      setLoading(true)
      setError(null)
      try {
        const data = await listDay(date)
        setDay(data)
      } catch (err) {
        setError(describeError(err))
        setDay(null)
      } finally {
        setLoading(false)
      }
    },
    [],
  )

  useEffect(() => {
    void load(dateStr)
  }, [dateStr, reloadTick, load])

  const memories = day?.memories ?? []
  const photoCount = memories.reduce((sum, m) => sum + (m.assets?.length ?? 0), 0)
  const totalBytes = memories.reduce(
    (sum, m) => sum + (m.assets ?? []).reduce((s, a) => s + (a.size_bytes || 0), 0),
    0,
  )
  const totalMb = (totalBytes / 1024 / 1024).toFixed(1)

  const handleCreated = (date: string) => {
    const next = dayjs(date).startOf('day')
    if (!next.isSame(selectedDate, 'day')) {
      setSelectedDate(next)
    } else {
      setReloadTick((t) => t + 1)
    }
    message.success('Kỷ niệm đã được thêm vào ngày ' + next.format('DD/MM/YYYY'))
  }

  return (
    <main className="workspace">
      <section className="day-hero">
        <div>
          <div className="eyebrow">
            <CalendarOutlined /> Kỷ niệm theo ngày
          </div>
          <h1>{selectedDate.format('dddd, DD [tháng] MM [năm] YYYY')}</h1>
          <div className="hero-stats">
            <span className="hero-stat">
              <strong>{memories.length}</strong> kỷ niệm
            </span>
            <span className="hero-stat">
              <CameraOutlined /> <strong>{photoCount}</strong> ảnh
            </span>
            {photoCount > 0 ? (
              <span className="hero-stat">
                <strong>{totalMb}</strong> MB ảnh gốc
              </span>
            ) : null}
          </div>
        </div>
        <div className="day-controls">
          <Tooltip title="Ngày trước">
            <Button
              shape="circle"
              icon={<LeftOutlined />}
              onClick={() => setSelectedDate((d) => d.subtract(1, 'day'))}
              aria-label="Ngày trước"
            />
          </Tooltip>
          <DatePicker
            value={selectedDate}
            onChange={(value: Dayjs | null) => {
              if (value) setSelectedDate(value.startOf('day'))
            }}
            allowClear={false}
            format="DD/MM/YYYY"
            suffixIcon={<CalendarOutlined />}
          />
          <Tooltip title="Ngày sau">
            <Button
              shape="circle"
              icon={<RightOutlined />}
              onClick={() => setSelectedDate((d) => d.add(1, 'day'))}
              aria-label="Ngày sau"
            />
          </Tooltip>
          <Button
            onClick={() => setSelectedDate(dayjs().startOf('day'))}
            disabled={isToday}
            style={{ fontWeight: 600 }}
          >
            Hôm nay
          </Button>
        </div>
      </section>

      <div className="toolbar-row">
        <div>
          <Typography.Title level={4} style={{ margin: 0 }}>
            {loading ? 'Đang tải kỷ niệm…' : memories.length > 0 ? `${memories.length} khoảnh khắc trong ngày` : 'Ngày này chưa có kỷ niệm'}
          </Typography.Title>
          <Typography.Text type="secondary" style={{ fontSize: 13 }}>
            {selectedDate.format('DD/MM/YYYY')} · ảnh được xác minh SHA-256 và EXIF tự động
          </Typography.Text>
        </div>
        <div style={{ display: 'flex', gap: 8 }}>
          <Tooltip title="Tải lại">
            <Button icon={<ReloadOutlined />} onClick={() => setReloadTick((t) => t + 1)} loading={loading} />
          </Tooltip>
          <Button type="primary" icon={<PlusOutlined />} onClick={() => setModalOpen(true)} size="large">
            Thêm kỷ niệm
          </Button>
        </div>
      </div>

      {error ? (
        <Alert
          type="error"
          showIcon
          message="Chưa tải được kỷ niệm"
          description={error}
          style={{ marginBottom: 16 }}
          action={
            <Button size="small" onClick={() => setReloadTick((t) => t + 1)}>
              Thử lại
            </Button>
          }
        />
      ) : null}

      {loading ? (
        <div style={{ display: 'grid', gap: 16 }}>
          <Skeleton active paragraph={{ rows: 4 }} style={{ background: 'rgba(255,253,249,0.8)', padding: 22, borderRadius: 20 }} />
          <Skeleton active paragraph={{ rows: 3 }} style={{ background: 'rgba(255,253,249,0.8)', padding: 22, borderRadius: 20 }} />
        </div>
      ) : memories.length > 0 ? (
        <div style={{ display: 'grid', gap: 18 }}>
          {memories.map((memory) => (
            <MemoryCard key={memory.id} memory={memory} />
          ))}
        </div>
      ) : !error ? (
        <div className="empty-state">
          <Empty
            image={Empty.PRESENTED_IMAGE_SIMPLE}
            description={
              <div>
                <div style={{ fontWeight: 700, fontSize: 16, marginBottom: 4 }}>
                  Chưa có kỷ niệm nào trong ngày {selectedDate.format('DD/MM/YYYY')}
                </div>
                <div style={{ color: 'var(--kyuc-muted)', fontSize: 13.5 }}>
                  Thêm vài bức ảnh và một dòng ghi chú để giữ lại khoảnh khắc này.
                </div>
              </div>
            }
          />
          <Button type="primary" size="large" icon={<PlusOutlined />} onClick={() => setModalOpen(true)}>
            Thêm kỷ niệm đầu tiên
          </Button>
        </div>
      ) : null}

      <AddMemoryModal
        open={modalOpen}
        initialDate={selectedDate}
        onClose={() => setModalOpen(false)}
        onCreated={handleCreated}
      />
    </main>
  )
}
