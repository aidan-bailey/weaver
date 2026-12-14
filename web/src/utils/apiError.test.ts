import { describe, it, expect } from 'vitest'
import { AxiosError, type AxiosResponse } from 'axios'
import { getErrorKey, isClientError, isForbidden, isNotFound } from './apiError'

function apiError(data: unknown, status = 409): AxiosError {
  return new AxiosError('failed', 'ERR_BAD_REQUEST', undefined, undefined, { data, status } as AxiosResponse)
}

describe('getErrorKey', () => {
  it('returns the error_key of an API error', () => {
    expect(getErrorKey(apiError({ error: { code: 'CONFLICT', error_key: 'repo_url_in_use' } }))).toBe('repo_url_in_use')
  })
  it('returns undefined without one', () => {
    expect(getErrorKey(apiError({ error: { code: 'CONFLICT' } }))).toBeUndefined()
    expect(getErrorKey(new Error('plain'))).toBeUndefined()
  })
})

describe('isNotFound', () => {
  it('is true for an API 404', () => {
    expect(isNotFound(apiError({ error: { code: 'NOT_FOUND', message: 'setting not found' } }, 404))).toBe(true)
  })
  it('is false for other statuses and non-API errors', () => {
    expect(isNotFound(apiError({ error: { code: 'CONFLICT' } }))).toBe(false)
    expect(isNotFound(new Error('plain'))).toBe(false)
    expect(isNotFound(null)).toBe(false)
  })
})

describe('isClientError', () => {
  it('is true for an API 4xx', () => {
    expect(isClientError(apiError({}, 400))).toBe(true)
    expect(isClientError(apiError({}, 404))).toBe(true)
    expect(isClientError(apiError({}, 499))).toBe(true)
  })
  it('is false for a server error, a network error and a non-API error', () => {
    expect(isClientError(apiError({}, 500))).toBe(false)
    expect(isClientError(apiError({}, 503))).toBe(false)
    expect(isClientError(new AxiosError('offline', 'ERR_NETWORK'))).toBe(false)
    expect(isClientError(new Error('plain'))).toBe(false)
    expect(isClientError(null)).toBe(false)
  })
})

describe('isForbidden', () => {
  it('is true for an API 403', () => {
    expect(isForbidden(apiError({ error: { code: 'FORBIDDEN' } }, 403))).toBe(true)
  })
  it('is false for other statuses and non-API errors', () => {
    expect(isForbidden(apiError({ error: { code: 'UNAVAILABLE' } }, 503))).toBe(false)
    expect(isForbidden(apiError({ error: { code: 'NOT_FOUND' } }, 404))).toBe(false)
    expect(isForbidden(new Error('plain'))).toBe(false)
    expect(isForbidden(null)).toBe(false)
  })
})
