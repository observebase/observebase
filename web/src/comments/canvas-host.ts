import { createContext, useContext } from "react"

import type { ChatListFilters } from "@/api/keys"
import type { GateInput } from "@/conversation/delivery"
import type { SpotTarget } from "@/conversation/send-plan"
import type { Anchor } from "@/panels/anchors"

export type CanvasSubject = { kind: "dashboard" | "observation"; id: string }

type AskChat = {
  chatId: string | null
  select: (chatId: string) => void
}

export type CanvasHost = {
  subject: CanvasSubject
  gate: GateInput
  chat: AskChat
  openThread?: ((threadId: string) => void) | undefined
  showPosted?: (() => void) | undefined
  onlyYou?: boolean | undefined
}

const CanvasHostContext = createContext<CanvasHost | null>(null)

const PanelZoneContext = createContext<string | undefined>(undefined)

export const PanelZoneProvider = PanelZoneContext.Provider

export function usePanelZone(): string | undefined {
  return useContext(PanelZoneContext)
}

export const CanvasHostProvider = CanvasHostContext.Provider

export function useCanvasHost(): CanvasHost | null {
  return useContext(CanvasHostContext)
}

type Placed = { panel_id?: string | null; block_id?: string | null }

export function blockSurfaceId(blockId: string): string {
  return `block:${blockId}`
}

export function ownerOf(subject: CanvasSubject, row: Placed): string | null {
  return (subject.kind === "dashboard" ? row.panel_id : row.block_id) ?? null
}

export function sitsOn(
  subject: CanvasSubject,
  ownerId: string,
  row: Placed
): boolean {
  return ownerOf(subject, row) === ownerId
}

type About = { dashboard_id: string | null; observation_id: string | null }

export function isAbout(chat: About, subject: CanvasSubject): boolean {
  return subject.kind === "dashboard"
    ? chat.dashboard_id === subject.id
    : chat.observation_id === subject.id
}

type Asked = { observation_id: string | null; trigger: string }

export function isPrivateAsk(request: Asked): boolean {
  return request.observation_id === null && request.trigger === "user"
}

export function spotTarget(
  subject: CanvasSubject,
  ownerId: string,
  anchor: Anchor | null
): SpotTarget {
  const at = anchor === null ? {} : { anchor }
  return subject.kind === "dashboard"
    ? { panelId: ownerId, ...at }
    : { blockId: ownerId, ...at }
}

export function askedHere(subject: CanvasSubject): ChatListFilters {
  return subject.kind === "dashboard"
    ? { dashboardId: subject.id, anchored: true }
    : { observationId: subject.id, anchored: true }
}
