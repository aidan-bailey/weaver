import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/Badge'
import { Tooltip } from '@/components/ui/Tooltip'
import { COMPLEXITIES, isComplexity } from '@/utils/complexity'

interface ComplexityBadgeProps {
  complexity: string | null | undefined
  /**
   * 'list' renders an equal-width badge (sized to the widest complexity label)
   * so the titles after it align across rows.
   */
  variant?: 'default' | 'list'
}

/**
 * A work item's complexity as filled bars and the level's name, one colour for
 * every level so it never reads as priority. Renders nothing when unset.
 */
export function ComplexityBadge({ complexity, variant = 'default' }: ComplexityBadgeProps) {
  const { t } = useTranslation()
  if (!isComplexity(complexity)) return null

  const filled = COMPLEXITIES.indexOf(complexity) + 1
  const bars = COMPLEXITIES.map((_, i) => (i < filled ? '▮' : '▯')).join('')
  const label = t(`workitems.complexities.${complexity}`)

  return (
    <Tooltip content={t('workitems.form.complexity')}>
      <Badge color="indigo">
        <span className="inline-flex items-center gap-1" data-testid="complexity-badge" data-complexity={complexity}>
          <span aria-hidden="true" className="tracking-tighter">{bars}</span>
          {variant === 'list' ? (
            <span className="inline-grid justify-items-center">
              {/* Invisible labels size every badge to the widest complexity label */}
              {COMPLEXITIES.map((c) => (
                <span key={c} aria-hidden="true" className="invisible col-start-1 row-start-1">
                  {t(`workitems.complexities.${c}`)}
                </span>
              ))}
              <span className="col-start-1 row-start-1">{label}</span>
            </span>
          ) : (
            <span>{label}</span>
          )}
        </span>
      </Badge>
    </Tooltip>
  )
}
