import { useCallback, useState } from 'react'
import { getToken } from '@/api/client'

/**
 * Saves a file that the API serves only to a signed-in reader. `failed` is the last one that didn't arrive: tell files
 * apart by its URL, since two can share a name.
 */
export function useFileDownload() {
  const [failed, setFailed] = useState<{ url: string; filename: string } | null>(null)
  const clearFailed = useCallback(() => setFailed(null), [])
  const download = useCallback(async (url: string, filename: string) => {
    setFailed(null)
    try {
      const token = getToken()
      const res = await fetch(url, { headers: token ? { Authorization: `Bearer ${token}` } : {} })
      if (!res.ok) throw new Error(`download answered ${res.status}`)
      const blobUrl = URL.createObjectURL(await res.blob())
      const a = document.createElement('a')
      a.href = blobUrl
      a.download = filename
      document.body.appendChild(a)
      a.click()
      a.remove()
      URL.revokeObjectURL(blobUrl)
    } catch {
      setFailed({ url, filename })
    }
  }, [])
  return { download, failed, clearFailed }
}
