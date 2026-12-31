import { afterEach, describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { Anchor, AnchorsModule } from "@/panels/anchors"
import { fixture } from "@/test/api-fixtures"

import { chatWriteOf, openChatOf } from "./ask-popover"
import {
  askChips,
  askWorkingText,
  pinName,
  privatePins,
  spotKey,
  spotLabel,
  spotTurnIds,
  type PinTurn,
} from "./ask-spot"
import {
  boxSizeKey,
  boxStyle,
  clampBoxSize,
  draggedBoxSize,
  keyboardBoxSize,
  parseStoredBoxSizes,
  storeBoxSize,
  storedBoxSize,
  viewportRoom,
} from "./canvas-box-size"
import { keepsTyping, panelTitleOf, spotAnchor } from "./canvas-composer"
import {
  askedHere,
  blockSurfaceId,
  isAbout,
  isPrivateAsk,
  ownerOf,
  sitsOn,
  spotTarget,
} from "./canvas-host"
import {
  markerStyle,
  panelPins,
  pinLabel,
  stackLabel,
  stackPins,
} from "./canvas-pins"
import { ownsSpot, spotKeyOf } from "./canvas-spots"
import {
  dragAnchor,
  outlineOf,
  pinView,
  placePin,
  pointerAnchor,
  revealAnchor,
  titleAnchor,
  withWindow,
  type CanvasSurface,
} from "./canvas-target"
import { chatAnswerLink } from "./chat-answer-link"
import { markerFor, withoutMarkers } from "./comment-markdown"
import {
  addPick,
  agentMentionsIn,
  agentToken,
  inlineKeyStep,
  inlineMentionStep,
  insertMention,
  matchingOptions,
  mentionedAgents,
  mentionName,
  mentionOptions,
  mentionSegments,
  mentionToken,
  mentionTriggerAt,
  observerAgent,
  threadParticipants,
  toDisplay,
  toWire,
  typedMentionEnd,
} from "./mentions"
import { plainTitle } from "./plain-title"
import {
  askedAgent,
  groupThreadPages,
  openThreadCount,
  openThreadsByPanel,
  type SentMessage,
  type ThreadWithMessages,
} from "./thread-queries"
import { mentionAgentOf } from "./use-mentionable-agents"

const ada = "0a1b2c3d-0000-4000-8000-000000000001"
const bot = "0a1b2c3d-0000-4000-8000-000000000002"

function anchor(partial: Partial<Anchor> = {}): Anchor {
  return { kind: "position", pos: { x: 0.5, y: 0.5 }, ...partial }
}

describe("mentions", () => {
  it("splits a body into text and mentions", () => {
    expect(
      mentionSegments(
        `Hi @[Ada](user:${ada}), ask @observer or @[Bot](mcp:${bot}) not x@observer`
      )
    ).toEqual([
      { kind: "text", text: "Hi " },
      {
        kind: "mention",
        ref: { kind: "user", id: ada },
        name: "Ada",
        raw: `@[Ada](user:${ada})`,
      },
      { kind: "text", text: ", ask " },
      {
        kind: "mention",
        ref: { kind: "agent", id: "observer" },
        name: "observer",
        raw: "@observer",
      },
      { kind: "text", text: " or " },
      {
        kind: "mention",
        ref: { kind: "mcp", id: bot },
        name: "Bot",
        raw: `@[Bot](mcp:${bot})`,
      },
      { kind: "text", text: " not x@observer" },
    ])
  })

  it("reads only the full handle as the built-in agent", () => {
    expect(
      mentionSegments("@observer, @observe and @observers").filter(
        (segment) => segment.kind === "mention"
      )
    ).toEqual([
      {
        kind: "mention",
        ref: { kind: "agent", id: "observer" },
        name: "observer",
        raw: "@observer",
      },
    ])
    expect(mentionedAgents("@observer and @observe")).toEqual([
      { key: "agent:observer", name: "Observer" },
    ])
  })

  it("writes tokens with safe names", () => {
    expect(mentionToken({ id: ada, name: " [Ada]\n" })).toBe(
      `@[Ada](user:${ada})`
    )
    expect(mentionToken({ id: ada, name: "[]" })).toBe(`@[user](user:${ada})`)
    expect(agentToken(observerAgent)).toBe("@observer")
    expect(agentToken({ kind: "service_account", id: bot, name: "" })).toBe(
      `@[agent](service_account:${bot})`
    )
    expect(agentToken({ kind: "a2a", id: bot, name: "Triage" })).toBe(
      `@[Triage](agent:${bot})`
    )
  })

  it("reads an agent token as an A2A mention", () => {
    expect(mentionSegments(`ask @[Triage](agent:${bot}) now`)).toEqual([
      { kind: "text", text: "ask " },
      {
        kind: "mention",
        ref: { kind: "a2a", id: bot },
        name: "Triage",
        raw: `@[Triage](agent:${bot})`,
      },
      { kind: "text", text: " now" },
    ])
    expect(mentionedAgents(`@[Triage](agent:${bot}) @observer`)).toEqual([
      { key: `a2a:${bot}`, name: "Triage" },
      { key: "agent:observer", name: "Observer" },
    ])
    expect(toDisplay(`@[Triage](agent:${bot})`)).toEqual({
      text: "@Triage",
      picks: [{ display: "@Triage", token: `@[Triage](agent:${bot})` }],
    })
  })

  it("names each mentioned agent once", () => {
    const body = `@observer @OBSERVER @[Bot](mcp:${bot}) @[Bot](mcp:${bot.toUpperCase()}) @[Ada](user:${ada})`
    expect(mentionedAgents(body)).toEqual([
      { key: "agent:observer", name: "Observer" },
      { key: `mcp:${bot}`, name: "Bot" },
    ])
    expect(agentMentionsIn("no one")).toBe(0)
  })

  it("offers agents before users and filters by name", () => {
    const options = mentionOptions(
      [
        { id: ada, name: "Ada", email: "ada@example.com" },
        { id: bot, name: "" },
      ],
      [
        observerAgent,
        observerAgent,
        { kind: "mcp", id: "g1", name: "Cursor" },
        { kind: "service_account", id: "s1", name: "CI" },
        { kind: "a2a", id: "a1", name: "Triage" },
      ]
    )
    expect(
      options.map((option) => [option.value, option.label, option.hint])
    ).toEqual([
      ["agent:observer", "Observer", "@observer"],
      ["mcp:g1", "Cursor", "Your agent"],
      ["service_account:s1", "CI", "Service account"],
      ["a2a:a1", "Triage", "A2A agent"],
      [`user:${ada}`, "Ada", "ada@example.com"],
      [`user:${bot}`, "Unnamed", null],
    ])
    expect(matchingOptions(options, "  ").length).toBe(6)
    expect(
      matchingOptions(options, "AD").map((option) => option.label)
    ).toEqual(["Ada"])
  })

  it.each([
    ["@", 1, 0],
    ["hi @", 4, 3],
    ["hi@", 3, null],
    ["hi", 2, null],
    ["", 0, null],
  ])("finds a trigger in %j at %i", (value, caret, trigger) => {
    expect(mentionTriggerAt(value, caret)).toBe(trigger)
  })

  it.each([
    ["@ada rest", 0, 4, 4],
    ["@ada rest", 0, 9, 1],
    ["@", 0, 1, 1],
  ])("ends the typed mention in %j", (value, trigger, caret, end) => {
    expect(typedMentionEnd(value, trigger, caret)).toBe(end)
  })

  it.each([
    [
      { value: "x", trigger: 0, caret: 1, matching: 1, searching: false },
      { open: false },
    ],
    [
      { value: "@", trigger: 0, caret: 0, matching: 1, searching: false },
      { open: false },
    ],
    [
      { value: "@a b", trigger: 0, caret: 4, matching: 1, searching: false },
      { open: false },
    ],
    [
      { value: "@zz", trigger: 0, caret: 3, matching: 0, searching: false },
      { open: false },
    ],
    [
      { value: "@zz", trigger: 0, caret: 3, matching: 0, searching: true },
      { open: true, query: "zz" },
    ],
    [
      { value: "@", trigger: 0, caret: 1, matching: 0, searching: false },
      { open: true, query: "" },
    ],
  ])("steps the inline picker for %j", (input, step) => {
    expect(inlineMentionStep(input)).toEqual(step)
  })

  it.each([
    [{ key: "Escape", active: 0, count: 2 }, { kind: "close" }],
    [{ key: "Enter", active: 0, count: 2, modified: true }, { kind: "pass" }],
    [{ key: "Enter", active: 0, count: 0, searching: true }, { kind: "hold" }],
    [{ key: "ArrowDown", active: 0, count: 0 }, { kind: "pass" }],
    [
      { key: "ArrowDown", active: 1, count: 2 },
      { kind: "move", index: 0 },
    ],
    [
      { key: "ArrowUp", active: 0, count: 2 },
      { kind: "move", index: 1 },
    ],
    [
      { key: "ArrowUp", active: 1, count: 2 },
      { kind: "move", index: 0 },
    ],
    [
      { key: "Enter", active: 1, count: 2 },
      { kind: "pick", index: 1 },
    ],
    [{ key: "Enter", active: -1, count: 2 }, { kind: "hold" }],
    [{ key: "a", active: 0, count: 2 }, { kind: "pass" }],
  ])("answers the key %j", (input, step) => {
    expect(inlineKeyStep(input)).toEqual(step)
  })

  it.each([
    ["hi@x", 2, 4, "T", "hi T ", 5],
    ["", 0, 0, "T", "T ", 2],
    ["a @ b", 2, 3, "T", "a T b", 3],
  ])("inserts a mention into %j", (value, start, end, token, next, caret) => {
    expect(insertMention(value, start, end, token)).toEqual({
      value: next,
      caret,
    })
  })

  it("lists the users in a thread once", () => {
    expect(
      threadParticipants([
        { kind: "user", id: "u1", name: "Ada" },
        { kind: "service_account", id: "s1", name: "CI" },
        { kind: "user", id: "u1", name: "Ada" },
      ])
    ).toEqual([{ id: "u1", name: "Ada" }])
  })

  it("uses the recorded name of a mention", () => {
    const [segment] = mentionSegments(`@[Old](user:${ada})`)
    if (segment?.kind !== "mention") throw new Error("no mention")
    expect(mentionName(segment, [{ kind: "user", id: ada, name: "Ada" }])).toBe(
      "Ada"
    )
    expect(mentionName(segment, [])).toBeNull()
  })

  it.each([
    ["recorded as a custom agent", "custom" as const, "Triage bot"],
    ["recorded as an A2A agent", "a2a" as const, "Triage bot"],
    ["not recorded", null, "Triage"],
  ])("names an agent mention %s", (_, kind, name) => {
    const [segment] = mentionSegments(`@[Triage](agent:${bot})`)
    if (segment?.kind !== "mention") throw new Error("no mention")
    expect(
      mentionName(
        segment,
        kind === null ? [] : [{ kind, id: bot, name: "Triage bot" }]
      )
    ).toBe(name)
  })

  it("turns shown names into tokens and back", () => {
    const token = `@[Ada](user:${ada})`
    const other = `@[Ada](user:${bot})`
    const shown = toDisplay(`${token} and ${other} and ${token} @observer`)
    expect(shown).toEqual({
      text: "@Ada and @Ada 2 and @Ada @observer",
      picks: [
        { display: "@Ada", token },
        { display: "@Ada 2", token: other },
      ],
    })
    expect(toWire(shown.text, shown.picks)).toBe(
      `${token} and ${other} and ${token} @observer`
    )
    expect(toWire("@Adams", shown.picks)).toBe("@Adams")
    expect(toWire("plain", [])).toBe("plain")
    expect(addPick(shown.picks, "Ada", token).display).toBe("@Ada")
  })

  it("keeps a title plain", () => {
    expect(plainTitle(`Ask @[Ada](user:${ada}) and @observer`)).toBe(
      "Ask @Ada and @observer"
    )
  })

  it("names each kind of listed agent the way a mention does", () => {
    const listed = (
      kind: "builtin" | "custom" | "mcp" | "service_account" | "a2a",
      ids: { grant_id?: string; service_account_id?: string } = {}
    ) => {
      const agent = mentionAgentOf(
        fixture(componentSchemas.AgentListItem, {
          id: bot,
          kind,
          name: "Triage",
          ...ids,
        })
      )
      return agent === null ? null : agentToken(agent)
    }
    expect(listed("builtin")).toBe("@observer")
    expect(listed("custom")).toBe(`@[Triage](agent:${bot})`)
    expect(listed("a2a")).toBe(`@[Triage](agent:${bot})`)
    expect(listed("mcp", { grant_id: ada })).toBe(`@[Triage](mcp:${ada})`)
    expect(listed("service_account", { service_account_id: ada })).toBe(
      `@[Triage](service_account:${ada})`
    )
    expect(listed("mcp")).toBeNull()
  })
})

describe("chatAnswerLink", () => {
  const run = "0a1b2c3d-0000-4000-8000-0000000000aa"

  it.each([
    [
      `Answer [Open chat](/c/${run})`,
      run,
      { before: "Answer ", label: "Open chat", runId: run },
    ],
    [`Answer [Open chat](/c/${run})`, null, null],
    [`Answer [Open chat](/c/${run}) more`, run, null],
    [`Answer [Open chat](/c/${run})`, bot, null],
  ])("reads %j", (body, runId, link) => {
    expect(chatAnswerLink(body, runId)).toEqual(link)
  })

  it("keeps chip markers out of written text", () => {
    expect(withoutMarkers(`a${markerFor(1)}b`)).toBe("a1b")
  })
})

describe("ask spots", () => {
  function turn(partial: Partial<PinTurn>): PinTurn {
    return {
      id: "r1",
      prompt: "Why?",
      chat_id: "c1",
      panel_id: "p1",
      block_id: null,
      anchor: anchor(),
      requested_by: { kind: "user", id: "u1", name: "Ada" },
      created_at: "2026-12-04T10:00:00Z",
      observation_id: null,
      trigger: "user",
      ...partial,
    }
  }

  it("keys an anchor the same whatever its key order", () => {
    expect(spotKey({ pos: { y: 1, x: 2 }, kind: "position" })).toBe(
      spotKey({ kind: "position", pos: { x: 2, y: 1 } })
    )
    expect(
      spotKey(anchor({ kind: "series", series: { b: "2", a: "1" } }))
    ).toContain('"series":{"a":"1","b":"2"}')
  })

  it("collects the viewer's own questions per chat and spot", () => {
    const pins = privatePins(
      [
        turn({ id: "r2", created_at: "2026-12-04T11:00:00Z" }),
        turn({}),
        turn({ id: "r3", chat_id: "c2" }),
        turn({ id: "r4", anchor: null }),
        turn({ id: "r5", chat_id: null }),
        turn({ id: "r6", requested_by: { kind: "user", id: "u2", name: "B" } }),
        turn({ id: "r7", panel_id: "p2" }),
      ],
      (each) => each.panel_id === "p1",
      "u1"
    )
    expect(pins.map((pin) => [pin.requestId, pin.chatId, pin.turns])).toEqual([
      ["r1", "c1", 2],
      ["r3", "c2", 1],
    ])
  })

  it("lists the turns asked at a spot, following retries", () => {
    const at = anchor()
    const turns = [
      {
        id: "t3",
        panel_id: "p1",
        anchor: at,
        retried_by: null,
        created_at: "2026-12-04T12:00:00Z",
      },
      {
        id: "t1",
        panel_id: "p1",
        anchor: null,
        retried_by: "t2",
        created_at: "2026-12-04T10:00:00Z",
      },
      {
        id: "t2",
        panel_id: "p9",
        anchor: null,
        retried_by: null,
        created_at: "2026-12-04T11:00:00Z",
      },
      {
        id: "t4",
        panel_id: "p2",
        anchor: at,
        retried_by: null,
        created_at: "2026-12-04T13:00:00Z",
      },
    ]
    expect(
      spotTurnIds(turns, { requestId: "t1", panelId: "p1", anchor: at }, [
        "t9",
        "t3",
      ])
    ).toEqual(["t1", "t2", "t3", "t9"])
    expect(
      spotTurnIds(turns, { requestId: "t4", panelId: "p2", anchor: null }, [])
    ).toEqual(["t4"])
  })

  it("names a spot from its panel and anchor", () => {
    expect(askChips("", null, "UTC")).toEqual([
      { id: "panel", label: "Untitled panel, whole panel" },
    ])
    const series = anchor({
      kind: "series",
      series: { service: "api" },
      shown: "12 ms",
      window: { from: "2026-12-04T10:00:00Z", to: "2026-12-04T11:00:00Z" },
    })
    const chips = askChips("Latency", series, "UTC")
    expect(chips.map((chip) => chip.id)).toEqual([
      "panel",
      "anchor",
      "shown",
      "window",
    ])
    expect(spotLabel("Latency", series, "UTC")).toMatch(/^Latency · /)
    expect(pinName("Latency", null, "UTC")).toBe(
      "Your question on Latency, whole panel"
    )
  })

  it.each([
    [{ status: "running", intent: "apply" }, "Revising the dashboard"],
    [{ status: "queued", intent: "ask" }, "Waiting for a free agent"],
    [{ status: "running", intent: "ask" }, "Looking into it"],
  ] as const)("says what the agent is doing for %j", (request, text) => {
    expect(askWorkingText(request)).toBe(text)
  })

  it.each([
    [undefined, null],
    ["new", null],
    ["c1", "c1"],
  ])("reads the open chat %j", (chat, open) => {
    expect(openChatOf(chat)).toBe(open)
  })

  it.each([
    ["activity", "c1", undefined, "switch"],
    ["discussion", "c1", undefined, "switch"],
    ["chat", "c1", "c2", "show"],
    ["chat", "c1", "c1", null],
    [null, "c1", undefined, null],
  ] as const)(
    "writes the chat from the %s pane",
    (pane, chat, address, write) => {
      expect(chatWriteOf(pane, chat, address)).toBe(write)
    }
  )
})

describe("canvas targets", () => {
  const body = { width: 200, height: 100 }
  const rect = { x: 10, y: 10, width: 20, height: 20 }
  const hit = anchor({ kind: "point", pos: { x: 0.1, y: 0.1 } })

  function surface(module: Partial<AnchorsModule> | null): CanvasSurface {
    return {
      module: module === null ? null : { hitTest: () => null, ...module },
      published: { type: "timeseries", layout: {} },
    }
  }

  it.each([
    ["ready", false, "data"],
    ["empty", false, "empty"],
    ["loading", false, "hidden"],
    ["ready", true, "hidden"],
  ] as const)(
    "shows pins on a %s panel (table %s) as %s",
    (state, table, view) => {
      expect(pinView(state, table)).toBe(view)
    }
  )

  it("aims at what the pointer hits, or at a position", () => {
    expect(
      pointerAnchor(surface({ hitTest: () => hit }), { x: 1, y: 1 }, body)
    ).toBe(hit)
    expect(pointerAnchor(surface(null), { x: 100, y: 25 }, body)).toEqual({
      kind: "position",
      pos: { x: 0.5, y: 0.25 },
    })
    expect(titleAnchor({ x: 50, y: 40 }, body)).toEqual({
      kind: "title",
      pos: { x: 0.25, y: 0 },
    })
  })

  it("aims a drag at a range only when the panel knows ranges", () => {
    const range = anchor({ kind: "range" })
    const ranged = surface({ rangeTest: () => range })
    expect(dragAnchor(ranged, { x: 0, y: 0 }, { x: 3, y: 0 })).toBeNull()
    expect(dragAnchor(ranged, { x: 0, y: 0 }, { x: 30, y: 0 })).toBe(range)
    expect(dragAnchor(surface({}), { x: 0, y: 0 }, { x: 30, y: 0 })).toBeNull()
  })

  it("outlines and reveals what an anchor points at", () => {
    const located = surface({ locate: () => rect, reveal: () => true })
    expect(outlineOf(located, null)).toBeNull()
    expect(outlineOf(located, anchor())).toBeNull()
    expect(outlineOf(located, hit)).toBe(rect)
    expect(outlineOf(surface({}), hit)).toBeNull()
    expect(revealAnchor(located, hit)).toBe(true)
    expect(revealAnchor(surface({}), hit)).toBe(false)
  })

  it("adds the shown window to an anchor when there is one", () => {
    const window = { from: "a", to: "b" }
    expect(withWindow(hit, { from: "", to: "b" })).toBe(hit)
    expect(withWindow(hit, window)).toEqual({ ...hit, window })
  })

  it.each([
    [
      "a title in a hidden view",
      anchor({ kind: "title" }),
      surface(null),
      "hidden",
      { at: { x: 100, y: 50 }, gone: false },
    ],
    ["a point in a hidden view", hit, surface(null), "hidden", null],
    [
      "a position",
      anchor(),
      surface(null),
      "data",
      { at: { x: 100, y: 50 }, gone: false },
    ],
    [
      "a point on an empty panel",
      hit,
      surface(null),
      "empty",
      { at: { x: 20, y: 10 }, gone: true },
    ],
    [
      "a point the panel cannot locate",
      hit,
      surface(null),
      "data",
      { at: { x: 20, y: 10 }, gone: false },
    ],
    [
      "a hidden point",
      hit,
      surface({ locate: () => rect, hides: () => true }),
      "data",
      null,
    ],
    [
      "a point no longer drawn",
      hit,
      surface({ locate: () => null }),
      "data",
      { at: { x: 20, y: 10 }, gone: true },
    ],
    [
      "text no longer there",
      anchor({ kind: "text" }),
      surface({ locate: () => null }),
      "data",
      { at: { x: 178, y: 22 }, gone: true },
    ],
    [
      "a point inside its rect",
      anchor({ kind: "point", pos: { x: 0.9, y: 0 } }),
      surface({ locate: () => rect }),
      "data",
      { at: { x: 30, y: 10 }, gone: false },
    ],
  ] as const)("places %s", (_, at, on, view, placement) => {
    expect(placePin(at, body, on, view)).toEqual(placement)
  })
})

describe("canvas boxes", () => {
  afterEach(() => localStorage.clear())
  const room = { width: 1000, height: 800 }

  it("reads only sizes that make sense", () => {
    expect(parseStoredBoxSizes(null)).toEqual({})
    expect(
      parseStoredBoxSizes(
        JSON.stringify({
          comment: { width: 300, height: 400 },
          ask: { width: -1, height: 2 },
          thread: { width: 360, height: 500 },
        })
      )
    ).toEqual({
      comment: { width: 300, height: 400 },
      thread: { width: 360, height: 500 },
    })
    expect(parseStoredBoxSizes("{")).toEqual({})
  })

  it("stores a size per box and forgets it on reset", () => {
    storeBoxSize("ask", { width: 400, height: 300 })
    storeBoxSize("comment", { width: 300, height: 300 })
    expect(storedBoxSize("ask")).toEqual({ width: 400, height: 300 })
    storeBoxSize("ask", null)
    expect(storedBoxSize("ask")).toBeNull()
    storeBoxSize("comment", null)
    expect(localStorage.getItem(boxSizeKey)).toBeNull()
  })

  it("keeps a box within its limits and the window", () => {
    expect(clampBoxSize({ width: 10, height: 5000 }, room)).toEqual({
      width: 280,
      height: 800,
    })
    expect(
      clampBoxSize({ width: 500, height: 500 }, { width: 100, height: 100 })
    ).toEqual({
      width: 280,
      height: 280,
    })
    expect(
      draggedBoxSize({ width: 300, height: 300 }, { x: 20.4, y: -10 }, room)
    ).toEqual({
      width: 320,
      height: 290,
    })
    expect(viewportRoom()).toEqual({
      width: window.innerWidth - 16,
      height: window.innerHeight - 16,
    })
  })

  it.each([
    ["ArrowLeft", false, { width: 384, height: 400 }],
    ["ArrowRight", true, { width: 464, height: 400 }],
    ["ArrowUp", false, { width: 400, height: 384 }],
    ["ArrowDown", true, { width: 400, height: 464 }],
    ["Enter", false, null],
  ])("resizes with %s (shift %s)", (key, shift, size) => {
    expect(
      keyboardBoxSize({ width: 400, height: 400 }, key, shift, room)
    ).toEqual(size)
  })

  it("styles a box at its default or chosen size", () => {
    expect(boxStyle("ask", null)).toEqual({
      width: "min(420px, calc(100vw - 16px))",
    })
    expect(boxStyle("comment", { width: 300, height: 320 })).toEqual({
      width: "min(300px, calc(100vw - 16px))",
      height: "min(320px, var(--available-height, 100vh))",
    })
  })
})

describe("canvas hosts and spots", () => {
  const dashboard = { kind: "dashboard", id: "d1" } as const
  const observation = { kind: "observation", id: "o1" } as const

  it("finds what a row sits on for each kind of canvas", () => {
    expect(ownerOf(dashboard, { panel_id: "p1", block_id: "b1" })).toBe("p1")
    expect(ownerOf(observation, { panel_id: "p1", block_id: "b1" })).toBe("b1")
    expect(ownerOf(observation, {})).toBeNull()
    expect(sitsOn(dashboard, "p1", { panel_id: "p1" })).toBe(true)
    expect(blockSurfaceId("b1")).toBe("block:b1")
  })

  it("tells what a chat is about and which asks are private", () => {
    expect(
      isAbout({ dashboard_id: "d1", observation_id: null }, dashboard)
    ).toBe(true)
    expect(
      isAbout({ dashboard_id: "d1", observation_id: null }, observation)
    ).toBe(false)
    expect(isPrivateAsk({ observation_id: null, trigger: "user" })).toBe(true)
    expect(isPrivateAsk({ observation_id: "o1", trigger: "user" })).toBe(false)
  })

  it("aims a send at a panel or a block", () => {
    const at = anchor()
    expect(spotTarget(dashboard, "p1", at)).toEqual({
      panelId: "p1",
      anchor: at,
    })
    expect(spotTarget(observation, "b1", null)).toEqual({ blockId: "b1" })
    expect(askedHere(dashboard)).toEqual({ dashboardId: "d1", anchored: true })
    expect(askedHere(observation)).toEqual({
      observationId: "o1",
      anchored: true,
    })
  })

  it("matches a spot to the surface that owns it", () => {
    const owner = { ownerId: "p1", surfaceId: "s1", copy: false }
    expect(ownsSpot(null, owner)).toBe(false)
    expect(ownsSpot({ ownerId: "p2", surface: null }, owner)).toBe(false)
    expect(ownsSpot({ ownerId: "p1", surface: null }, owner)).toBe(true)
    expect(
      ownsSpot({ ownerId: "p1", surface: null }, { ...owner, copy: true })
    ).toBe(false)
    expect(ownsSpot({ ownerId: "p1", surface: "s2" }, owner)).toBe(false)
    expect(spotKeyOf({ ownerId: "p1", surface: null, at: null })).toBe("p1::")
    expect(
      spotKeyOf({ ownerId: "p1", surface: null, at: { x: 1, y: 2 } })
    ).toBe("p1:1:2")
  })

  it("keeps typing only when leaving by a click or focus with text", () => {
    expect(keepsTyping("outside-press", "x")).toBe(true)
    expect(keepsTyping("focus-out", " ")).toBe(false)
    expect(keepsTyping("escape-key", "x")).toBe(false)
  })

  it("anchors a popup at a spot on the surface", () => {
    const element = document.createElement("div")
    const virtual = spotAnchor({ current: element }, { x: 5, y: 6 })
    expect(virtual.contextElement).toBe(element)
    expect(virtual.getBoundingClientRect()).toMatchObject({
      x: 5,
      y: 6,
      width: 0,
    })
    expect(
      spotAnchor({ current: null }, null).getBoundingClientRect()
    ).toMatchObject({
      x: 12,
      y: 12,
    })
  })

  it("finds the title of the panel around or inside an element", () => {
    const article = document.createElement("article")
    const title = document.createElement("button")
    title.setAttribute("data-panel-title", "")
    title.textContent = "CPU"
    const inside = document.createElement("div")
    article.append(title, inside)
    expect(panelTitleOf(inside)?.textContent).toBe("CPU")
    const outer = document.createElement("div")
    outer.append(article)
    expect(panelTitleOf(outer)?.textContent).toBe("CPU")
    expect(panelTitleOf(null)).toBeNull()
  })
})

describe("pins", () => {
  const actor = {
    kind: "user" as const,
    id: "u1",
    name: "Ada",
    label: "Ada",
    origin: null,
    client: null,
    run_id: null,
  }

  function entry(
    id: string,
    at: Anchor | null,
    status: "open" | "resolved" = "open",
    panel = "p1"
  ): ThreadWithMessages {
    return {
      thread: fixture(componentSchemas.Thread, {
        id,
        anchor: at,
        status,
        panel_id: panel,
        created_at: `2026-12-04T10:00:0${id.slice(-1)}Z`,
      }),
      messages:
        id === "t0"
          ? []
          : [
              fixture(componentSchemas.Message, {
                id: `${id}m`,
                thread_id: id,
                body: `Look **here** @[Ada](user:${ada})`,
                actor,
                created_at: "2026-12-04T10:00:00Z",
              }),
            ],
    }
  }

  it("places the pins of anchored threads on this surface and stacks close ones", () => {
    const pins = panelPins(
      [
        entry("t1", anchor({ pos: { x: 0.1, y: 0.1 } })),
        entry("t2", anchor({ pos: { x: 0.11, y: 0.1 } }), "resolved"),
        entry("t3", anchor({ kind: "point", pos: { x: 0.9, y: 0.9 } })),
        entry("t4", null),
        entry("t0", anchor()),
        entry("t5", anchor(), "open", "p2"),
        entry("t6", anchor({ kind: "text" })),
      ],
      (thread) => thread.panel_id === "p1",
      (at) =>
        at.kind === "text"
          ? null
          : {
              at: { x: at.pos.x * 100, y: at.pos.y * 100 },
              gone: at.kind === "point",
            }
    )
    expect(pins.map((pin) => pin.entry.thread.id)).toEqual(["t1", "t2", "t3"])
    const stacks = stackPins(pins)
    expect(stacks.map((stack) => stack.pins.length)).toEqual([2, 1])
    expect(stackLabel(stacks[0]!)).toBe("2 comments here, 1 resolved")
    expect(stackLabel({ at: { x: 0, y: 0 }, pins: [pins[0]!] })).toBe(
      "1 comments here"
    )
    expect(pinLabel(pins[1]!)).toBe("Comment by Ada: Look here @Ada, resolved")
    expect(pinLabel(pins[2]!)).toBe(
      "Comment by Ada: Look here @Ada, its data is no longer on the panel"
    )
    expect(
      pinLabel({ ...pins[2]!, anchor: anchor({ kind: "text" }) })
    ).toContain("its text is no longer in the block")
    expect(markerStyle({ x: 10, y: 40 })).toEqual({
      left: 15,
      top: 13,
      width: 22,
      height: 22,
    })
  })
})

describe("threads", () => {
  it("groups pages into threads in creation order and counts open ones", () => {
    const thread = (
      id: string,
      created: string,
      status: "open" | "resolved",
      panel: string | null
    ) =>
      fixture(componentSchemas.Thread, {
        id,
        created_at: created,
        status,
        panel_id: panel,
      })
    const message = (id: string, threadId: string, created: string) =>
      fixture(componentSchemas.Message, {
        id,
        thread_id: threadId,
        created_at: created,
      })
    const grouped = groupThreadPages([
      {
        threads: [
          thread("b", "2026-12-04T10:00:00Z", "open", "p1"),
          thread("a", "2026-12-04T10:00:00Z", "open", "p1"),
        ],
        messages: [
          message("m2", "a", "2026-12-04T10:02:00Z"),
          message("m9", "gone", "2026-12-04T10:00:00Z"),
        ],
      },
      {
        threads: [
          thread("c", "2026-12-04T09:00:00Z", "resolved", "p1"),
          thread("d", "2026-12-04T11:00:00Z", "open", null),
        ],
        messages: [message("m1", "a", "2026-12-04T10:01:00Z")],
      },
    ])
    expect(grouped.map((entry) => entry.thread.id)).toEqual([
      "c",
      "a",
      "b",
      "d",
    ])
    expect(grouped[1]?.messages.map((each) => each.id)).toEqual(["m1", "m2"])
    expect(openThreadCount(grouped)).toBe(3)
    expect([...openThreadsByPanel(grouped)]).toEqual([["p1", 2]])
  })

  it("tells whether a send asked an agent", () => {
    const sent = { run: null, runRefusal: null } as SentMessage
    expect(askedAgent(sent)).toBe(false)
    expect(
      askedAgent({
        ...sent,
        runRefusal: { code: "agent_unavailable", message: "m" },
      })
    ).toBe(true)
  })
})
