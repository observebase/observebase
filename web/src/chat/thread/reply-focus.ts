import { useEffect } from "react"
import { create } from "zustand"

import { keepFocusThroughPaneSwitch } from "@/components/dock/dock-focus"
import type { TextFieldRef } from "@/message-field/text-field"

const useReplyFocus = create<{ threadId: string | null }>()(() => ({
  threadId: null,
}))

export function focusReplyIn(threadId: string): void {
  keepFocusThroughPaneSwitch()
  useReplyFocus.setState({ threadId })
}

export function isReplyWantedIn(threadId: string): boolean {
  return useReplyFocus.getState().threadId === threadId
}

export function useFocusReply(threadId: string, field: TextFieldRef): void {
  const wanted = useReplyFocus((state) => state.threadId === threadId)
  useEffect(() => {
    if (!wanted) return
    field.current?.focus()
    useReplyFocus.setState({ threadId: null })
  }, [wanted, field])
}
