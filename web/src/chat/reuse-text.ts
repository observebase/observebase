import { useImperativeHandle, type RefObject } from "react"

import type { ComposerModel } from "@/conversation/use-composer"

export type ReuseText = (text: string) => void

export function useReuseText(
  reuse: RefObject<ReuseText | null> | undefined,
  model: ComposerModel
) {
  useImperativeHandle(reuse, () => (text: string) => {
    const typed = model.text.trim()
    if (text !== "") {
      model.replaceText(typed === "" ? text : `${typed}\n${text}`)
    }
    requestAnimationFrame(() => {
      const field = model.field.current
      if (field === null) return
      field.focus()
      field.setSelectionRange(field.value.length, field.value.length)
    })
  })
}
