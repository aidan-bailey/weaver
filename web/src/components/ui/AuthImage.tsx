import { useState, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { getToken } from '@/api/client'
import { blobWithin } from '@/utils/blobWithin'

/** Why an image could not be fetched: the API no longer has it, it is over `maxBytes`, or anything else. */
export type ImageFailure = 'missing' | 'too_large' | 'other'

interface AuthImageProps extends React.ImgHTMLAttributes<HTMLImageElement> {
  src?: string
  /**
   * Called when the image can't be fetched. Pass a function that stays the same between renders (a state setter): a
   * new one fetches the image again.
   */
  onFetchFailed?: (why: ImageFailure) => void
  /** The most the image may weigh: the download of a larger one is stopped, and it fails. */
  maxBytes?: number
}

/**
 * Image component that fetches images with the JWT Authorization header.
 * Used for attachment images rendered inside markdown, where browser <img> tags
 * cannot include auth headers on their own.
 */
export function AuthImage({ src, alt, onFetchFailed, maxBytes, ...props }: AuthImageProps) {
  const { t } = useTranslation()
  const [blobUrl, setBlobUrl] = useState<string | null>(null)
  const [error, setError] = useState(false)

  const isAuthUrl = src?.startsWith('/api/v1/')

  useEffect(() => {
    if (!src || !isAuthUrl) return

    let revoked = false
    let why: ImageFailure = 'other'
    const token = getToken()

    fetch(src, {
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    })
      .then((res) => {
        if (res.status === 404) why = 'missing'
        if (!res.ok) throw new Error(`HTTP ${res.status}`)
        return maxBytes === undefined ? res.blob() : blobWithin(res, maxBytes)
      })
      .then((blob) => {
        if (revoked) return
        if (blob === null) {
          why = 'too_large'
          throw new Error('image over its limit')
        }
        setBlobUrl(URL.createObjectURL(blob))
      })
      .catch(() => {
        if (revoked) return
        setError(true)
        onFetchFailed?.(why)
      })

    return () => {
      revoked = true
      setBlobUrl((prev) => {
        if (prev) URL.revokeObjectURL(prev)
        return null
      })
    }
  }, [src, isAuthUrl, onFetchFailed, maxBytes])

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
