import type { AgentSessionUsage, AgentTokenCounts } from '@/api/agentSessions'

type Translate = (key: string, opts?: Record<string, unknown>) => string

/** A plan share in whole percent: '<1%' above 0 and below 1, '0%' at 0. It may exceed 100. */
export function planShare(points: number): string {
  if (points === 0) return '0%'
  if (points > 0 && points < 1) return '<1%'
  return `${Math.round(points)}%`
}

function dollars(locale: string, usd: number): string {
  return new Intl.NumberFormat(locale, { style: 'currency', currency: 'USD' }).format(usd)
}

function tokens(locale: string, n: number): string {
  return new Intl.NumberFormat(locale, { notation: 'compact', maximumFractionDigits: 1 }).format(n)
}

function tokenFigures(locale: string, n: AgentTokenCounts): Record<string, string> {
  return {
    input: tokens(locale, n.input),
    output: tokens(locale, n.output),
    cacheRead: tokens(locale, n.cache_read),
    cacheWrite: tokens(locale, n.cache_write),
    thinking: tokens(locale, n.thinking),
  }
}

/** The cost cell: the headline dollars, then the five-hour plan share when loom reported one; '—' without figures. */
export function agentCostText(usage: AgentSessionUsage | null, t: Translate, locale: string): string {
  if (!usage) return '—'
  const headline = usage.usd + usage.usd_thinking
  if (headline === 0 && usage.unpriced.length > 0) return t('agent.cost.unpriced')
  const text = dollars(locale, headline)
  const five = usage.plan?.five_hour
  return five != null ? `${text} · ${t('agent.cost.plan5h', { share: planShare(five) })}` : text
}

/** The cost cell's hover: one line per figure, newline-joined. */
export function agentCostDetails(usage: AgentSessionUsage, t: Translate, locale: string, formatTime: (iso: string) => string): string {
  const lines = [
    t('agent.cost.detail.headline', { usd: dollars(locale, usage.usd + usage.usd_thinking) }),
    t('agent.cost.detail.split', { logged: dollars(locale, usage.usd), thinking: dollars(locale, usage.usd_thinking) }),
  ]
  if (usage.plan?.five_hour != null) lines.push(t('agent.cost.detail.plan5h', { share: planShare(usage.plan.five_hour) }))
  if (usage.plan?.seven_day != null) lines.push(t('agent.cost.detail.plan7d', { share: planShare(usage.plan.seven_day) }))
  lines.push(
    t('agent.cost.detail.account', { account: usage.account }),
    t('agent.cost.detail.tokens', tokenFigures(locale, usage.tokens)),
  )
  for (const m of usage.by_model) {
    const priced =
      m.usd == null
        ? t('agent.cost.detail.modelUnpriced', { model: m.model })
        : t('agent.cost.detail.model', { model: m.model, usd: dollars(locale, m.usd + (m.usd_thinking ?? 0)) })
    lines.push(`${priced} · ${t('agent.cost.detail.modelTokens', tokenFigures(locale, m))}`)
  }
  lines.push(t('agent.cost.detail.at', { when: formatTime(usage.at) }))
  return lines.join('\n')
}
