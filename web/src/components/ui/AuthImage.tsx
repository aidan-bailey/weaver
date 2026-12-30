import { useState, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { getToken } from '@/api/client'

interface AuthImageProps extends React.ImgHTMLAttributes<HTMLImageElement> {
  src?: string
  /**
   * Called with the answer's status when the image can't be fetched, 0 for no answer. Pass a function that stays the
   * same between renders (a state setter): a new one fetches the image again.
   */
  onFetchFailed?: (status: number) => void
}

/**
 * Image component that fetches images with the JWT Authorization header.
 * Used for attachment images rendered inside markdown, where browser <img> tags
 * cannot include auth headers on their own.
 */
export function AuthImage({ src, alt, onFetchFailed, ...props }: AuthImageProps) {
  const { t } = useTranslation()
  const [blobUrl, setBlobUrl] = useState<string | null>(null)
  const [error, setError] = useState(false)

  const isAuthUrl = src?.startsWith('/api/v1/')

  useEffect(() => {
    if (!src || !isAuthUrl) return

    let revoked = false
    let status = 0
    const token = getToken()

    fetch(src, {
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    })
      .then((res) => {
        status = res.status
        if (!res.ok) throw new Error(`HTTP ${res.status}`)
        return res.blob()
      })
      .then((blob) => {
        if (revoked) return
        setBlobUrl(URL.createObjectURL(blob))
      })
      .catch(() => {
        if (revoked) return
        setError(true)
        onFetchFailed?.(status)
      })

    return () => {
      revoked = true
      setBlobUrl((prev) => {
        if (prev) URL.revokeObjectURL(prev)
        return null
      })
    }
  }, [src, isAuthUrl, onFetchFailed])

  if (!isAuthUrl) {
    return <img src={src} alt={alt} {...props} />
  }

  if (error) {
    return <span className="text-xs text-red-500">[{t('common.imageLoadFailed')}]</span>
  }

  if (!blobUrl) {
    return <span className="text-xs text-gray-400">{t('common.imageLoading')}</span>
  }

  return <img src={blobUrl} alt={alt} {...props} />
}
