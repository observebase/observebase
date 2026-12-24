import type { components } from "@/api/schema.gen"
import type { ObservebaseRequest } from "@/observebase/queries"
import { requestOrigin, type OriginFields } from "@/observebase/request-origin"

type RunState = components["schemas"]["RunState"]
type RunResultKind = components["schemas"]["RunResultKind"]

export type RunFacts = OriginFields & {
  id: string
  state: RunState
  result_kind: RunResultKind
  result_version: number | null
  dashboard_id: string | null
  build: object | null
  chat_id?: string | null | undefined
  settled?: ObservebaseRequest["settled"] | undefined
}

export type RunPlace =
  | { kind: "chat-page"; own: boolean; sawWorking: boolean }
  | { kind: "build-page"; shownBuild: boolean }
  | { kind: "pane" }

export type RunPage =
  | { kind: "chat"; requestId: string }
  | { kind: "build"; requestId: string }
  | { kind: "dashboard"; dashboardId: string; chatId: string }

export type RunPageMove = { move: "stay" } | { move: "replace"; to: RunPage }

const stay: RunPageMove = { move: "stay" }

function to(page: RunPage): RunPageMove {
  return { move: "replace", to: page }
}

type Phase = "working" | "succeeded" | "stopped"

function phaseOf(state: RunState): Phase {
  switch (state) {
    case "queued":
    case "running":
    case "canceling":
    case "input_required":
      return "working"
    case "succeeded":
      return "succeeded"
    case "failed":
    case "canceled":
      return "stopped"
  }
}

export function savedDashboardOf(
  run: Pick<RunFacts, "result_kind" | "result_version" | "dashboard_id">
): string | null {
  switch (run.result_kind) {
    case "version":
    case "partial_version":
      return run.dashboard_id
    case "observation":
    case "answer":
      return run.result_version === null ? null : run.dashboard_id
    case "proposal":
    case "draft":
    case "suggestion":
    case "none":
      return null
  }
}

function finishedDashboardOf(run: RunFacts): string | null {
  return run.result_kind === "draft" ? run.dashboard_id : savedDashboardOf(run)
}

function buildsNewDashboard(run: RunFacts): boolean {
  return requestOrigin(run) === "observebase" && run.dashboard_id === null
}

function finishingBuild(run: RunFacts): boolean {
  switch (run.settled ?? null) {
    case "saved":
    case "proposed":
      return true
    case "drafted":
    case "finding":
    case "suggested":
    case "ended":
    case null:
      return false
  }
}

function dashboardPage(run: RunFacts, dashboardId: string): RunPage {
  return { kind: "dashboard", dashboardId, chatId: run.chat_id ?? run.id }
}

function fromBuildPage(run: RunFacts, shownBuild: boolean): RunPageMove {
  switch (phaseOf(run.state)) {
    case "working":
      if (!buildsNewDashboard(run)) return stay
      return run.build !== null || shownBuild || finishingBuild(run)
        ? stay
        : to({ kind: "chat", requestId: run.id })
    case "succeeded": {
      const shown = finishedDashboardOf(run)
      return shown === null
        ? to({ kind: "chat", requestId: run.id })
        : to(dashboardPage(run, shown))
    }
    case "stopped": {
      const saved = savedDashboardOf(run)
      return saved === null ? stay : to(dashboardPage(run, saved))
    }
  }
}

function askedInAChat(run: RunFacts): boolean {
  switch (requestOrigin(run)) {
    case "observebase":
    case "prompt":
      return true
    case "comment":
    case "investigate":
      return false
  }
}

function fromChatPage(
  run: RunFacts,
  { own, sawWorking }: { own: boolean; sawWorking: boolean }
): RunPageMove {
  if (!own || !sawWorking || !askedInAChat(run)) return stay
  switch (phaseOf(run.state)) {
    case "working":
      return buildsNewDashboard(run) && run.build !== null
        ? to({ kind: "build", requestId: run.id })
        : stay
    case "succeeded": {
      const shown = finishedDashboardOf(run)
      return shown === null ? stay : to(dashboardPage(run, shown))
    }
    case "stopped":
      return stay
  }
}

export function runPage(
  run: RunFacts,
  { place }: { place: RunPlace }
): RunPageMove {
  switch (place.kind) {
    case "chat-page":
      return fromChatPage(run, place)
    case "build-page":
      return fromBuildPage(run, place.shownBuild)
    case "pane":
      return stay
  }
}

export function buildBecameVersion(run: RunFacts): boolean {
  switch (phaseOf(run.state)) {
    case "working":
      return run.build === null || finishingBuild(run)
    case "succeeded":
    case "stopped":
      return savedDashboardOf(run) !== null || run.result_kind === "proposal"
  }
}

export function beforeFirstPanel(
  run: Pick<RunFacts, "state" | "build">
): boolean {
  return phaseOf(run.state) === "working" && run.build === null
}
