import { describe, expect, it } from 'vitest'
import {
  ASSISTANT_EFFORTS,
  TEMP_CHAT_DEFAULT_EFFORT,
  TEMP_CHAT_DEFAULT_MODEL,
  effectiveModelSettings,
  effectiveTempModelSettings,
  effortDefaultLabel,
  modelSave,
} from './assistantModel'

describe('effectiveModelSettings', () => {
  it('prefers the admin settings over the runner defaults', () => {
    expect(effectiveModelSettings({ model: 'opus', effort: 'medium', model_setting: 'sonnet', effort_setting: 'high' })).toEqual({
      model: 'sonnet',
      effort: 'high',
    })
  })

  it('falls back to the runner per field', () => {
    expect(effectiveModelSettings({ model: 'opus', effort: 'medium' })).toEqual({ model: 'opus', effort: 'medium' })
    expect(effectiveModelSettings({ model: 'opus', effort: 'medium', effort_setting: 'max' })).toEqual({ model: 'opus', effort: 'max' })
  })

  it('is empty where neither is known (the runner is unreachable)', () => {
    expect(effectiveModelSettings({ effort_setting: 'max' })).toEqual({ model: '', effort: 'max' })
    expect(effectiveModelSettings({})).toEqual({ model: '', effort: '' })
  })
})

describe('modelSave', () => {
  it('saves the trimmed text', () => {
    expect(modelSave(' sonnet ', '')).toEqual({ kind: 'set', value: 'sonnet' })
    expect(modelSave('claude-opus-5-5', 'sonnet')).toEqual({ kind: 'set', value: 'claude-opus-5-5' })
  })

  it('does nothing when the text matches what is stored', () => {
    expect(modelSave('sonnet', 'sonnet')).toEqual({ kind: 'none' })
    expect(modelSave(' sonnet ', 'sonnet')).toEqual({ kind: 'none' })
    expect(modelSave('', '')).toEqual({ kind: 'none' })
  })

  it('deletes the setting when the field is emptied', () => {
    expect(modelSave('  ', 'sonnet')).toEqual({ kind: 'delete' })
    expect(modelSave('', 'sonnet')).toEqual({ kind: 'delete' })
  })
})

describe('ASSISTANT_EFFORTS', () => {
  it('lists the runner levels in order', () => {
    expect(ASSISTANT_EFFORTS).toEqual(['low', 'medium', 'high', 'xhigh', 'max'])
  })
})

describe('effortDefaultLabel', () => {
  it("names the runner's effort in the Default option", () => {
    expect(effortDefaultLabel('medium')).toEqual({ key: 'assistant.effortDefault', params: { effort: 'medium' } })
  })

  it('reads plain Default when the runner reported no effort (unreachable)', () => {
    expect(effortDefaultLabel(undefined)).toEqual({ key: 'assistant.effortDefaultUnknown' })
    expect(effortDefaultLabel('')).toEqual({ key: 'assistant.effortDefaultUnknown' })
  })
})

describe('effectiveTempModelSettings', () => {
  it('is sonnet at high when neither temp setting is set', () => {
    expect(effectiveTempModelSettings({})).toEqual({ model: 'sonnet', effort: 'high' })
    expect([TEMP_CHAT_DEFAULT_MODEL, TEMP_CHAT_DEFAULT_EFFORT]).toEqual(['sonnet', 'high'])
  })

  it('uses the temp settings when set', () => {
    expect(effectiveTempModelSettings({ temp_model_setting: 'haiku', temp_effort_setting: 'max' })).toEqual({ model: 'haiku', effort: 'max' })
  })

  it('falls back per field', () => {
    expect(effectiveTempModelSettings({ temp_effort_setting: 'low' })).toEqual({ model: 'sonnet', effort: 'low' })
  })
})
