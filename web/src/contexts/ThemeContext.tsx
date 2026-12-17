import { createContext, useContext, useState, useEffect, useCallback, useSyncExternalStore } from 'react'
import type { ReactNode } from 'react'
import { usePreference, useSetPreference } from '@/hooks/usePreferences'
import { useAuth } from '@/contexts/AuthContext'

export type Theme = 'light' | 'dark' | 'system'
export type FontSize = 'small' | 'normal' | 'large'

const fontSizePx: Record<FontSize, string> = {
  small: '16px',
  normal: '17.6px',
  large: '19.4px',
}

interface ThemeContextValue {
  theme: Theme
  /** The theme in effect: `theme`, or while it is `system`, the system setting (which it follows as it changes). */
  resolvedTheme: 'light' | 'dark'
  setTheme: (theme: Theme) => void
  fontSize: FontSize
  setFontSize: (size: FontSize) => void
}

const THEME_KEY = 'weaver_theme'
const FONT_SIZE_KEY = 'weaver_font_size'
const ThemeContext = createContext<ThemeContextValue | null>(null)

const darkMediaQuery = window.matchMedia('(prefers-color-scheme: dark)')

function subscribeSystemDark(onChange: () => void) {
  darkMediaQuery.addEventListener('change', onChange)
  return () => darkMediaQuery.removeEventListener('change', onChange)
}

function getSystemDark() {
  return darkMediaQuery.matches
}

function resolveTheme(theme: Theme): 'light' | 'dark' {
  if (theme === 'system') return darkMediaQuery.matches ? 'dark' : 'light'
  return theme
}

function applyTheme(theme: Theme) {
  const resolved = resolveTheme(theme)
  if (resolved === 'dark') {
    document.documentElement.classList.add('dark')
  } else {
    document.documentElement.classList.remove('dark')
  }
  // The browser's and the installed app's top strip match the top bar's two backgrounds.
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', resolved === 'dark' ? '#101828' : '#ffffff')
}

function applyFontSize(size: FontSize) {
  document.documentElement.style.fontSize = fontSizePx[size]
}

function isValidTheme(v: unknown): v is Theme {
  return v === 'light' || v === 'dark' || v === 'system'
}

function getStoredTheme(): Theme {
  const stored = localStorage.getItem(THEME_KEY)
  if (isValidTheme(stored)) return stored
  return 'system'
}

function isValidFontSize(v: unknown): v is FontSize {
  return v === 'small' || v === 'normal' || v === 'large'
}

function getStoredFontSize(): FontSize {
  const stored = localStorage.getItem(FONT_SIZE_KEY)
  if (isValidFontSize(stored)) return stored
  return 'normal'
}

export function ThemeProvider({ children }: { children: ReactNode }) {
  const { user } = useAuth()
  const [theme, setThemeState] = useState<Theme>(getStoredTheme)
  const [fontSize, setFontSizeState] = useState<FontSize>(getStoredFontSize)
  // Read live, not kept in state: a state that follows the query only while the theme is `system` is stale
  // when the theme switches to it, and the first render after the switch would resolve the old value.
  const systemDark = useSyncExternalStore(subscribeSystemDark, getSystemDark)

  // Fetch preferences from API when logged in
  const { data: apiTheme } = usePreference<string>(user ? 'theme' : '')
  const { data: apiFontSize } = usePreference<string>(user ? 'fontSize' : '')
  const setPreferenceMutation = useSetPreference()

  // Sync API theme to local state on load
  useEffect(() => {
    if (isValidTheme(apiTheme)) {
      setThemeState(apiTheme)
      localStorage.setItem(THEME_KEY, apiTheme)
    }
  }, [apiTheme])

  // Sync API font size to local state on load
  useEffect(() => {
    if (isValidFontSize(apiFontSize)) {
      setFontSizeState(apiFontSize)
      localStorage.setItem(FONT_SIZE_KEY, apiFontSize)
    }
  }, [apiFontSize])

  // Apply theme class whenever it changes
  useEffect(() => {
    applyTheme(theme)
  }, [theme])

  // Listen for OS color scheme changes when theme is 'system'
  useEffect(() => {
    if (theme !== 'system') return
    const handler = () => applyTheme('system')
    darkMediaQuery.addEventListener('change', handler)
    return () => darkMediaQuery.removeEventListener('change', handler)
  }, [theme])

  // Apply font size whenever it changes
  useEffect(() => {
    applyFontSize(fontSize)
  }, [fontSize])

  const setTheme = useCallback(
    (newTheme: Theme) => {
      setThemeState(newTheme)
      localStorage.setItem(THEME_KEY, newTheme)
      applyTheme(newTheme)
      if (user) {
        setPreferenceMutation.mutate({ key: 'theme', value: newTheme })
      }
    },
    [user, setPreferenceMutation],
  )

  const setFontSize = useCallback(
    (newSize: FontSize) => {
      setFontSizeState(newSize)
      localStorage.setItem(FONT_SIZE_KEY, newSize)
      applyFontSize(newSize)
      if (user) {
        setPreferenceMutation.mutate({ key: 'fontSize', value: newSize })
      }
    },
    [user, setPreferenceMutation],
  )

  const resolvedTheme = theme === 'system' ? (systemDark ? 'dark' : 'light') : theme

  return (
    <ThemeContext.Provider value={{ theme, resolvedTheme, setTheme, fontSize, setFontSize }}>
      {children}
    </ThemeContext.Provider>
  )
}

export function useTheme() {
  const ctx = useContext(ThemeContext)
  if (!ctx) throw new Error('useTheme must be used within ThemeProvider')
  return ctx
}
