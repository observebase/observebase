import { describe, expect, it } from "vitest"

import { docsPageUrl, docsUrl } from "./docs"
import { focusMovedOutOfMenu } from "./focus"
import { followCursor } from "./follow-cursor"
import { sameJson, stableJson } from "./json"
import { roleAtLeast, roleLabels, roles } from "./roles"
import { traceIdToken, validTraceId } from "./trace-id"
import { uniqueById } from "./unique-by-id"

describe("stableJson", () => {
  it("writes object keys in order at every depth and keeps arrays in order", () => {
    expect(stableJson({ b: 1, a: { d: [2, 1], c: null } })).toBe(
      '{"a":{"c":null,"d":[2,1]},"b":1}'
    )
  })

  it("treats objects with the same members as the same", () => {
    expect(sameJson({ a: 1, b: 2 }, { b: 2, a: 1 })).toBe(true)
    expect(sameJson([1, 2], [2, 1])).toBe(false)
  })
})

describe("validTraceId", () => {
  it.each([
    ["4bf92f3577b34da6a3ce929d0e0e4736", "4bf92f3577b34da6a3ce929d0e0e4736"],
    [" 4BF92F3577B34DA6 ", "4bf92f3577b34da6"],
    ["00000000000000000000000000000000", null],
    ["4bf92f3577b34da6a3", null],
    ["zzf92f3577b34da6", null],
    [42, null],
  ])("validTraceId(%j) is %j", (value, id) => {
    expect(validTraceId(value)).toBe(id)
  })

  it("names the data link token for a trace id", () => {
    expect(traceIdToken).toBe("${__value.traceId}")
  })
})

describe("uniqueById", () => {
  it("keeps the first item of each id across pages", () => {
    const pages = [
      {
        items: [
          { id: "a", n: 1 },
          { id: "b", n: 2 },
        ],
      },
      {
        items: [
          { id: "a", n: 3 },
          { id: "c", n: 4 },
        ],
      },
    ]
    expect(uniqueById(pages, (page) => page.items)).toEqual([
      { id: "a", n: 1 },
      { id: "b", n: 2 },
      { id: "c", n: 4 },
    ])
    expect(uniqueById(undefined, () => [])).toEqual([])
  })
})

describe("followCursor", () => {
  it("follows cursors until the last page", async () => {
    const pages: Record<string, { items: number[]; next: string | null }> = {
      start: { items: [1, 2], next: "b" },
      b: { items: [3], next: null },
    }
    const seen: (string | undefined)[] = []
    const items = await followCursor((cursor) => {
      seen.push(cursor)
      return Promise.resolve(
        pages[cursor ?? "start"] ?? { items: [], next: null }
      )
    })
    expect(items).toEqual([1, 2, 3])
    expect(seen).toEqual([undefined, "b"])
  })

  it("stops on a repeated cursor and at the page limit", async () => {
    let calls = 0
    const looping = await followCursor(() => {
      calls++
      return Promise.resolve({ items: [calls], next: "same" })
    })
    expect(looping).toEqual([1, 2])
    const endless = await followCursor(
      (cursor) => Promise.resolve({ items: [0], next: `${cursor ?? ""}x` }),
      3
    )
    expect(endless).toHaveLength(3)
  })
})

describe("roles", () => {
  it.each([
    ["admin", "viewer", true],
    ["editor", "editor", true],
    ["commenter", "editor", false],
    ["viewer", "commenter", false],
  ] as const)("roleAtLeast(%s, %s) is %s", (role, min, expected) => {
    expect(roleAtLeast(role, min)).toBe(expected)
  })

  it("labels every role", () => {
    for (const role of roles) {
      expect(roleLabels[role]).not.toBe("")
    }
  })
})

describe("focusMovedOutOfMenu", () => {
  it("is true only when focus left for an element outside a menu", () => {
    document.body.replaceChildren(
      ...Array.from(
        new DOMParser().parseFromString(
          '<div role="menu"><button id="in">a</button></div><button id="out">b</button>',
          "text/html"
        ).body.childNodes
      )
    )
    const inside = document.getElementById("in")
    const outside = document.getElementById("out")
    expect(focusMovedOutOfMenu(outside, document.body)).toBe(true)
    expect(focusMovedOutOfMenu(inside, document.body)).toBe(false)
    expect(focusMovedOutOfMenu(document.body, document.body)).toBe(false)
    expect(focusMovedOutOfMenu(null, document.body)).toBe(false)
  })
})

describe("docsPageUrl", () => {
  it("links a page of the docs", () => {
    expect(docsPageUrl("use/keyboard-shortcuts")).toBe(
      `${docsUrl}/use/keyboard-shortcuts`
    )
  })
})
