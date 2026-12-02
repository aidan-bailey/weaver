import { describe, it, expect } from 'vitest'
import { defaultPreferences, withNotificationDefaults } from './notificationPreferences'

describe('withNotificationDefaults', () => {
  it('returns the defaults when nothing is saved', () => {
    expect(withNotificationDefaults(undefined)).toEqual(defaultPreferences)
    expect(withNotificationDefaults(null)).toEqual(defaultPreferences)
  })

  it('turns blockers_resolved on for saved settings that predate it', () => {
    const merged = withNotificationDefaults({ assigned_to_me: false })
    expect(merged.blockers_resolved).toBe(true)
    expect(merged.assigned_to_me).toBe(false)
  })

  it('keeps a saved opt-out', () => {
    expect(withNotificationDefaults({ blockers_resolved: false }).blockers_resolved).toBe(false)
  })
})
