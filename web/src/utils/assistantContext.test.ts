import { describe, expect, it } from 'vitest'
import { contextLabel, pageContextFromLocation } from './assistantContext'

const id = '0190a0a0-0000-7000-8000-000000000001'

describe('pageContextFromLocation', () => {
  it('reads a work item page', () => {
    const pc = pageContextFromLocation('/acme/projects/TF/items/141', '', {})
    expect(pc).toEqual({ namespace: 'acme', project_key: 'TF', page: 'item', item_number: 141, path: '/acme/projects/TF/items/141' })
    expect(contextLabel(pc)).toBe('TF-141 · acme')
  })

  it('maps the d segment to the default namespace slug', () => {
    expect(pageContextFromLocation('/d/projects/TF/items/2', '', {})?.namespace).toBe('default')
  })

  it('reads the board view and its filters', () => {
    const pc = pageContextFromLocation('/acme/projects/TF/items', '?view=board&status=open,done&q=login', {})
    expect(pc?.page).toBe('board')
    expect(pc?.filters).toEqual({ status: ['open', 'done'], view: ['board'], q: ['login'] })
    expect(contextLabel(pc)).toBe('TF board')
  })

  it('reads the complexity filter', () => {
    const pc = pageContextFromLocation('/acme/projects/TF/items', '?complexity=high,none', {})
    expect(pc?.filters).toEqual({ complexity: ['high', 'none'] })
  })

  it('reads the list with a saved search', () => {
    const pc = pageContextFromLocation('/acme/projects/TF/items', '', { savedSearchId: id })
    expect(pc?.page).toBe('items')
    expect(pc?.saved_search_id).toBe(id)
    expect(pc?.filters).toBeUndefined()
    expect(contextLabel(pc)).toBe('TF items')
  })

  it('reads milestone, queue, settings and overview pages', () => {
    expect(pageContextFromLocation(`/acme/projects/TF/milestones/${id}`, '', {})).toMatchObject({ page: 'milestone', milestone_id: id })
    expect(pageContextFromLocation('/acme/projects/TF/milestones', '', {})?.page).toBe('milestones')
    const queue = pageContextFromLocation(`/acme/projects/TF/queues/${id}/items`, '', {})
    expect(queue).toMatchObject({ page: 'queue', queue_id: id })
    expect(contextLabel(queue)).toBe('TF · queue')
    expect(pageContextFromLocation('/acme/projects/TF/queues', '', {})?.page).toBe('queues')
    expect(contextLabel(pageContextFromLocation(`/acme/projects/TF/milestones/${id}`, '', {}))).toBe('TF · milestone')
    expect(contextLabel(pageContextFromLocation('/acme/projects/TF/settings', '', {}))).toBe('TF settings')
    const overview = pageContextFromLocation('/acme/projects/TF', '', {})
    expect(overview?.page).toBe('overview')
    expect(contextLabel(overview)).toBe('TF')
    expect(pageContextFromLocation('/acme/projects/TF/workflows', '', {})?.page).toBe('other')
  })

  it('treats admin, user and preferences pages as other with no label', () => {
    const pc = pageContextFromLocation('/admin/integrations', '', {})
    expect(pc).toEqual({ page: 'other', path: '/admin/integrations' })
    expect(contextLabel(pc)).toBeNull()
    expect(pageContextFromLocation('/preferences/appearance', '', {})).toEqual({ page: 'other', path: '/preferences/appearance' })
  })

  it('recognises the admin workflow actions page', () => {
    const id = '0190a0a0-0000-7000-8000-000000000001'
    const path = `/admin/workflows/${id}/actions`
    const pc = pageContextFromLocation(path, '', {})
    expect(pc).toEqual({ page: 'workflow_actions', workflow_id: id, path })
    expect(contextLabel(pc)).toBeNull()
  })

  it('treats other admin workflow pages as other', () => {
    const id = '0190a0a0-0000-7000-8000-000000000001'
    expect(pageContextFromLocation('/admin/workflows', '', {})).toEqual({ page: 'other', path: '/admin/workflows' })
    const deep = `/admin/workflows/${id}/actions/more`
    expect(pageContextFromLocation(deep, '', {})).toEqual({ page: 'other', path: deep })
  })

  it('keeps the namespace on other namespace pages', () => {
    expect(pageContextFromLocation('/acme/projects', '', {})).toEqual({ namespace: 'acme', page: 'other', path: '/acme/projects' })
  })
})
