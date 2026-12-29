import { useEffect, useEffectEvent } from "react"
import { create } from "zustand"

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
