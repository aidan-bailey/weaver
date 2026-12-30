import type { TFunction } from 'i18next'
import { getErrorKey, getLocalizedError, isNotFound } from '@/utils/apiError'

/** Why an agent's item didn't load. A missing item's answer has no error_key, only the server's own English, so it is worded here. */
export function itemLoadError(err: unknown, t: TFunction, fallbackKey: string): string {
  return isNotFound(err) && !getErrorKey(err) ? t('workitems.notFound') : getLocalizedError(err, t, fallbackKey)
}
