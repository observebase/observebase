import { at } from "../narrow"
import type { Hypothesis, Stage } from "./types"

export const statusOpen = "open"
export const statusSupported = "supported"

export type Loop = {
  base: Stage | ""
  quietTurns: number
  concludeSent: boolean
  shown: Stage | ""
  savedStage: Stage | ""
}

export function startLoop(): Loop {
  return {
    base: "",
    quietTurns: 0,
    concludeSent: false,
    shown: "",
    savedStage: "",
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

export const stageSteps: Record<Stage, string> = {
  orient: "Looking at what the data shows",
  hypothesize: "Working out possible causes",
  test: "Testing the possible causes",
  conclude: "Writing the answer",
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

export function stageOf(loop: Loop): Stage {
  return loop.base === "" ? "orient" : loop.base
}
