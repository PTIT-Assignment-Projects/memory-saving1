import { useState } from 'react'
import { Alert, Button, Form, Input, Typography } from 'antd'
import {
  CameraOutlined,
  EnvironmentOutlined,
  HeartFilled,
  LockOutlined,
  MailOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons'
import { login } from '../api'
import { describeError } from '../errors'
import type { User } from '../types'

interface Props {
  onLogin: (user: User) => void
  notice?: string | null
}

interface FormValues {
  email: string
  password: string
}

export function LoginScreen({ onLogin, notice }: Props) {
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const handleFinish = async (values: FormValues) => {
    setSubmitting(true)
    setError(null)
    try {
      const user = await login(values.email.trim(), values.password)
      onLogin(user)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className="login-page">
      <section className="login-hero">
        <div className="brand-row">
          <span className="brand-mark">
            <HeartFilled />
          </span>
          <span>KÝ ỨC</span>
        </div>
        <div>
          <h1>
            Giữ lại những
            <br />
            khoảnh khắc đáng nhớ.
          </h1>
          <p>
            Mỗi bức ảnh là một mảnh ký ức. Ký Ức lưu ảnh gốc an toàn, tự đọc ngày chụp, máy ảnh và vị trí để bạn
            tìm lại đúng ngày mình muốn.
          </p>
          <div className="hero-features">
            <div className="hero-feature">
              <CameraOutlined />
              <span>Ảnh gốc lưu trực tiếp trên Backblaze B2 / Cloudflare R2</span>
            </div>
            <div className="hero-feature">
              <EnvironmentOutlined />
              <span>EXIF, GPS, thiết bị và kích thước được xác minh tự động</span>
            </div>
            <div className="hero-feature">
              <SafetyCertificateOutlined />
              <span>Dữ liệu riêng tư — chỉ bạn đăng nhập mới xem được</span>
            </div>
          </div>
        </div>
        <Typography.Text style={{ color: 'rgba(255,250,241,0.62)', fontSize: 13 }}>
          Ký Ức — nơi kỷ niệm ở lại.
        </Typography.Text>
      </section>

      <section className="login-card-wrap">
        <div className="login-card">
          <h2>Chào mừng trở lại</h2>
          <div className="sub">Đăng nhập để xem lại những kỷ niệm của bạn.</div>
          {notice ? <Alert type="info" showIcon message={notice} style={{ marginBottom: 16 }} /> : null}
          {error ? <Alert type="error" showIcon message={error} style={{ marginBottom: 16 }} /> : null}
          <Form<FormValues> layout="vertical" onFinish={handleFinish} requiredMark={false} size="large">
            <Form.Item
              label="Email"
              name="email"
              rules={[
                { required: true, message: 'Nhập email của bạn' },
                { type: 'email', message: 'Email chưa đúng định dạng' },
              ]}
            >
              <Input prefix={<MailOutlined />} placeholder="ban@example.com" autoComplete="email" autoFocus />
            </Form.Item>
            <Form.Item
              label="Mật khẩu"
              name="password"
              rules={[{ required: true, message: 'Nhập mật khẩu' }]}
            >
              <Input.Password
                prefix={<LockOutlined />}
                placeholder="Mật khẩu của bạn"
                autoComplete="current-password"
              />
            </Form.Item>
            <Button type="primary" htmlType="submit" block loading={submitting} size="large">
              Đăng nhập
            </Button>
          </Form>
          <div style={{ marginTop: 20, fontSize: 12.5, color: 'var(--kyuc-muted)', lineHeight: 1.6 }}>
            Chưa có tài khoản? Tài khoản được tạo bằng lệnh <code>kyuc createuser</code> trên máy chủ.
          </div>
        </div>
      </section>
    </div>
  )
}
