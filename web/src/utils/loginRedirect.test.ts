import { describe, expect, it } from 'vitest'
import { loginUrlFor } from './loginRedirect'

describe('loginUrlFor', () => {
  it.each([
    [{ pathname: '/user/feed', search: '', hash: '' }, '/login?next=%2Fuser%2Ffeed'],
    [
      { pathname: '/d/projects/ADEVT/items/1568', search: '?tab=agent', hash: '' },
      '/login?next=%2Fd%2Fprojects%2FADEVT%2Fitems%2F1568%3Ftab%3Dagent',
    ],
    [{ pathname: '/x', search: '?a=1', hash: '#h' }, '/login?next=%2Fx%3Fa%3D1%23h'],
    [{ pathname: '/', search: '', hash: '' }, '/login'],
    // already there: keep what it has
    [{ pathname: '/login', search: '?next=%2Fuser%2Ffeed', hash: '' }, '/login?next=%2Fuser%2Ffeed'],
    [{ pathname: '//evil.example', search: '', hash: '' }, '/login'],
    [{ pathname: '/a\\b', search: '', hash: '' }, '/login'],
  ])('%o → %s', (loc, want) => {
    expect(loginUrlFor(loc)).toBe(want)
  })
})
