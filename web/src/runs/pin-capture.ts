import { useEffect, useEffectEvent } from "react"
import { useQueryClient } from "@tanstack/react-query"

import { dashboardKeys } from "@/api/keys"
import { isRecord } from "@/lib/parse"

export type AddedTarget =
  | { kind: "dashboard"; dashboardId: string; version: number }
  | { kind: "observation"; observationId: string; blockId: string }

export type SettledWrite = {
  key: readonly unknown[] | undefined
  variables: unknown
  data: unknown
}

function sameKey(key: readonly unknown[], want: readonly unknown[]): boolean {
  return key.length === want.length && key.every((part, i) => part === want[i])
}

export function addedTarget(write: SettledWrite): AddedTarget | null {
  const { key, variables, data } = write
  const dashboardId = key?.[1]
  if (
    key !== undefined &&
    typeof dashboardId === "string" &&
    sameKey(key, dashboardKeys.saves(dashboardId))
  ) {
    return isRecord(data) &&
      data.kind === "saved" &&
      typeof data.version === "number"
      ? { kind: "dashboard", dashboardId, version: data.version }
      : null
  }
  if (
    isRecord(variables) &&
    typeof variables.observationId === "string" &&
    variables.kind === "panel" &&
    isRecord(data) &&
    isRecord(data.block) &&
    typeof data.block.id === "string"
  ) {
    return {
      kind: "observation",
      observationId: variables.observationId,
      blockId: data.block.id,
    }
  }
  return null
}

export function useAddedTarget(
  active: boolean,
  onAdded: (target: AddedTarget) => void
) {
  const queryClient = useQueryClient()
  const added = useEffectEvent(onAdded)
  useEffect(() => {
    if (!active) return
    const since = Date.now()
    let taken = false
    return queryClient.getMutationCache().subscribe((event) => {
      if (taken || event.type !== "updated") return
      if (event.action.type !== "success") return
      const { mutation } = event
      if (mutation.state.submittedAt < since) return
      const target = addedTarget({
        key: mutation.options.mutationKey,
        variables: mutation.state.variables,
        data: event.action.data,
      })
      if (target === null) return
      taken = true
      added(target)
    })
  }, [active, queryClient])
}
