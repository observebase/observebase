import words from "../../../spec/route/words.json" with { type: "json" }

export { words }

export const tasks = [
  "measure",
  "logs",
  "traces",
  "incident",
  "inventory",
  "explain",
  "search",
] as const

export type Task = "" | (typeof tasks)[number]

export const full = ""

export function taskName(task: Task): string {
  return task === full ? "full" : task
}

export type Question = {
  investigation?: boolean
  dashboard?: boolean
  panel?: boolean
  observation?: boolean
  search?: boolean
  types?: readonly string[]
  text: string
}

export function classify(q: Question): Task {
  if (q.search) {
    return "search"
  }
  const w = new Words(q.text)
  if (
    w.list.length === 0 ||
    w.any(words.write) ||
    w.phrase(words.writePhrases)
  ) {
    return full
  }
  if (w.any(words.incident) || w.phrase(words.incidentPhrases)) {
    return "incident"
  }
  if ((q.dashboard || q.panel) && w.any(words.change)) {
    return "explain"
  }
  if (
    w.any(words.explain) ||
    w.phrase(words.explainPhrases) ||
    w.asksMeaning()
  ) {
    return "explain"
  }
  const found = signalsOf(w, q.types ?? [])
  if (q.search === undefined && asksToFind(w) && hasSignal(found)) {
    return "search"
  }
  return bySignal(w, found)
}

function asksToFind(w: Words): boolean {
  if (w.any(words.askLeads)) {
    return false
  }
  return (
    w.any(words.searchWords) ||
    w.phrase(words.searchPhrases) ||
    (w.any(["which"]) && w.any(words.searchWhich))
  )
}

function hasSignal(found: Signals): boolean {
  return found.logs || found.traces || found.measure
}

type Signals = { logs: boolean; traces: boolean; measure: boolean }

function bySignal(w: Words, found: Signals): Task {
  if (!hasSignal(found)) {
    return w.phrase(words.inventoryPhrases) ? "inventory" : full
  }
  if (found.logs && found.traces) {
    return full
  }
  if (found.traces) {
    return "traces"
  }
  if (found.logs) {
    return "logs"
  }
  return "measure"
}

function signalsOf(w: Words, types: readonly string[]): Signals {
  return {
    logs: w.any(words.log) && hasAny(types, words.logTypes),
    traces:
      (w.any(words.trace) || w.phrase(words.tracePhrases)) &&
      hasAny(types, words.traceTypes),
    measure: w.any(words.measure) || w.phrase(words.measurePhrases),
  }
}

function hasAny(types: readonly string[], of: readonly string[]): boolean {
  return types.length === 0 || types.some((t) => of.includes(t))
}

const separator = /[^\p{L}\p{Nd}']+/u

class Words {
  readonly list: string[]
  readonly joined: string

  constructor(s: string) {
    this.list = s
      .toLowerCase()
      .split(separator)
      .filter((w) => w !== "")
      .map((w) => w.replace(/^'+|'+$/g, ""))
    this.joined = " " + this.list.join(" ") + " "
  }

  any(of: readonly string[]): boolean {
    return this.list.some((w) => of.includes(w))
  }

  phrase(of: readonly string[]): boolean {
    return of.some((p) => this.joined.includes(" " + p + " "))
  }

  asksMeaning(): boolean {
    const last = this.list[this.list.length - 1]
    return (
      this.phrase(["what does", "what do"]) &&
      last !== undefined &&
      words.meaningEnds.includes(last)
    )
  }
}
