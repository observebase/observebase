import { useEffect, useEffectEvent } from "react"
import { create } from "zustand"

import { announcePaneOpening } from "@/components/dock/dock-focus"

type ThreadListState = {
  chatId: string | null
  closeThread: (() => void) | null
  setOpenIn: (chatId: string | null) => void
}

export const useThreadList = create<ThreadListState>()((set) => ({
  chatId: null,
  closeThread: null,
  setOpenIn: (chatId) => set({ chatId }),
}))

export function useThreadsToggle(chatId: string) {
  const closeThread = useThreadList((state) => state.closeThread)
  const listed = useThreadList((state) => state.chatId === chatId)
  const setOpenIn = useThreadList((state) => state.setOpenIn)
  const open = listed && closeThread === null
  return {
    open,
    toggle: () => {
      announcePaneOpening()
      closeThread?.()
      setOpenIn(open ? null : chatId)
    },
  }
}

export function closeThreadList(): void {
  useThreadList.getState().setOpenIn(null)
}

export function useThreadListOf(chatId: string | undefined | null): boolean {
  return useThreadList((state) => chatId != null && state.chatId === chatId)
}

export function useIsThreadListOpen(): boolean {
  return useThreadList((state) => state.chatId !== null)
}

export function useThreadListEndsWith(place: string): void {
  useEffect(() => closeThreadList, [place])
}

export function useCoversThreadList(onClose: () => void): void {
  const close = useEffectEvent(onClose)
  useEffect(() => {
    useThreadList.setState({ closeThread: () => close() })
    return () => useThreadList.setState({ closeThread: null })
  }, [])
}
