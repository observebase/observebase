import { createContext, useContext } from "react"

import type { Answer } from "@/answers/queries"
import type { Panel } from "@/spec"

import type { EvidencePin } from "./pin-queries"
import { useRailStore } from "./rail-store"

export type RunEvidence = {
  requestId: string
  finding: Answer
  panels: readonly Panel[]
}

export const RunEvidenceContext = createContext<RunEvidence | null>(null)

export type RailRoute = {
  routed: boolean
  pick: (runId: string, evidenceId: string) => void
}

export const EvidenceRailContext = createContext<RailRoute | null>(null)

export type ChatPins = {
  chatId: string
  pins: readonly EvidencePin[]
  canPin: boolean
  zone: string
  ask: ((prompt: string) => Promise<boolean>) | null
}

export const ChatPinsContext = createContext<ChatPins | null>(null)

export type RailDiff = { requestId: string; header: string }

export type RailSlot = {
  target: HTMLElement | null
  shown: string | null
  register: (diff: RailDiff) => () => void
}

export const RailSlotContext = createContext<RailSlot | null>(null)

export function useChatPins(): ChatPins | null {
  return useContext(ChatPinsContext)
}

export function useEvidenceZone(): string | undefined {
  return useChatPins()?.zone
}

export function useRailRoute(): RailRoute | null {
  const rail = useContext(EvidenceRailContext)
  return rail?.routed === true ? rail : null
}

export function useEvidenceInRail(requestId: string): boolean {
  const run = useContext(RunEvidenceContext)
  return useRailRoute() !== null && run?.requestId === requestId
}

export function useRailPicked(runId: string): string | null {
  return useRailStore((state) =>
    state.picked?.runId === runId ? state.picked.evidenceId : null
  )
}

export function useEvidenceTarget(
  selected: string | null,
  onPick: (evidenceId: string) => void
): { selected: string | null; onPick: (evidenceId: string) => void } {
  const run = useContext(RunEvidenceContext)
  const rail = useRailRoute()
  const picked = useRailPicked(run?.requestId ?? "")
  if (run === null || rail === null) return { selected, onPick }
  return {
    selected: picked,
    onPick: (evidenceId) => rail.pick(run.requestId, evidenceId),
  }
}
