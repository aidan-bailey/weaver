import { describe, it, expect } from 'vitest'
import { AxiosError, type AxiosResponse } from 'axios'
import { getErrorKey } from './apiError'

function apiError(data: unknown): AxiosError {
  return new AxiosError('failed', 'ERR_BAD_REQUEST', undefined, undefined, { data, status: 409 } as AxiosResponse)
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
