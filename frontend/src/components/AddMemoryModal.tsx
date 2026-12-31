import { useEffect, useMemo, useState } from 'react'
import {
  Alert,
  App as AntdApp,
  Button,
  DatePicker,
  Form,
  Input,
  Modal,
  Progress,
  Select,
  Upload,
} from 'antd'
import {
  CheckCircleFilled,
  CloudUploadOutlined,
  DeleteOutlined,
  ExclamationCircleFilled,
  InboxOutlined,
  LoadingOutlined,
} from '@ant-design/icons'
import dayjs, { type Dayjs } from 'dayjs'
import { createMemory } from '../api'
import { describeError } from '../errors'
import { ALLOWED_MIME, MAX_UPLOAD_BYTES, uploadFile, validateFile, type UploadStep } from '../upload'

interface Props {
  open: boolean
  initialDate: Dayjs
  onClose: () => void
  onCreated: (date: string) => void
}

interface FormValues {
  date: Dayjs
  note?: string
  place?: string
  people?: string[]
  tags?: string[]
}

interface PendingFile {
  key: string
  file: File
  previewUrl: string
  status: 'pending' | 'uploading' | 'done' | 'error'
  progress: number
  step?: UploadStep
  error?: string
  assetId?: string
}

const stepLabel: Record<UploadStep, string> = {
  hashing: 'Đang tính SHA-256…',
  presigning: 'Đang chuẩn bị URL tải lên…',
  uploading: 'Đang tải ảnh lên storage…',
  completing: 'Đang xác nhận với máy chủ…',
}

function newKey(): string {
  return typeof crypto !== 'undefined' && 'randomUUID' in crypto
    ? crypto.randomUUID()
    : `${Date.now()}-${Math.random().toString(16).slice(2)}`
}

