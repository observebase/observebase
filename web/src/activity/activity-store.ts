import { useEffect, useSyncExternalStore } from "react"
import type { QueryClient } from "@tanstack/react-query"
import { create } from "zustand"
import { persist } from "zustand/middleware"

import {
  chatPaneStacked,
  clampWidth,
  dashboardActivityOpens,
  editWidth,
  isStacked,
} from "@/components/dock/card-width"
import {
  dashboardColumnMin,
  rememberedWidth,
  rightPanelBounds,
  rightPanelMin,
  rightPanelWidth,
} from "@/components/dock/panel-width"
import { ApiError } from "@/api/errors"
import { useChat, type Chat } from "@/chat/chats-queries"
import { isRecord } from "@/lib/parse"
import { sidebarCollapsedWidth } from "@/shell/sidebar-width"

const storageKey = "observebase-activity"

export const dashboardPanelKind = "dashboard"

const composerFocusWindowMs = 10_000

type Persisted = {
  open: boolean
}

type ActivityState = Persisted & {
  openings: number
  chats: Record<string, string>
  drafts: Record<string, string>
  targets: Record<string, string | null>
  focusUntil: number
  setOpen: (open: boolean) => void
  setChat: (dashboardId: string, chatId: string) => void
  forgetChat: (dashboardId: string, chatId: string) => void
  forgetChats: () => void
  setDraft: (dashboardId: string, text: string) => void
  setTarget: (dashboardId: string, panelId: string | null) => void
  requestComposerFocus: () => void
  composerFocused: () => void
}

function sanitize(saved: unknown, current: ActivityState): ActivityState {
  if (!isRecord(saved)) return current
  return {
    ...current,
    open:
      typeof saved.open === "boolean" &&
      dashboardActivityOpens(window.innerWidth)
        ? saved.open
        : current.open,
  }
}

export const useActivityStore = create<ActivityState>()(
  persist(
    (set) => ({
      open: dashboardActivityOpens(window.innerWidth),
      openings: 0,
      chats: {},
      drafts: {},
      targets: {},
      focusUntil: 0,
      setOpen: (open) =>
        set((state) =>
          open ? { open, openings: state.openings + 1 } : { open }
        ),
      setChat: (dashboardId, chatId) =>
        set((state) =>
          state.chats[dashboardId] === chatId
            ? state
            : { chats: { ...state.chats, [dashboardId]: chatId } }
        ),
      forgetChat: (dashboardId, chatId) =>
        set((state) =>
          state.chats[dashboardId] === chatId
            ? {
                chats: Object.fromEntries(
                  Object.entries(state.chats).filter(
                    ([id]) => id !== dashboardId
                  )
                ),
              }
            : state
        ),
      forgetChats: () => set({ chats: {} }),
      setDraft: (dashboardId, text) =>
        set((state) => ({ drafts: { ...state.drafts, [dashboardId]: text } })),
      setTarget: (dashboardId, panelId) =>
        set((state) => ({
          targets: { ...state.targets, [dashboardId]: panelId },
        })),
      requestComposerFocus: () =>
        set({ focusUntil: Date.now() + composerFocusWindowMs }),
      composerFocused: () => set({ focusUntil: 0 }),
    }),
    {
      name: storageKey,
      partialize: ({ open }) => ({ open }),
      merge: sanitize,
    }
  )
)

export function useComposerFocusWanted(): boolean {
  return useActivityStore((state) => state.focusUntil > Date.now())
}

export function useDraft(dashboardId: string): string {
  return useActivityStore((state) =>
    Object.hasOwn(state.drafts, dashboardId)
      ? (state.drafts[dashboardId] ?? "")
      : ""
  )
}

export function useStoredTarget(dashboardId: string): string | null {
  return useActivityStore((state) =>
    Object.hasOwn(state.targets, dashboardId)
      ? (state.targets[dashboardId] ?? null)
      : null
  )
}

function postedText(variables: unknown): string | undefined {
  if (typeof variables !== "object" || variables === null) return undefined
  if ("parentId" in variables || "commentId" in variables) return undefined
  if ("body" in variables && typeof variables.body === "string") {
    return variables.body
  }
  if ("prompt" in variables && typeof variables.prompt === "string") {
    return variables.prompt
  }
  return undefined
}

function postedDashboardId(key: readonly unknown[] | undefined) {
  if (key?.length !== 3 || key[0] !== "dashboards" || key[2] !== "posts") {
    return undefined
  }
  return typeof key[1] === "string" ? key[1] : undefined
}

export function watchPostedDrafts(queryClient: QueryClient) {
  return queryClient.getMutationCache().subscribe((event) => {
    if (event.type !== "updated" || event.action.type !== "success") return
    const dashboardId = postedDashboardId(event.mutation.options.mutationKey)
    const text = postedText(event.mutation.state.variables)
    if (dashboardId === undefined || text === undefined) return
    const { drafts, setDraft } = useActivityStore.getState()
    if (
      Object.hasOwn(drafts, dashboardId) &&
      drafts[dashboardId]?.trim() === text
    ) {
      setDraft(dashboardId, "")
    }
  })
}

function subscribeToResize(callback: () => void) {
  window.addEventListener("resize", callback)
  return () => window.removeEventListener("resize", callback)
}

export function useViewportWidth(): number {
  return useSyncExternalStore(
    subscribeToResize,
    () => window.innerWidth,
    () => 1280
  )
}

export function useActivityStacked(editing: boolean): boolean {
  return isStacked(editing ? editWidth.min : rightPanelMin, useViewportWidth())
}

export function useChatPaneStacked(): boolean {
  return chatPaneStacked(useViewportWidth())
}

export function useDashboardPanelWidth(): number {
  const viewport = useViewportWidth()
  const bounds = rightPanelBounds(
    rightPanelWidth,
    viewport - sidebarCollapsedWidth,
    dashboardColumnMin
  )
  return clampWidth(
    rememberedWidth(dashboardPanelKind, bounds),
    bounds,
    viewport
  )
}

export function unusableChat(
  error: unknown,
  chat: Chat | undefined,
  dashboardId: string
): boolean {
  if (error instanceof ApiError) {
    return error.status === 403 || error.status === 404
  }
  return (
    chat !== undefined && (chat.read_only || chat.dashboard_id !== dashboardId)
  )
}

export function useCurrentChat(
  dashboardId: string,
  addressChat: string | undefined
): string | undefined {
  const remembered = useActivityStore((state) => state.chats[dashboardId])
  const forgetChat = useActivityStore((state) => state.forgetChat)
  const checked = useChat(addressChat === undefined ? remembered : undefined)
  const unusable =
    remembered !== undefined &&
    unusableChat(checked.error, checked.data?.chat, dashboardId)
  useEffect(() => {
    if (unusable) forgetChat(dashboardId, remembered)
  }, [unusable, forgetChat, dashboardId, remembered])
  if (addressChat !== undefined) return addressChat
  return unusable ? undefined : remembered
}
