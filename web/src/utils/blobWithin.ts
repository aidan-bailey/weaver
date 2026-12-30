/**
 * The body of an answer, or null for one over `maxBytes`. That one is dropped as soon as it shows: by its
 * Content-Length before any of it is read, or, where a proxy left that out, once the limit is passed.
 */
export async function blobWithin(res: Response, maxBytes: number): Promise<Blob | null> {
  if (Number(res.headers.get('Content-Length')) > maxBytes) {
    await res.body?.cancel()
    return null
  }
  const reader = res.body?.getReader()
  const chunks: Uint8Array<ArrayBuffer>[] = []
  let size = 0
  for (let next = await reader?.read(); next && !next.done; next = await reader?.read()) {
    size += next.value.byteLength
    if (size > maxBytes) {
      await reader?.cancel()
      return null
    }
    chunks.push(next.value)
  }
  return new Blob(chunks, { type: res.headers.get('Content-Type') ?? '' })
}
