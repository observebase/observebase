import { QueryClientProvider } from "@tanstack/react-query"
import { act, renderHook, waitFor } from "@testing-library/react"
import type { KeyboardEvent, PointerEvent, ReactNode } from "react"
import { toast } from "sonner"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { testQueryClient } from "@/test/render"
import { fixture, type Partially } from "@/test/api-fixtures"
import { fakeApi, problem } from "@/test/signed-in"

import type { Block } from "./queries"
import { useArrange } from "./use-arrange"

const actor = {
  kind: "user" as const,
  id: "u1",
  name: "Ada",
  origin: "web" as const,
  run_id: null,
  client: null,
  label: "Ada",
}

function block(id: string, patch: Partially<Block> = {}): Block {
  return fixture(componentSchemas.ObservationBlock, {
    id,
    observation_id: "o1",
    kind: "text",
    state: "live",
    position: 0,
    width: "full",
    height: null,
    version: 1,
    body: { markdown: `# ${id.toUpperCase()}` },
    created_by: actor,
    agent_text: false,
    allowed_actions: ["update", "remove"],
    ...patch,
  })
}

const blocks = [
  block("a"),
  block("b", {
    kind: "panel",
    width: "half",
    position: 1,
    body: { panel: { title: "Latency" } },
  }),
  block("c", { position: 2, width: "half" }),
]

function rectOf(left: number, top: number, width: number, height: number) {
  return () => new DOMRect(left, top, width, height)
}

function list(rowPixels = 900) {
  const root = document.createElement("div")
  Object.defineProperty(root, "clientWidth", { value: rowPixels })
  const places: Record<string, [number, number, number, number]> = {
    a: [0, 0, 900, 280],
    b: [0, 300, 450, 220],
    c: [450, 300, 450, 220],
  }
  for (const [id, [left, top, width, height]] of Object.entries(places)) {
    const section = document.createElement("section")
    section.dataset.blockId = id
    section.getBoundingClientRect = rectOf(left, top, width, height)
    const handle = document.createElement("button")
    section.append(handle)
    root.append(section)
  }
  document.body.append(root)
  return root
}

function pointer(
  target: HTMLElement,
  patch: Partial<{ clientX: number; clientY: number; button: number }> = {}
) {
  return {
    button: 0,
    clientX: 0,
    clientY: 0,
    pointerId: 1,
    preventDefault: vi.fn(),
    stopPropagation: vi.fn(),
    currentTarget: target,
    ...patch,
  } as unknown as PointerEvent<HTMLElement>
}

function key(
  name: string,
  patch: Partial<{ shiftKey: boolean; altKey: boolean }> = {}
) {
  return {
    key: name,
    shiftKey: false,
    altKey: false,
    ctrlKey: false,
    metaKey: false,
    preventDefault: vi.fn(),
    ...patch,
  } as unknown as KeyboardEvent<HTMLElement>
}

function arrange(root: HTMLElement | null = list(), shown = blocks) {
  const queryClient = testQueryClient()
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return renderHook(
    () =>
      useArrange({
        observationId: "o1",
        blocks: shown,
        listRef: { current: root },
      }),
    { wrapper }
  )
}

function handleOf(root: HTMLElement, id: string) {
  const handle = root.querySelector<HTMLElement>(
    `[data-block-id="${id}"] > button`
  )
  if (handle === null) throw new Error(`no handle for ${id}`)
  return handle
}

