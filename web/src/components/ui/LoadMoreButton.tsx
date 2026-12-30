import { useTranslation } from 'react-i18next'
import { Button } from './Button'

/**
 * The button under a list that has another page. While `loading` it looks disabled and ignores clicks, but isn't
 * `disabled`: the browser takes the focus from a disabled button and doesn't give it back, so a keyboard would lose its
 * place at each page.
 */
export function LoadMoreButton({ loading, onClick }: { loading: boolean; onClick: () => void }) {
  const { t } = useTranslation()
  return (
    <Button
      variant="secondary"
      aria-disabled={loading}
      className={loading ? 'cursor-not-allowed opacity-50' : ''}
      onClick={() => { if (!loading) onClick() }}
    >
      {t('common.loadMore')}
    </Button>
  )
}