export function AddMemoryModal({ open, initialDate, onClose, onCreated }: Props) {
  const { message } = AntdApp.useApp()
  const [form] = Form.useForm<FormValues>()
  const [files, setFiles] = useState<PendingFile[]>([])
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const initialDateKey = useMemo(() => initialDate.format('YYYY-MM-DD'), [initialDate])

  useEffect(() => {
    if (open) {
      form.setFieldsValue({ date: dayjs(initialDateKey), note: '', place: '', people: [], tags: [] })
      setError(null)
      setSubmitting(false)
    }
  }, [open, initialDateKey, form])

  const revokeAll = (list: PendingFile[]) => {
    list.forEach((item) => URL.revokeObjectURL(item.previewUrl))
  }

  const handleClose = () => {
    if (submitting) return
    revokeAll(files)
    setFiles([])
    setError(null)
    onClose()
  }

  const addFiles = (incoming: File[]) => {
    const next: PendingFile[] = []
    for (const file of incoming) {
      const invalid = validateFile(file)
      if (invalid) {
        setError(`${file.name}: ${invalid}`)
        continue
      }
      if (files.some((f) => f.file.name === file.name && f.file.size === file.size && f.file.lastModified === file.lastModified)) {
        continue
      }
      if (next.some((f) => f.file.name === file.name && f.file.size === file.size && f.file.lastModified === file.lastModified)) {
        continue
      }
      next.push({
        key: newKey(),
        file,
        previewUrl: URL.createObjectURL(file),
        status: 'pending',
        progress: 0,
      })
    }
    if (next.length > 0) {
      setError(null)
      setFiles((prev) => [...prev, ...next])
    }
  }

  const removeFile = (key: string) => {
    if (submitting) return
    setFiles((prev) => {
      const target = prev.find((f) => f.key === key)
      if (target) URL.revokeObjectURL(target.previewUrl)
      return prev.filter((f) => f.key !== key)
    })
  }

  const updateFile = (key: string, patch: Partial<PendingFile>) => {
    setFiles((prev) => prev.map((f) => (f.key === key ? { ...f, ...patch } : f)))
  }

  const handleSubmit = async (values: FormValues) => {
    if (submitting) return
    if (files.length === 0 && !values.note?.trim()) {
      setError('Hãy thêm ít nhất một ảnh hoặc viết vài dòng ghi chú.')
      return
    }
    setSubmitting(true)
    setError(null)

    const assetIds: string[] = []
    const snapshot = [...files]
    for (let i = 0; i < snapshot.length; i += 1) {
      const item = snapshot[i]
      if (item.status === 'done' && item.assetId) {
        assetIds.push(item.assetId)
        continue
      }
      updateFile(item.key, { status: 'uploading', progress: 0, error: undefined })
      try {
        const assetId = await uploadFile(item.file, (progress) => {
          updateFile(item.key, { progress: progress.percent, step: progress.step })
        })
        assetIds.push(assetId)
        updateFile(item.key, { status: 'done', progress: 100, assetId, step: undefined })
      } catch (err) {
        const msg = describeError(err)
        updateFile(item.key, { status: 'error', error: msg, step: undefined })
        setError(`Không tải được "${item.file.name}": ${msg}`)
        setSubmitting(false)
        return
      }
    }

    try {
      await createMemory({
        date: values.date.format('YYYY-MM-DD'),
        note: values.note?.trim() ?? '',
        place: values.place?.trim() ?? '',
        people: (values.people ?? []).map((p) => p.trim()).filter(Boolean),
        tags: (values.tags ?? []).map((t) => t.trim()).filter(Boolean),
        asset_ids: assetIds,
      })
      message.success('Đã lưu kỷ niệm mới')
      const dateStr = values.date.format('YYYY-MM-DD')
      revokeAll(files)
      setFiles([])
      setSubmitting(false)
      onCreated(dateStr)
      onClose()
    } catch (err) {
      setError(describeError(err))
      setSubmitting(false)
    }
  }

  return (
    <Modal
      open={open}
      title="Thêm kỷ niệm"
      width={780}
      onCancel={handleClose}
      onOk={() => form.submit()}
      okText="Lưu kỷ niệm"
      cancelText="Hủy"
      confirmLoading={submitting}
      maskClosable={!submitting}
      closable={!submitting}
      destroyOnHidden={false}
      styles={{ body: { paddingTop: 8 } }}
    >
      {error ? <Alert type="error" showIcon message={error} style={{ marginBottom: 16 }} /> : null}
      <Form<FormValues>
        form={form}
        layout="vertical"
        requiredMark={false}
        onFinish={handleSubmit}
        initialValues={{ date: dayjs(initialDateKey), people: [], tags: [] }}
      >
        <div style={{ display: 'grid', gridTemplateColumns: 'minmax(0, 190px) minmax(0, 1fr)', gap: 14 }}>
          <Form.Item label="Ngày" name="date" rules={[{ required: true, message: 'Chọn ngày của kỷ niệm' }]}>
            <DatePicker format="DD/MM/YYYY" allowClear={false} style={{ width: '100%' }} disabled={submitting} />
          </Form.Item>
          <Form.Item label="Địa điểm (tuỳ chọn)" name="place">
            <Input placeholder="Ví dụ: Đà Lạt, Hồ Xuân Hương…" maxLength={160} disabled={submitting} />
          </Form.Item>
        </div>

        <Form.Item label="Ghi chú" name="note">
          <Input.TextArea
            rows={3}
            maxLength={5000}
            showCount
            placeholder="Hôm nay có gì đáng nhớ?"
            disabled={submitting}
          />
        </Form.Item>

        <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 14 }}>
          <Form.Item label="Người (tuỳ chọn)" name="people">
            <Select
              mode="tags"
              tokenSeparators={[',']}
              placeholder="Nhập tên rồi Enter"
              disabled={submitting}
              maxTagCount="responsive"
            />
          </Form.Item>
          <Form.Item label="Thẻ (tuỳ chọn)" name="tags">
            <Select
              mode="tags"
              tokenSeparators={[',']}
              placeholder="Ví dụ: gia đình, du lịch…"
              disabled={submitting}
              maxTagCount="responsive"
            />
          </Form.Item>
        </div>

        <Form.Item label="Ảnh" style={{ marginBottom: 8 }}>
          <div className="upload-drop">
            <Upload.Dragger
              multiple
              accept={ALLOWED_MIME.join(',')}
              showUploadList={false}
              disabled={submitting}
              beforeUpload={(file) => {
                addFiles([file as File])
                return false
              }}
            >
              <p className="ant-upload-drag-icon" style={{ marginBottom: 8 }}>
                <InboxOutlined style={{ color: '#0f766e' }} />
              </p>
              <p className="ant-upload-text" style={{ fontWeight: 600 }}>
                Kéo thả ảnh vào đây hoặc bấm để chọn
              </p>
              <p className="ant-upload-hint" style={{ fontSize: 12.5 }}>
                JPEG, PNG, WebP · tối đa {Math.round(MAX_UPLOAD_BYTES / 1024 / 1024)} MB mỗi ảnh · ảnh được tải trực tiếp
                lên storage, không qua máy chủ
              </p>
            </Upload.Dragger>
          </div>
          {files.length > 0 ? (
            <div className="pending-list">
              {files.map((item) => (
                <div className="pending-row" key={item.key}>
                  <img className="pending-thumb" src={item.previewUrl} alt={item.file.name} />
                  <div className="pending-info">
                    <div className="pending-name">{item.file.name}</div>
                    <div
                      className={`pending-sub ${item.status === 'error' ? 'error' : item.status === 'done' ? 'done' : ''}`}
                    >
                      {item.status === 'pending' ? (
                        <span>{(item.file.size / 1024 / 1024).toFixed(2)} MB · chờ tải lên</span>
                      ) : null}
                      {item.status === 'uploading' ? (
                        <>
                          <LoadingOutlined />
                          <span>
                            {item.step ? stepLabel[item.step] : 'Đang tải…'}{' '}
                            {item.step === 'uploading' ? `${item.progress}%` : ''}
                          </span>
                        </>
                      ) : null}
                      {item.status === 'done' ? (
                        <>
                          <CheckCircleFilled />
                          <span>Đã tải lên và xác nhận</span>
                        </>
                      ) : null}
                      {item.status === 'error' ? (
                        <>
                          <ExclamationCircleFilled />
                          <span>{item.error || 'Tải lên thất bại'}</span>
                        </>
                      ) : null}
                    </div>
                    {item.status === 'uploading' && item.step === 'uploading' ? (
                      <Progress percent={item.progress} size="small" showInfo={false} strokeColor="#0f766e" />
                    ) : null}
                  </div>
                  <Button
                    type="text"
                    icon={<DeleteOutlined />}
                    onClick={() => removeFile(item.key)}
                    disabled={submitting}
                    aria-label={`Xoá ${item.file.name}`}
                  />
                </div>
              ))}
            </div>
          ) : (
            <div style={{ marginTop: 8, fontSize: 12.5, color: 'var(--kyuc-muted)' }}>
              <CloudUploadOutlined /> Có thể thêm nhiều ảnh cùng lúc — ảnh trùng nội dung sẽ được tự động dùng lại.
            </div>
          )}
        </Form.Item>
      </Form>
    </Modal>
  )
}
