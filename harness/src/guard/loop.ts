import { at } from "../narrow"
import { limitGrowth } from "./text"
import type { Hypothesis, Stage } from "./types"

export const statusOpen = "open"
export const statusSupported = "supported"

export type Loop = {
  limit: number
  max: number
  base: Stage | ""
  readSinceGrowth: boolean
  readsSinceGrowth?: number
  quietTurns: number
  reminded: boolean
  concludeSent: boolean
  shown: Stage | ""
  savedStage: Stage | ""
  candidates: string[]
}

export function startLoop(limit: number, callsMax: number): Loop {
  return {
    limit,
    max: Math.max(callsMax, limit),
    base: "",
    readSinceGrowth: false,
    quietTurns: 0,
    reminded: false,
    concludeSent: false,
    shown: "",
    savedStage: "",
    candidates: [],
  }
}

function sameLines(a: readonly string[] = [], b: readonly string[] = []) {
  return a.length === b.length && a.every((line, i) => line === b[i])
}

export function sameLedger(
  a: readonly Hypothesis[],
  b: readonly Hypothesis[]
): boolean {
  return (
    a.length === b.length &&
    a.every((x, i) => {
      const y = at(b, i)
      return (
        x.id === y.id &&
        x.text === y.text &&
        x.status === y.status &&
        (x.closing ?? "") === (y.closing ?? "") &&
        (x.knock_on_of ?? "") === (y.knock_on_of ?? "") &&
        (x.next ?? "") === (y.next ?? "") &&
        sameLines(x.evidence, y.evidence)
      )
    })
  )
}

export function baseStage(ledger: readonly Hypothesis[]): Stage {
  if (ledger.length === 0) {
    return "orient"
  }
  const evidence = ledger.some((h) => (h.evidence ?? []).length > 0)
  const supported = ledger.some((h) => h.status === statusSupported)
  const open = ledger.some((h) => h.status === statusOpen)
  if (!evidence) {
    return "hypothesize"
  }
  return supported && !open ? "conclude" : "test"
}

export type Growth = {
  from: number
  to: number
  ceiling: number
  reads: number
  hypotheses: string[]
}

export function movedForward(
  prev: readonly Hypothesis[],
  next: readonly Hypothesis[]
): string[] {
  const known = new Set(prev.flatMap((p) => p.evidence ?? []))
  const newLine = (h: Hypothesis) =>
    (h.evidence ?? []).some((line) => !known.has(line))
  const moved = next.filter((h) => {
    if (h.status === statusOpen) {
      return false
    }
    const before = prev.find((p) => p.id === h.id)
    if (before === undefined) {
      return newLine(h)
    }
    return (
      before.status === statusOpen || (before.status !== h.status && newLine(h))
    )
  })
  return moved.map((h) => h.id)
}

function closedCandidates(
  candidates: readonly string[],
  prev: readonly Hypothesis[],
  next: readonly Hypothesis[]
): number {
  const closed = (ledger: readonly Hypothesis[], id: string) =>
    ledger.some(
      (h) =>
        h.id === id &&
        h.status !== statusOpen &&
        (h.closing ?? "") !== "" &&
        (h.evidence ?? []).length > 0
    )
  return candidates.filter((id) => closed(next, id) && !closed(prev, id)).length
}

export function noteRead(loop: Loop): void {
  loop.readSinceGrowth = true
  loop.readsSinceGrowth = (loop.readsSinceGrowth ?? 0) + 1
}

export function noteLedger(
  loop: Loop,
  prev: readonly Hypothesis[],
  next: readonly Hypothesis[]
): { changed: boolean; growth: Growth | null } {
  loop.base = baseStage(next)
  if (sameLedger(prev, next)) {
    return { changed: false, growth: null }
  }
  const moved = movedForward(prev, next)
  if (!loop.readSinceGrowth || moved.length === 0) {
    return { changed: true, growth: null }
  }
  const step =
    limitGrowth * Math.max(1, closedCandidates(loop.candidates, prev, next))
  const grown = Math.min(loop.limit + step, loop.max)
  if (grown <= loop.limit) {
    return { changed: true, growth: null }
  }
  const growth: Growth = {
    from: loop.limit,
    to: grown,
    ceiling: loop.max,
    reads: Math.max(1, loop.readsSinceGrowth ?? 0),
    hypotheses: moved,
  }
  loop.limit = grown
  loop.readSinceGrowth = false
  loop.readsSinceGrowth = 0
  return { changed: true, growth }
}

export function growthStep(growth: Growth): string {
  const reads = growth.reads === 1 ? "1 read" : `${String(growth.reads)} reads`
  const moved =
    growth.hypotheses.length === 1
      ? "1 hypothesis"
      : `${String(growth.hypotheses.length)} hypotheses`
  const ceiling =
    growth.to >= growth.ceiling
      ? `; it is at its ceiling of ${String(growth.ceiling)}`
      : `; the ceiling is ${String(growth.ceiling)}`
  return `Budget raised from ${String(growth.from)} to ${String(growth.to)} after ${reads} moved ${moved} forward${ceiling}`
}

export function focusOf(ledger: readonly Hypothesis[], stage: Stage): string {
  if (stage === "orient") {
    return ""
  }
  let focus: Hypothesis | undefined
  for (const h of ledger) {
    const lines = (h.evidence ?? []).length
    if (
      h.status === statusOpen &&
      (focus === undefined || lines > (focus.evidence ?? []).length)
    ) {
      focus = h
    }
  }
  return focus?.id ?? ""
}

export function stageOf(loop: Loop, calls: number): Stage {
  if (loop.base === "conclude" || calls >= loop.limit - 1) {
    return "conclude"
  }
  return loop.base === "" ? "orient" : loop.base
}