afterEach(() => {
  document.body.replaceChildren()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe("arranging blocks", () => {
  it("moves a block with the keys and saves the new order", async () => {
    const api = fakeApi({ "PUT /observations/o1/layout": { blocks } })
    const { result } = arrange()
    act(() => {
      result.current.onKeyDown(blocks[0] as Block)(key("ArrowDown"))
    })
    expect(result.current.announcement.message).toBe("A: position 2 of 3")
    expect(result.current.blocks.map(({ id }) => id)).toEqual(["b", "a", "c"])
    await waitFor(() =>
      expect(api.sent("PUT", "/observations/o1/layout")).toHaveLength(1)
    )
    act(() => {
      result.current.moveBy(blocks[0] as Block, -1)
    })
    expect(result.current.announcement.message).toBe("A: can't move further")
  })

  it("leaves keys with modifiers and other keys alone", () => {
    fakeApi({})
    const { result } = arrange()
    const event = key("ArrowDown", { altKey: true })
    act(() => {
      result.current.onKeyDown(blocks[0] as Block)(event)
      result.current.onKeyDown(blocks[0] as Block)(key("x"))
    })
    expect(result.current.announcement.count).toBe(0)
  })

  it("resizes with shifted arrows and says what cannot change", async () => {
    fakeApi({ "PUT /observations/o1/layout": { blocks } })
    const { result } = arrange()
    act(() => {
      result.current.onKeyDown(blocks[0] as Block)(
        key("ArrowRight", { shiftKey: true })
      )
    })
    expect(result.current.announcement.message).toBe("A: can't resize further")
    act(() => {
      result.current.onKeyDown(blocks[0] as Block)(
        key("ArrowLeft", { shiftKey: true })
      )
    })
    expect(result.current.announcement.message).toBe("A: two thirds width")
    act(() => {
      result.current.onKeyDown(blocks[0] as Block)(
        key("ArrowUp", { shiftKey: true })
      )
    })
    expect(result.current.announcement.message).toBe(
      "A: has no height to change"
    )
    act(() => {
      result.current.onKeyDown(blocks[1] as Block)(
        key("ArrowDown", { shiftKey: true })
      )
    })
    expect(result.current.announcement.message).toBe(
      "Latency: half width, 260 pixels high"
    )
    await waitFor(() => expect(result.current.arranging).toBe(false))
  })

  it("sets a width and resets a height", () => {
    fakeApi({ "PUT /observations/o1/layout": { blocks } })
    const { result } = arrange()
    act(() => {
      result.current.setWidth(blocks[2] as Block, "half")
    })
    expect(result.current.announcement.message).toBe("C: can't resize further")
    act(() => {
      result.current.setWidth(blocks[2] as Block, "third")
    })
    expect(result.current.announcement.message).toBe("C: one third width")
    act(() => {
      result.current.resetHeight(blocks[1] as Block)
    })
    expect(result.current.announcement.message).toBe(
      "Latency: can't resize further"
    )
  })

  it("drags a block beside another and saves the order", async () => {
    const api = fakeApi({ "PUT /observations/o1/layout": { blocks } })
    const root = list()
    const { result } = arrange(root)
    const handle = handleOf(root, "c")
    act(() => {
      result.current.startDrag(blocks[2] as Block)(pointer(handle))
    })
    expect(result.current.dragging).toEqual({ id: "c", drop: null })
    act(() => {
      result.current.moveDrag(pointer(handle, { clientX: 100, clientY: 400 }))
    })
    expect(result.current.dragging?.drop).toEqual({
      id: "b",
      after: false,
      sideBySide: true,
    })
    act(() => {
      result.current.endDrag(pointer(handle, { clientX: 100, clientY: 400 }))
    })
    expect(result.current.announcement.message).toBe("C: position 2 of 3")
    await waitFor(() =>
      expect(api.sent("PUT", "/observations/o1/layout")).toHaveLength(1)
    )
  })

  it("drops nothing outside another block, on a cancel or without a drag", () => {
    fakeApi({})
    const root = list()
    const { result } = arrange(root)
    const handle = handleOf(root, "a")
    act(() => {
      result.current.startDrag(blocks[0] as Block)(
        pointer(handle, { button: 2 })
      )
      result.current.moveDrag(pointer(handle))
      result.current.endDrag(pointer(handle))
    })
    expect(result.current.dragging).toBeNull()
    act(() => {
      result.current.startDrag(blocks[0] as Block)(pointer(handle))
    })
    act(() => {
      result.current.endDrag(pointer(handle, { clientX: 2000, clientY: 2000 }))
    })
    act(() => {
      result.current.startDrag(blocks[0] as Block)(pointer(handle))
    })
    act(() => {
      result.current.cancelDrag()
    })
    expect(result.current.arranging).toBe(false)
    expect(result.current.announcement.count).toBe(0)
  })

  it("resizes a block by dragging its corner", async () => {
    const api = fakeApi({ "PUT /observations/o1/layout": { blocks } })
    const root = list()
    const { result } = arrange(root)
    const handle = handleOf(root, "b")
    act(() => {
      result.current.startResize(blocks[1] as Block)(
        pointer(handle, { clientX: 450, clientY: 520 })
      )
    })
    expect(result.current.arranging).toBe(true)
    act(() => {
      result.current.moveResize(pointer(handle, { clientX: 300, clientY: 600 }))
    })
    expect(result.current.blocks.find(({ id }) => id === "b")).toMatchObject({
      width: "third",
      height: 300,
    })
    act(() => {
      result.current.endResize()
    })
    expect(result.current.announcement.message).toBe(
      "Latency: one third width, 300 pixels high"
    )
    await waitFor(() =>
      expect(api.sent("PUT", "/observations/o1/layout")).toHaveLength(1)
    )
  })

  it("keeps the width in a single column and drops a cancelled resize", () => {
    fakeApi({})
    const root = list(500)
    const { result } = arrange(root)
    const handle = handleOf(root, "a")
    act(() => {
      result.current.startResize(blocks[0] as Block)(
        pointer(handle, { button: 1 })
      )
      result.current.moveResize(pointer(handle))
      result.current.endResize()
    })
    expect(result.current.arranging).toBe(false)
    act(() => {
      result.current.startResize(blocks[0] as Block)(pointer(handle))
    })
    act(() => {
      result.current.moveResize(pointer(handle, { clientX: -400 }))
    })
    expect(result.current.blocks[0]?.width).toBe("full")
    act(() => {
      result.current.cancelResize()
    })
    expect(result.current.arranging).toBe(false)
  })

  it("does nothing without a list to measure", () => {
    fakeApi({})
    const { result } = arrange(null)
    const handle = document.createElement("button")
    act(() => {
      result.current.startDrag(blocks[0] as Block)(pointer(handle))
    })
    act(() => {
      result.current.moveDrag(pointer(handle))
      result.current.endDrag(pointer(handle))
      result.current.startResize(blocks[0] as Block)(pointer(handle))
    })
    expect(result.current.arranging).toBe(false)
  })

  it("shows why a save failed and returns to the saved layout", async () => {
    const error = vi.spyOn(toast, "error")
    fakeApi({
      "PUT /observations/o1/layout": problem(409, "conflict", "changed"),
    })
    const { result } = arrange()
    act(() => {
      result.current.moveBy(blocks[0] as Block, 1)
    })
    await waitFor(() => expect(error).toHaveBeenCalled())
    await waitFor(() =>
      expect(result.current.blocks.map(({ id }) => id)).toEqual(["a", "b", "c"])
    )
  })
})
