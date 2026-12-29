import type { Span } from "@/panels/traces/trace-model"

import type { TraceService } from "./trace-toolbar"

function selfMsOf(spans: readonly Span[]): Map<string, number> {
  const childDurations = new Map<string, number>()
  for (const span of spans) {
    if (span.parentId === null) continue
    childDurations.set(
      span.parentId,
      (childDurations.get(span.parentId) ?? 0) + span.duration
    )
  }
  return new Map(
    spans.map((span) => [
      span.id,
      Math.max(span.duration - (childDurations.get(span.id) ?? 0), 0),
    ])
  )
}

export function serviceList(spans: readonly Span[]): TraceService[] {
  const self = selfMsOf(spans)
  const services = new Map<string, TraceService>()
  for (const span of spans) {
    const service = services.get(span.service) ?? {
      name: span.service,
      slot: span.slot,
      spans: 0,
      selfMs: 0,
    }
    service.spans += 1
    service.selfMs += self.get(span.id) ?? 0
    services.set(span.service, service)
  }
  return [...services.values()]
}

export function slowestOnPath(
  spans: readonly Span[],
  path: ReadonlySet<string>
): { service: string; ms: number } | null {
  const self = selfMsOf(spans)
  const byService = new Map<string, number>()
  for (const span of spans) {
    if (!path.has(span.id)) continue
    byService.set(
      span.service,
      (byService.get(span.service) ?? 0) + (self.get(span.id) ?? 0)
    )
  }
  let slowest: { service: string; ms: number } | null = null
  for (const [service, ms] of byService) {
    if (slowest === null || ms > slowest.ms) slowest = { service, ms }
  }
  return slowest
}
