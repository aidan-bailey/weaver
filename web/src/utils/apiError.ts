import { isAxiosError } from 'axios'
import type { TFunction } from 'i18next'

interface APIErrorBody {
  error?: {
    code?: string
    error_key?: string
    params?: Record<string, string>
    message?: string
  }
}

/**
 * Extract a localized error message from an API error response.
 *
 * Resolution order:
 * 1. If the response contains `error_key`, look up `errors.<error_key>` in i18n
 *    with interpolation params. If the key exists, return the translated string.
 * 2. Fall back to the raw `error.message` from the API response.
 * 3. Fall back to the provided `fallbackKey` translation.
 */
export function getLocalizedError(err: unknown, t: TFunction, fallbackKey: string): string {
  if (!isAxiosError<APIErrorBody>(err) || !err.response?.data?.error) {
    return t(fallbackKey)
  }

  const { error_key, params, message } = err.response.data.error

  if (error_key) {
    const i18nKey = `errors.${error_key}`
    const translated = t(i18nKey, params ?? {})
    // i18next returns the key itself if no translation exists
    if (translated !== i18nKey) {
      return translated
    }
  }

  return message || t(fallbackKey)
}

/** The `error_key` of an API error response, or undefined. */
export function getErrorKey(err: unknown): string | undefined {
  if (!isAxiosError<APIErrorBody>(err)) return undefined
  return err.response?.data?.error?.error_key
}

/** The `params` of an API error response, or undefined. */
export function getErrorParams(err: unknown): Record<string, string> | undefined {
  if (!isAxiosError<APIErrorBody>(err)) return undefined
  return err.response?.data?.error?.params
}

/** Whether err is an API response with status 404. */
export function isNotFound(err: unknown): boolean {
  return isAxiosError(err) && err.response?.status === 404
}

/** Whether err is an API response with a 4xx status: the answer won't change on a retry. */
export function isClientError(err: unknown): boolean {
  const status = isAxiosError(err) ? err.response?.status : undefined
  return status !== undefined && status >= 400 && status < 500
}

/** Whether err is an API response with status 403. */
export function isForbidden(err: unknown): boolean {
  return isAxiosError(err) && err.response?.status === 403
}
