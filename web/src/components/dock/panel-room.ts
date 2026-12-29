import { useSyncExternalStore } from "react"

import { dashboardColumnMin } from "./panel-width"

export type RoomClaim = {
  id: string
  min: number
  wanted: number
  kind?: string
}

export function pageAndPanelsFit(
  room: number,
  panelMins: readonly number[]
): boolean {
  return (
    room >= panelMins.reduce((total, min) => total + min, dashboardColumnMin)
  )
}

function leftForOne(
  area: number,
  others: readonly Pick<RoomClaim, "min">[]
): number {
  return others.reduce((left, { min }) => left - min, area - dashboardColumnMin)
}

export function mostWidth(
  area: number,
  claims: readonly RoomClaim[],
  id: string
): number {
  return leftForOne(
    area,
    claims.filter((claim) => claim.id !== id)
  )
}

export function sharedWidths(
  area: number,
  latestFirst: readonly RoomClaim[]
): ReadonlyMap<string, number> {
  const widths = new Map<string, number>()
  let left = area
  latestFirst.forEach((claim, index) => {
    const most = leftForOne(left, latestFirst.slice(index + 1))
    const width = Math.max(claim.min, Math.min(claim.wanted, most))
    widths.set(claim.id, width)
    left -= width
  })
  return widths
}

let latestFirst: readonly RoomClaim[] = []
const listeners = new Set<() => void>()

function setClaims(next: readonly RoomClaim[]): void {
  latestFirst = next
  for (const listener of listeners) listener()
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

export function useRoomClaims(): readonly RoomClaim[] {
  return useSyncExternalStore(subscribe, () => latestFirst)
}

export function openPanelMins(
  exceptKinds: readonly string[]
): readonly number[] {
  return latestFirst
    .filter(({ kind }) => kind === undefined || !exceptKinds.includes(kind))
    .map(({ min }) => min)
}

export function claimRoom(claim: RoomClaim): void {
  setClaims(
    latestFirst.some(({ id }) => id === claim.id)
      ? latestFirst.map((each) => (each.id === claim.id ? claim : each))
      : [claim, ...latestFirst]
  )
}

export function releaseRoom(id: string): void {
  setClaims(latestFirst.filter((claim) => claim.id !== id))
}

export function claimRoomFirst(id: string): void {
  if (latestFirst[0]?.id === id) return
  const claim = latestFirst.find((each) => each.id === id)
  if (claim === undefined) return
  setClaims([claim, ...latestFirst.filter((each) => each.id !== id)])
}
