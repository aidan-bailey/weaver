import { useCallback, useEffect, useRef, useState } from 'react'
import { Tooltip } from './Tooltip'

/** A name that ends in dots where its box is too narrow, with the whole name in a tooltip only then. */
export function TruncatedName({ name, className = '' }: { name: string; className?: string }) {
  const ref = useRef<HTMLSpanElement>(null)
  const [isTruncated, setIsTruncated] = useState(false)

  const checkTruncation = useCallback(() => {
    const el = ref.current
    if (el) setIsTruncated(el.scrollWidth > el.clientWidth)
  }, [])

  useEffect(() => {
    checkTruncation()
  }, [name, checkTruncation])

  // `dir="auto"`: on an Arabic page the dots would otherwise replace a Latin name's beginning. `w-fit` keeps the name
  // at the page's own side.
  const span = (
    <span ref={ref} dir="auto" className={`block w-fit max-w-full truncate ${className}`} onMouseEnter={checkTruncation}>
      {name}
    </span>
  )

  if (isTruncated) {
    return <Tooltip content={name} className="flex min-w-0">{span}</Tooltip>
  }
  return span
}
