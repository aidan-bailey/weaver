import { describe, expect, it } from 'vitest'
import { statusLabel, statusText, transitionLabel } from './workflowStatus'

// A German translator over a few status keys: the key when it has no entry, else the entry, honouring defaultValue.
const de: Record<string, string> = {
  'workitems.statuses.in_progress': 'In Bearbeitung',
  'workitems.statuses.in_review': 'In Prüfung',
  'workitems.statuses.done': 'Erledigt',
}
const t = (key: string, params?: Record<string, unknown>) => de[key] ?? String(params?.defaultValue ?? key)

describe('statusText', () => {
  it('translates a status whose display name is the default English label', () => {
    expect(statusText(t, 'in_progress', 'In Progress')).toBe('In Bearbeitung')
    expect(statusText(t, 'done', 'Done')).toBe('Erledigt')
  })

  it("shows a workflow's own display name on a translated key as written", () => {
    expect(statusText(t, 'in_progress', 'Implement')).toBe('Implement')
    expect(statusText(t, 'in_review', 'Review')).toBe('Review')
  })

  it('treats a display name that differs from the English label only in case as the workflow\'s own', () => {
    expect(statusText(t, 'in_progress', 'In progress')).toBe('In progress')
  })

  it('translates a status with no display name, or one that is its key', () => {
    expect(statusText(t, 'in_progress')).toBe('In Bearbeitung')
    expect(statusText(t, 'in_progress', null)).toBe('In Bearbeitung')
    expect(statusText(t, 'in_progress', '')).toBe('In Bearbeitung')
    expect(statusText(t, 'in_progress', 'in_progress')).toBe('In Bearbeitung')
  })

  it('shows the display name of a status the app has no translation for, else its key', () => {
    expect(statusText(t, 'triage', 'Triage')).toBe('Triage')
    expect(statusText(t, 'triage')).toBe('triage')
  })
})

describe('statusLabel', () => {
  const statuses = [
    { name: 'in_progress', display_name: 'Implement' },
    { name: 'done', display_name: 'Done' },
  ]

  it("labels a status from its workflow's display name", () => {
    expect(statusLabel(t, 'in_progress', statuses)).toBe('Implement')
    expect(statusLabel(t, 'done', statuses)).toBe('Erledigt')
  })

  it('translates a status the workflow does not list', () => {
    expect(statusLabel(t, 'in_review', statuses)).toBe('In Prüfung')
  })

  it('joins two labels into a transition label', () => {
    expect(transitionLabel(t, 'in_progress', 'done', statuses)).toBe('Implement → Erledigt')
  })
})

// Every source file except this module, as text.
const sources = import.meta.glob<string>(['../**/*.{ts,tsx}', '!./workflowStatus.ts', '!../**/*.test.ts'], {
  eager: true,
  query: '?raw',
  import: 'default',
})

describe('status labels', () => {
  it('reads the sources', () => {
    expect(Object.keys(sources).length).toBeGreaterThan(50)
  })

  it('come only from statusText or statusLabel', () => {
    // A direct t(`workitems.statuses.${…}`) lets the translation beat a workflow's own display name.
    const offenders = Object.entries(sources)
      .filter(([, text]) => text.includes('workitems.statuses.${'))
      .map(([path]) => path)
    expect(offenders).toEqual([])
  })
})
