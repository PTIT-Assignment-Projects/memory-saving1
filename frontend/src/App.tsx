import { useEffect, useState } from 'react'
import { Spin, App as AntdApp } from 'antd'
import { getMe, logout } from './api'
import type { User } from './types'
import { AppHeader } from './components/AppHeader'
import { DayWorkspace } from './components/DayWorkspace'
import { LoginScreen } from './components/LoginScreen'

export default function App() {
  const { message } = AntdApp.useApp()
  const [user, setUser] = useState<User | null>(null)
  const [booting, setBooting] = useState(true)
  const [notice, setNotice] = useState<string | null>(null)

  useEffect(() => {
    let cancelled = false
    ;(async () => {
      try {
        const me = await getMe()
        if (!cancelled) setUser(me)
      } catch {
        // 401 là bình thường khi chưa đăng nhập; lỗi mạng/503 sẽ hiện khi người dùng bấm đăng nhập
      } finally {
        if (!cancelled) setBooting(false)
      }
    })()
    return () => {
      cancelled = true
    }
  }, [])

  const handleLogout = async () => {
    try {
      await logout()
    } catch {
      // dù lỗi mạng, phía client vẫn coi như đăng xuất
    }
    setUser(null)
    setNotice('Bạn đã đăng xuất.')
    message.success('Đã đăng xuất')
  }

  if (booting) {
    return (
      <div style={{ minHeight: '100vh', display: 'grid', placeItems: 'center' }}>
        <div style={{ textAlign: 'center' }}>
          <Spin size="large" />
          <div style={{ marginTop: 14, color: 'var(--kyuc-muted)', fontSize: 14 }}>Đang mở Ký Ức…</div>
        </div>
      </div>
    )
  }

  if (!user) {
    return (
      <LoginScreen
        notice={notice}
        onLogin={(u) => {
          setUser(u)
          setNotice(null)
        }}
      />
    )
  }

  return (
    <>
      <AppHeader user={user} onLogout={() => void handleLogout()} />
      <DayWorkspace />
    </>
  )
}
