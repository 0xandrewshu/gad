import { useEffect, useRef } from 'react'

/** The value of the last render, for what runs after an await and mustn't work from the one it started with. */
export function useLatest<T>(value: T) {
  const ref = useRef(value)
  useEffect(() => {
    ref.current = value
  })
  return ref
}
