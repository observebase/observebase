import { useEffect } from "react"
import { useRouter } from "@tanstack/react-router"

import { isRecord } from "@/lib/parse"

function entryKey(state: unknown): string | undefined {
  if (!isRecord(state)) return undefined
  const key = state.__TSR_key
  return typeof key === "string" ? key : undefined
}

const documentEntry = entryKey(window.history.state)
let checked = false

export function withoutEditor(href: string): string {
  const url = new URL(href, "http://x")
  url.searchParams.delete("panel")
  url.searchParams.delete("edit")
  return `${url.pathname}${url.search}${url.hash}`
}

export function useEditorEntryInDocument() {
  const router = useRouter()
  useEffect(() => {
    if (checked) return
    checked = true
    const { href, state } = router.history.location
    if (documentEntry === undefined || state.__TSR_key !== documentEntry) {
      return
    }
    router.history.replace(withoutEditor(href), state, { ignoreBlocker: true })
    window.setTimeout(
      () => router.history.push(href, undefined, { ignoreBlocker: true }),
      0
    )
  }, [router])
}
