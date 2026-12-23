import { describe, it, expect } from 'vitest'
import { parseDisplayId } from './displayId'

describe('parseDisplayId', () => {
  it('reads the project key and the number', () => expect(parseDisplayId('ADEVT-31')).toEqual({ key: 'ADEVT', number: 31 }))
  it('uppercases the key and ignores surrounding space', () =>
    expect(parseDisplayId(' adevt-31 ')).toEqual({ key: 'ADEVT', number: 31 }))
  it.each(['ADEVT-0', 'ADEVT-3x', 'ADEVT', ''])('is null for %j', (value) => expect(parseDisplayId(value)).toBeNull())
})
