import { Avatar, Dropdown, Typography } from 'antd'
import type { MenuProps } from 'antd'
import { HeartFilled, LogoutOutlined, UserOutlined } from '@ant-design/icons'
import type { User } from '../types'

interface Props {
  user: User
  onLogout: () => void
}

export function AppHeader({ user, onLogout }: Props) {
  const displayName = user.display_name?.trim() || user.email.split('@')[0]
  const initial = displayName.slice(0, 1).toUpperCase()

  const items: MenuProps['items'] = [
    {
      key: 'profile',
      disabled: true,
      label: (
        <div style={{ padding: '4px 2px', lineHeight: 1.35 }}>
          <div style={{ fontWeight: 700, color: '#1c1917' }}>{displayName}</div>
          <div style={{ fontSize: 12, color: '#78716c' }}>{user.email}</div>
        </div>
      ),
    },
    { type: 'divider' },
    { key: 'logout', icon: <LogoutOutlined />, label: 'Đăng xuất', danger: true },
  ]

  return (
    <header className="app-header">
      <div className="app-header-inner">
        <div className="app-brand">
          <span className="mark">
            <HeartFilled />
          </span>
          <div>
            <div className="name">Ký Ức</div>
            <div className="tagline">Kỷ niệm của {displayName}</div>
          </div>
        </div>
        <Dropdown
          trigger={['click']}
          menu={{
            items,
            onClick: ({ key }) => {
              if (key === 'logout') onLogout()
            },
          }}
        >
          <button
            type="button"
            aria-label="Tài khoản"
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 10,
              border: '1px solid var(--kyuc-border)',
              background: 'rgba(255,253,249,0.85)',
              borderRadius: 999,
              padding: '5px 12px 5px 5px',
              cursor: 'pointer',
            }}
          >
            <Avatar size={34} style={{ background: 'linear-gradient(135deg,#0f766e,#b45309)', fontWeight: 700 }}>
              {initial || <UserOutlined />}
            </Avatar>
            <Typography.Text strong style={{ maxWidth: 140 }} ellipsis>
              {displayName}
            </Typography.Text>
          </button>
        </Dropdown>
      </div>
    </header>
  )
}
