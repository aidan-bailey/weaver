import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { localDateFormatter, type FormatTime } from '@/utils/localTime'

/** Formats an RFC 3339 time as a date in the browser's timezone, in the interface language; the same function until the language changes. */
export function useLocalDateFormatter(): FormatTime {
  const { i18n } = useTranslation()
  return useMemo(() => localDateFormatter(i18n.language), [i18n.language])
}
