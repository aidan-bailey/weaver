import { withShortcutHint } from '@/utils/searchHint'
import { FINE_HOVER_MEDIA_QUERY, useMediaQuery } from './useMediaQuery'

/** A search field's placeholder, with the "/" focus hint only where a mouse and keyboard can use it. */
export function useSearchPlaceholder(placeholder: string): string {
  return withShortcutHint(placeholder, useMediaQuery(FINE_HOVER_MEDIA_QUERY))
}
