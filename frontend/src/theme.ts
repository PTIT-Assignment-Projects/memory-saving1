import type { ThemeConfig } from 'antd'

export const palette = {
  primary: '#0f766e',
  primaryDark: '#0b4f4a',
  accent: '#b45309',
  accentSoft: '#f59e0b',
  paper: '#f7f4ee',
  surface: '#fffdf9',
  ink: '#1c1917',
  muted: '#78716c',
  border: '#e7e0d4',
}

export const appTheme: ThemeConfig = {
  token: {
    colorPrimary: palette.primary,
    colorInfo: palette.primary,
    colorLink: palette.primary,
    colorBgLayout: palette.paper,
    colorBgContainer: palette.surface,
    colorText: palette.ink,
    colorTextSecondary: palette.muted,
    colorBorder: palette.border,
    colorBorderSecondary: '#efe9df',
    borderRadius: 12,
    borderRadiusLG: 18,
    fontFamily:
      "'Inter', -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, 'Noto Sans', sans-serif",
    boxShadowSecondary: '0 18px 50px rgba(28, 25, 23, 0.10)',
  },
  components: {
    Button: {
      controlHeight: 40,
      borderRadius: 12,
      fontWeight: 600,
      primaryShadow: '0 8px 20px rgba(15, 118, 110, 0.22)',
    },
    Input: { controlHeight: 42, borderRadius: 12 },
    Select: { controlHeight: 42, borderRadius: 12 },
    DatePicker: { controlHeight: 40, borderRadius: 12 },
    Card: { borderRadiusLG: 20, paddingLG: 22 },
    Modal: { borderRadiusLG: 22 },
    Tag: { borderRadiusSM: 999 },
  },
}
