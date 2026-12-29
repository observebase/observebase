import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { aboutLabel } from "@/chat/chat-rows"
import { fixture } from "@/test/api-fixtures"

import { chatCrumbs } from "./chat-signal"
import { signalOf, signalPath, signalWord } from "./signal"

describe("signalOf", () => {
  it("reads the three signals and nothing else", () => {
    expect(signalOf({ signal: "logs" })).toBe("logs")
    expect(signalOf({ signal: "traces" })).toBe("traces")
    expect(signalOf({ signal: "metrics" })).toBe("metrics")
    expect(signalOf({ signal: "audit" })).toBeNull()
    expect(signalOf({})).toBeNull()
    expect(signalOf(null)).toBeNull()
  })

  it("names each signal and its page", () => {
    expect(signalWord("logs")).toBe("Logs")
    expect(signalPath("logs")).toBe("/logs")
    expect(signalPath("traces")).toBe("/traces")
    expect(signalPath("metrics")).toBe("/explore/metrics")
  })
})

describe("chatCrumbs", () => {
  it("starts with the signal a chat came from", () => {
    expect(chatCrumbs({}, "traces")).toEqual([
      { label: "Traces", to: "/traces" },
    ])
  })

  it("starts with Chats for any other chat, and until the chat has loaded", () => {
    expect(chatCrumbs({}, null)).toEqual([{ label: "Chats", to: "/chats" }])
  })
})

describe("the Chats list signal chip", () => {
  const home = {
    subject: { kind: "home" as const, id: null },
    subject_title: null,
    dashboard_id: null,
    dashboard_title: null,
  }

  it("names the signal of a home chat", () => {
    expect(
      aboutLabel({
        ...home,
        scope: fixture(componentSchemas.Scope, { signal: "logs" }),
      })
    ).toBe("Logs")
    expect(aboutLabel({ ...home, scope: null })).toBe("Home")
  })
})
