import { describe, it, expect } from 'vitest'
import { namespaceSectionLabel } from './sidebarNav'

const t = (key: string) => `[${key}]`

describe('namespaceSectionLabel', () => {
  it('is "All namespaces" in d, whatever display name is known', () => {
    expect(namespaceSectionLabel(t, 'd')).toBe('[sidebar.allNamespaces]')
    expect(namespaceSectionLabel(t, 'd', 'Public')).toBe('[sidebar.allNamespaces]')
  })

  it("is the namespace's display name elsewhere", () => {
    expect(namespaceSectionLabel(t, 'personal', 'Personal Space')).toBe('Personal Space')
  })

  it('falls back to the URL segment while the namespace list is still loading', () => {
    expect(namespaceSectionLabel(t, 'personal')).toBe('personal')
    expect(namespaceSectionLabel(t, 'personal', '')).toBe('personal')
  })
})
