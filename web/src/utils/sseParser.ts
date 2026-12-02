export interface SSEFrame {
  id?: string
  event: string
  data: string
}

/**
 * Returns a feed function for a text/event-stream body: it buffers chunks,
 * splits them into frames at blank lines (LF or CRLF) and calls onEvent for
 * each frame that carries data. Comment lines (":" first, such as pings) and
 * frames without data are skipped.
 */
export function createSSEParser(onEvent: (e: SSEFrame) => void): (chunk: string) => void {
  let buffer = ''
  let id: string | undefined
  let event = ''
  let data: string[] = []

  const dispatch = () => {
    if (data.length > 0) {
      const frame: SSEFrame = { event: event || 'message', data: data.join('\n') }
      if (id !== undefined) frame.id = id
      onEvent(frame)
    }
    id = undefined
    event = ''
    data = []
  }

  const line = (l: string) => {
    if (l === '') {
      dispatch()
      return
    }
    if (l.startsWith(':')) return
    const colon = l.indexOf(':')
    const field = colon === -1 ? l : l.slice(0, colon)
    let value = colon === -1 ? '' : l.slice(colon + 1)
    if (value.startsWith(' ')) value = value.slice(1)
    if (field === 'data') data.push(value)
    else if (field === 'event') event = value
    else if (field === 'id') id = value
  }

  return (chunk: string) => {
    buffer += chunk
    let nl = buffer.indexOf('\n')
    while (nl !== -1) {
      let l = buffer.slice(0, nl)
      if (l.endsWith('\r')) l = l.slice(0, -1)
      buffer = buffer.slice(nl + 1)
      line(l)
      nl = buffer.indexOf('\n')
    }
  }
}
