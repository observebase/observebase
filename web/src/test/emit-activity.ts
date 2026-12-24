import { act } from "@testing-library/react"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { ActivityEvent } from "@/live/activity-match"

import { fixture } from "./api-fixtures"
import { FakeEventSource } from "./fake-event-source"
import { must } from "./must"

export function emitActivity(type: ActivityEvent["type"]) {
  const stream = FakeEventSource.open().find((source) =>
    source.url.endsWith("/activity/stream")
  )
  act(() =>
    must(stream).emit(
      "activity",
      fixture(componentSchemas.ActivityEvent, { type })
    )
  )
}
