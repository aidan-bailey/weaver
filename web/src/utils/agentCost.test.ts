import { describe, it, expect } from 'vitest'
import type { AgentSessionUsage } from '@/api/agentSessions'
import { agentCostDetails, agentCostText, planShare } from './agentCost'

const t = (key: string, opts?: Record<string, unknown>) => (opts ? `${key}${JSON.stringify(opts)}` : key)
const fmt = (iso: string) => `<${iso}>`

function usage(over: Partial<AgentSessionUsage> = {}): AgentSessionUsage {
  return {
    account: 'default',
    usd: 10.4,
    usd_thinking: 1.4,
    unpriced: ['x-model'],
    tokens: { input: 150000, output: 60000, cache_read: 9700000, cache_write: 450000, thinking: 40000 },
    by_model: [
      { model: 'claude-opus-5-5', usd: 9.6, usd_thinking: 1.35, input: 100000, output: 40000, cache_read: 9000000, cache_write: 400000, thinking: 30000 },
      { model: 'x-model', usd: null, usd_thinking: null, input: 50000, output: 20000, cache_read: 700000, cache_write: 50000, thinking: 10000 },
    ],
    plan: { five_hour: 31.2, seven_day: 0.4 },
    at: '2026-12-10T14:02:00Z',
    ...over,
  }
}

describe('planShare', () => {
  it('rounds to a whole percent, with floors for the small values', () => {
    expect(planShare(0)).toBe('0%')
    expect(planShare(0.4)).toBe('<1%')
    expect(planShare(31.2)).toBe('31%')
    expect(planShare(140)).toBe('140%')
  })
})

describe('agentCostText', () => {
  it('shows a dash when loom reported no figures', () => {
    expect(agentCostText(null, t, 'en')).toBe('—')
  })
  it('shows the headline and the five-hour share', () => {
    expect(agentCostText(usage(), t, 'en')).toBe('$11.80 · agent.cost.plan5h{"share":"31%"}')
  })
  it('shows only the headline without a plan block', () => {
    expect(agentCostText(usage({ plan: null }), t, 'en')).toBe('$11.80')
  })
  it('shows only the headline when the five-hour window is unknown', () => {
    expect(agentCostText(usage({ plan: { five_hour: null, seven_day: 3 } }), t, 'en')).toBe('$11.80')
  })
  it('says unpriced when every model is unpriced', () => {
    expect(agentCostText(usage({ usd: 0, usd_thinking: 0, unpriced: ['x'] }), t, 'en')).toBe('agent.cost.unpriced')
  })
  it('shows a real zero for a priced session that has spent nothing yet', () => {
    expect(agentCostText(usage({ usd: 0, usd_thinking: 0, unpriced: [], plan: null }), t, 'en')).toBe('$0.00')
  })
  it('formats the dollars for the locale', () => {
    expect(agentCostText(usage(), t, 'de')).toContain('11,80')
  })
})

describe('agentCostDetails', () => {
  it('lists the headline, split, plan shares, account, tokens, models and time in order', () => {
    expect(agentCostDetails(usage(), t, 'en', fmt).split('\n')).toEqual([
      'agent.cost.detail.headline{"usd":"$11.80"}',
      'agent.cost.detail.split{"logged":"$10.40","thinking":"$1.40"}',
      'agent.cost.detail.plan5h{"share":"31%"}',
      'agent.cost.detail.plan7d{"share":"<1%"}',
      'agent.cost.detail.account{"account":"default"}',
      'agent.cost.detail.tokens{"input":"150K","output":"60K","cacheRead":"9.7M","cacheWrite":"450K","thinking":"40K"}',
      'agent.cost.detail.model{"model":"claude-opus-5-5","usd":"$10.95"} · agent.cost.detail.modelTokens{"input":"100K","output":"40K","cacheRead":"9M","cacheWrite":"400K","thinking":"30K"}',
      'agent.cost.detail.modelUnpriced{"model":"x-model"} · agent.cost.detail.modelTokens{"input":"50K","output":"20K","cacheRead":"700K","cacheWrite":"50K","thinking":"10K"}',
      'agent.cost.detail.at{"when":"<2026-12-10T14:02:00Z>"}',
    ])
  })
  it('leaves out the weekly share when loom reported none', () => {
    const lines = agentCostDetails(usage({ plan: { five_hour: 31.2, seven_day: null } }), t, 'en', fmt).split('\n')
    expect(lines.some((l) => l.startsWith('agent.cost.detail.plan7d'))).toBe(false)
    expect(lines.some((l) => l.startsWith('agent.cost.detail.plan5h'))).toBe(true)
  })
  it('leaves out both plan lines without a plan block', () => {
    const lines = agentCostDetails(usage({ plan: null }), t, 'en', fmt).split('\n')
    expect(lines.some((l) => l.startsWith('agent.cost.detail.plan'))).toBe(false)
  })
})
