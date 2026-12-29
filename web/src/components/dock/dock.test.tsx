import { createRef, useRef, useState } from "react"
import {
  act,
  cleanup,
  fireEvent,
  render,
  renderHook,
  screen,
} from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, describe, expect, it, vi } from "vitest"

import { useInboxPanelStore } from "@/inbox/inbox-panel-store"

import {
  chatPaneStacked,
  clampWidth,
  dashboardActivityOpens,
  draggedWidth,
  isNarrow,
  isStacked,
  maxWidthFor,
  opensByDefault,
  parseStoredWidth,
  storedWidth,
  storeWidth,
  type WidthBounds,
} from "./card-width"
import { DockHeader } from "./dock-header"
import { DockPanel } from "./dock-panel"
import {
  announcePaneOpening,
  keepFocusThroughPaneSwitch,
  pendingPaneHeading,
  useDockFocus,
} from "./dock-focus"
import { DockToggle } from "./dock-toggle"
import {
  panelLeft,
  panelShown,
  resetOpenPanels,
  useDockPanelShown,
} from "./open-panels"
import {
  panelWidthKey,
  rememberedWidth,
  rightPanelBounds,
  type PanelSize,
} from "./panel-width"
import { ResizeHandle } from "./resize-handle"

const user = vi.hoisted((): { id: string | null } => ({ id: "u1" }))
vi.mock("@/lib/scoped-storage", () => ({
  scopedKey: (name: string) => (user.id === null ? null : `${name}:${user.id}`),
}))

const bounds: WidthBounds = { min: 320, max: 640, initial: 384 }

afterEach(() => {
  localStorage.clear()
  resetOpenPanels()
  act(() => {
    useInboxPanelStore.getState().close()
  })
  vi.useRealTimers()
})

describe("card width", () => {
  it.each([
    [2000, 640],
    [1000, 430],
    [700, 320],
  ])("caps the width at a %ipx viewport to %i", (viewport, max) => {
    expect(maxWidthFor(bounds, viewport)).toBe(max)
  })

  it.each([
    [500, 2000, 500],
    [100, 2000, 320],
    [900, 2000, 640],
    [Number.NaN, 2000, 384],
    [400.6, 2000, 401],
    [600, 1000, 430],
  ])("clamps %s at a %ipx viewport to %i", (value, viewport, width) => {
    expect(clampWidth(value, bounds, viewport)).toBe(width)
  })

  it.each([
    [null, 384],
    ["", 384],
    ["12px", 384],
    ["-5", 384],
    ["500", 500],
    ["10", 320],
    ["9999", 640],
  ])("reads a stored %j as %i", (raw, width) => {
    expect(parseStoredWidth(raw, bounds)).toBe(width)
  })

  it("stores and reads a rounded width", () => {
    storeWidth("w", 450.4)
    expect(localStorage.getItem("w")).toBe("450")
    expect(storedWidth("w", bounds)).toBe(450)
    expect(storedWidth("missing", bounds)).toBe(384)
  })

  it("falls back when storage refuses", () => {
    const get = vi
      .spyOn(Storage.prototype, "getItem")
      .mockImplementation(() => {
        throw new Error("denied")
      })
    const set = vi
      .spyOn(Storage.prototype, "setItem")
      .mockImplementation(() => {
        throw new Error("denied")
      })
    expect(storedWidth("w", bounds)).toBe(384)
    expect(() => storeWidth("w", 400)).not.toThrow()
    get.mockRestore()
    set.mockRestore()
  })

  it("decides how panels sit at each viewport", () => {
    expect(isStacked(360, 929)).toBe(true)
    expect(isStacked(360, 930)).toBe(false)
    expect(chatPaneStacked(1200)).toBe(true)
    expect(chatPaneStacked(1201)).toBe(false)
    expect(isNarrow(760)).toBe(true)
    expect(opensByDefault(760)).toBe(false)
    expect(opensByDefault(761)).toBe(true)
    expect(dashboardActivityOpens(900)).toBe(false)
    expect(dashboardActivityOpens(901)).toBe(true)
  })

  it.each([
    ["left", 400, 500, 450, 450],
    ["right", 400, 500, 450, 350],
  ] as const)("drags a %s handle", (side, start, startX, x, width) => {
    expect(draggedWidth(side, start, startX, x)).toBe(width)
  })
})

describe("open panels", () => {
  it("knows a panel is new only the first time it shows", () => {
    const { result } = renderHook(() => useDockPanelShown())
    expect(result.current).toBe(false)
    act(() => {
      expect(panelShown("a")).toBe(true)
    })
    expect(result.current).toBe(true)
    act(() => {
      expect(panelShown("a")).toBe(false)
      panelLeft("a", false)
    })
    expect(result.current).toBe(true)
    act(() => {
      panelLeft("a", false)
    })
    expect(result.current).toBe(false)
    act(() => {
      expect(panelShown("a")).toBe(true)
    })
  })

  it("keeps a panel open while the inbox covers it, until the inbox closes", () => {
    act(() => {
      useInboxPanelStore.getState().show()
      panelShown("b")
      panelLeft("b", true)
    })
    expect(panelShown("b")).toBe(false)
    act(() => {
      panelLeft("b", true)
      useInboxPanelStore.getState().close()
    })
    expect(panelShown("b")).toBe(true)
  })
})

describe("ResizeHandle", () => {
  function Handle({
    side = "left" as const,
    storageKey,
  }: {
    side?: "left" | "right"
    storageKey?: string
  }) {
    const [width, setWidth] = useState(400)
    return (
      <ResizeHandle
        width={width}
        bounds={bounds}
        onChange={setWidth}
        side={side}
        fitViewport={false}
        {...(storageKey === undefined ? {} : { storageKey })}
      />
    )
  }

  it("resizes with the keyboard and stores each change", async () => {
    const user = userEvent.setup()
    render(<Handle storageKey="dock" />)
    const handle = screen.getByRole("separator", { name: "Resize panel" })
    expect(handle).toHaveAttribute("aria-valuenow", "400")
    expect(handle).toHaveAttribute("aria-valuemax", "640")
    handle.focus()
    await user.keyboard("{ArrowLeft}")
    expect(handle).toHaveAttribute("aria-valuenow", "416")
    await user.keyboard("{Shift>}{ArrowRight}{/Shift}")
    expect(handle).toHaveAttribute("aria-valuenow", "352")
    await user.keyboard("{End}")
    expect(handle).toHaveAttribute("aria-valuenow", "640")
    await user.keyboard("{Home}")
    expect(handle).toHaveAttribute("aria-valuenow", "320")
    await user.keyboard("{Enter}")
    expect(handle).toHaveAttribute("aria-valuenow", "384")
    expect(localStorage.getItem("dock")).toBe("384")
    await user.keyboard("a")
    expect(handle).toHaveAttribute("aria-valuenow", "384")
  })

  it("widens a right handle with ArrowRight", async () => {
    const user = userEvent.setup()
    render(<Handle side="right" />)
    const handle = screen.getByRole("separator")
    handle.focus()
    await user.keyboard("{ArrowRight}")
    expect(handle).toHaveAttribute("aria-valuenow", "416")
  })

  it("resizes by dragging and stores the width when the drag ends", () => {
    render(<Handle storageKey="dock" />)
    const handle = screen.getByRole("separator")
    handle.setPointerCapture = vi.fn()
    handle.hasPointerCapture = vi.fn(() => true)
    const release = vi.fn()
    handle.releasePointerCapture = release
    fireEvent.pointerMove(handle, { clientX: 0 })
    expect(handle).toHaveAttribute("aria-valuenow", "400")
    fireEvent.pointerDown(handle, { button: 2, clientX: 500 })
    expect(handle).not.toHaveAttribute("data-dragging")
    fireEvent.pointerDown(handle, { button: 0, clientX: 500, pointerId: 1 })
    expect(handle).toHaveAttribute("data-dragging")
    expect(document.body.style.userSelect).toBe("none")
    fireEvent.pointerMove(handle, { clientX: 450 })
    expect(handle).toHaveAttribute("aria-valuenow", "450")
    expect(localStorage.getItem("dock")).toBeNull()
    fireEvent.pointerUp(handle, { pointerId: 1 })
    expect(release).toHaveBeenCalled()
    expect(localStorage.getItem("dock")).toBe("450")
    expect(document.body.style.userSelect).toBe("")
    fireEvent.pointerCancel(handle, { pointerId: 1 })
    fireEvent.doubleClick(handle)
    expect(handle).toHaveAttribute("aria-valuenow", "384")
  })
})

describe("DockPanel", () => {
  function Panel(props: {
    stacked: boolean | "container" | "sheet"
    hidden?: boolean
    isInbox?: boolean
  }) {
    return (
      <DockPanel
        panelKey="activity"
        labelledBy="title"
        size={{ kind: "activity", name: "the activity" }}
        {...props}
      >
        <h2 id="title">Activity</h2>
      </DockPanel>
    )
  }

  it.each([
    [false, true],
    ["container", true],
    [true, false],
  ] as const)(
    "offers resizing when stacked is %s: %s",
    (stacked, resizable) => {
      render(<Panel stacked={stacked} />)
      expect(
        screen.getByRole("complementary", { name: "Activity" })
      ).toBeInTheDocument()
      expect(screen.queryByRole("separator") !== null).toBe(resizable)
    }
  )

  it("folds a sheet down to its grab bar and back", async () => {
    const user = userEvent.setup()
    render(<Panel stacked="sheet" />)
    const panel = screen.getByRole("complementary")
    await user.click(screen.getByRole("button", { name: "Collapse panel" }))
    expect(panel).toHaveAttribute("data-peek")
    await user.click(screen.getByRole("button", { name: "Expand panel" }))
    expect(panel).not.toHaveAttribute("data-peek")
  })

  it("closes the inbox when it first opens and hides behind it later", () => {
    act(() => {
      useInboxPanelStore.getState().show()
    })
    render(<Panel stacked={false} />)
    expect(useInboxPanelStore.getState().open).toBe(false)
    act(() => {
      useInboxPanelStore.getState().show()
    })
    expect(screen.queryByRole("complementary")).not.toBeInTheDocument()
  })

  it("keeps the inbox open when the panel is hidden", () => {
    act(() => {
      useInboxPanelStore.getState().show()
    })
    render(<Panel stacked={false} hidden />)
    expect(useInboxPanelStore.getState().open).toBe(true)
  })
})

describe("right panel width", () => {
  afterEach(() => {
    user.id = "u1"
  })

  it.each([
    [520, 1000, { min: 360, max: 600, initial: 520 }],
    [600, 1200, { min: 360, max: 720, initial: 600 }],
    [520, 700, { min: 360, max: 420, initial: 420 }],
    [520, 400, { min: 360, max: 360, initial: 360 }],
  ])(
    "starts at %i and grows to 60%% of a %ipx area",
    (initial, area, expected) => {
      expect(rightPanelBounds(initial, area)).toEqual(expected)
    }
  )

  it.each([
    [2000, 1200],
    [1000, 440],
    [800, 360],
  ])("leaves 560px of a %ipx area to the dashboard beside it", (area, max) => {
    expect(rightPanelBounds(520, area, 560).max).toBe(max)
  })

  it("remembers a width per panel kind for each user", () => {
    const panel = rightPanelBounds(520, 1000)
    expect(panelWidthKey("chat")).toBe("observebase-panel-width-chat:u1")
    localStorage.setItem("observebase-panel-width-chat:u1", "480")
    localStorage.setItem("observebase-panel-width-inbox:u1", "9999")
    localStorage.setItem("observebase-panel-width-inspect:u1", "wide")
    expect(rememberedWidth("chat", panel)).toBe(480)
    expect(rememberedWidth("inbox", panel)).toBe(600)
    expect(rememberedWidth("inspect", panel)).toBe(520)
    expect(rememberedWidth("discussion", panel)).toBe(520)
    user.id = "u2"
    expect(rememberedWidth("chat", panel)).toBe(520)
    user.id = null
    expect(panelWidthKey("chat")).toBeNull()
    expect(rememberedWidth("chat", panel)).toBe(520)
  })
})

describe("DockPanel resizing", () => {
  const viewport = window.innerWidth

  function Panel({ size }: { size: PanelSize }) {
    return (
      <DockPanel
        panelKey={size.kind}
        labelledBy="title"
        size={size}
        stacked="container"
      >
        <h2 id="title">Panel</h2>
      </DockPanel>
    )
  }

  function resizeTo(width: number) {
    act(() => {
      window.innerWidth = width
      window.dispatchEvent(new Event("resize"))
    })
  }

  afterEach(() => {
    user.id = "u1"
    resizeTo(viewport)
  })

  it("names its handle and resizes with the keyboard, remembering the width", async () => {
    resizeTo(2000)
    const user = userEvent.setup()
    const { unmount } = render(
      <Panel size={{ kind: "chat", name: "the chat" }} />
    )
    const handle = screen.getByRole("separator", { name: "Resize the chat" })
    expect(handle).toHaveAttribute("aria-orientation", "vertical")
    expect(handle).toHaveAttribute("aria-valuenow", "520")
    expect(handle).toHaveAttribute("aria-valuemin", "360")
    expect(handle).toHaveAttribute("aria-valuemax", "1200")
    handle.focus()
    await user.keyboard("{ArrowLeft}")
    expect(handle).toHaveAttribute("aria-valuenow", "536")
    await user.keyboard("{ArrowRight}{ArrowRight}")
    expect(handle).toHaveAttribute("aria-valuenow", "504")
    await user.keyboard("{End}")
    expect(handle).toHaveAttribute("aria-valuenow", "1200")
    await user.keyboard("{Home}")
    expect(handle).toHaveAttribute("aria-valuenow", "360")
    expect(screen.getByRole("complementary")).toHaveStyle({
      "--dock-w": "360px",
    })
    expect(localStorage.getItem("observebase-panel-width-chat:u1")).toBe("360")
    unmount()

    render(<Panel size={{ kind: "chat", name: "the chat" }} />)
    expect(screen.getByRole("separator")).toHaveAttribute(
      "aria-valuenow",
      "360"
    )
  })

  it("keeps each kind and each user apart", () => {
    resizeTo(2000)
    localStorage.setItem("observebase-panel-width-chat:u1", "700")
    user.id = "u2"
    render(<Panel size={{ kind: "chat", name: "the chat" }} />)
    expect(screen.getByRole("separator")).toHaveAttribute(
      "aria-valuenow",
      "520"
    )
    cleanup()
    user.id = "u1"
    render(<Panel size={{ kind: "draft", name: "the draft", initial: 600 }} />)
    expect(screen.getByRole("separator")).toHaveAttribute(
      "aria-valuenow",
      "600"
    )
  })

  it("narrows a remembered width when the window shrinks", () => {
    resizeTo(2000)
    localStorage.setItem("observebase-panel-width-chat:u1", "1100")
    render(<Panel size={{ kind: "chat", name: "the chat" }} />)
    const handle = screen.getByRole("separator")
    expect(handle).toHaveAttribute("aria-valuenow", "1100")
    resizeTo(1400)
    expect(handle).toHaveAttribute("aria-valuenow", "830")
    expect(handle).toHaveAttribute("aria-valuemax", "830")
  })

  it("measures the area it sits in, past wrappers that only group, and keeps the dashboard column", () => {
    resizeTo(2000)
    const area = document.createElement("div")
    Object.defineProperty(area, "clientWidth", { value: 1000 })
    const wrapper = document.createElement("div")
    wrapper.style.display = "contents"
    area.append(wrapper)
    document.body.append(area)
    render(<Panel size={{ kind: "chat", name: "the chat" }} />, {
      container: wrapper,
    })
    expect(screen.getByRole("separator")).toHaveAttribute(
      "aria-valuemax",
      "440"
    )
    area.remove()
  })

  it("hands its element to an object or a function ref", () => {
    const object = createRef<HTMLElement>()
    const calls: (HTMLElement | null)[] = []
    const size = { kind: "chat", name: "the chat" }
    render(
      <>
        <DockPanel
          panelKey="a"
          labelledBy="a"
          size={size}
          stacked="container"
          ref={object}
        >
          <h2 id="a">A</h2>
        </DockPanel>
        <DockPanel
          panelKey="b"
          labelledBy="b"
          size={size}
          stacked="container"
          ref={(node) => {
            calls.push(node)
          }}
        >
          <h2 id="b">B</h2>
        </DockPanel>
      </>
    )
    expect(object.current).toBe(
      screen.getByRole("complementary", { name: "A" })
    )
    expect(calls[0]).toBe(screen.getByRole("complementary", { name: "B" }))
  })
})

describe("two panels side by side", () => {
  function Panel({ kind, beside }: { kind: string; beside?: boolean }) {
    return (
      <DockPanel
        panelKey={kind}
        labelledBy={kind}
        size={{ kind, name: kind }}
        stacked={beside === true ? "beside" : "container"}
      >
        <h2 id={kind}>{kind}</h2>
      </DockPanel>
    )
  }

  const widthOf = (name: string) =>
    screen
      .getByRole("complementary", { name })
      .style.getPropertyValue("--dock-w")

  afterEach(() => vi.unstubAllGlobals())

  it("puts a thread straight after its chat, and other panels outside the two", () => {
    render(
      <>
        <Panel kind="observation" />
        <Panel kind="thread" beside />
        <DockPanel
          panelKey="chat"
          labelledBy="chat"
          size={{ kind: "chat", name: "chat" }}
          stacked="container"
          isConversation
        >
          <h2 id="chat">chat</h2>
        </DockPanel>
      </>
    )
    const panel = (name: string) => screen.getByRole("complementary", { name })
    expect(panel("chat")).toHaveClass("order-2")
    expect(panel("thread")).toHaveClass("order-3")
    expect(panel("observation")).toHaveClass(
      "order-4",
      "[body:has(aside[data-conversation]:not([hidden]))_&]:order-1"
    )
  })

  it("shares the room beside the page, and gives a panel its own width back", () => {
    vi.stubGlobal("innerWidth", 1440)
    localStorage.setItem("observebase-panel-width-chat:u1", "500")
    localStorage.setItem("observebase-panel-width-thread:u1", "450")
    const view = render(<Panel kind="chat" />)
    expect(widthOf("chat")).toBe("500px")
    view.rerender(
      <>
        <Panel kind="chat" />
        <Panel kind="thread" beside />
      </>
    )
    expect(widthOf("thread")).toBe("450px")
    expect(widthOf("chat")).toBe("430px")
    view.rerender(<Panel kind="chat" />)
    expect(widthOf("chat")).toBe("500px")
  })

  it("lets the panel being resized take room from the other down to its least width", async () => {
    vi.stubGlobal("innerWidth", 1440)
    const keys = userEvent.setup()
    render(
      <>
        <Panel kind="chat" />
        <Panel kind="thread" beside />
      </>
    )
    screen.getByRole("separator", { name: "Resize chat" }).focus()
    await keys.keyboard("{End}{Home}")
    const widths = [widthOf("chat"), widthOf("thread")].map((width) =>
      Number.parseInt(width, 10)
    )
    expect(Math.min(...widths)).toBeGreaterThanOrEqual(360)
    expect(widths.reduce((sum, width) => sum + width, 0)).toBeLessThanOrEqual(
      1440 - 560
    )
    expect(localStorage.getItem("observebase-panel-width-thread:u1")).toBeNull()
  })
})

describe("DockHeader and DockToggle", () => {
  it("says why a disabled toggle cannot open", () => {
    const { rerender } = render(
      <DockToggle
        label="Activity"
        count={0}
        pressed={false}
        disabled
        disabledReason="Finish the layout first"
        onToggle={() => undefined}
      />
    )
    const toggle = screen.getByRole("button", { name: "Activity" })
    expect(toggle).toBeDisabled()
    expect(toggle).toHaveAttribute("title", "Finish the layout first")
    expect(toggle).toHaveAccessibleDescription("Finish the layout first")
    rerender(
      <DockToggle
        label="Activity"
        count={0}
        pressed={false}
        disabledReason="Finish the layout first"
        onToggle={() => undefined}
      />
    )
    expect(
      screen.getByRole("button", { name: "Activity" })
    ).not.toHaveAttribute("title")
  })

  it("offers back, controls and close", async () => {
    const user = userEvent.setup()
    const back = vi.fn()
    const close = vi.fn()
    render(
      <DockHeader
        headingId="h"
        headingRef={null}
        title="Edit panel"
        description="Latency"
        back={back}
        controls={<button type="button">Save</button>}
        onClose={close}
        closeLabel="Close the editor"
      />
    )
    expect(
      screen.getByRole("heading", { name: "Edit panel" })
    ).toBeInTheDocument()
    expect(screen.getByText("Latency")).not.toHaveAttribute("title")
    await user.click(screen.getByRole("button", { name: "Back to activity" }))
    await user.click(screen.getByRole("button", { name: "Close the editor" }))
    expect(back).toHaveBeenCalledOnce()
    expect(close).toHaveBeenCalledOnce()
    expect(screen.getByRole("button", { name: "Save" })).toBeInTheDocument()
  })

  it("shows only the heading without extras", () => {
    render(
      <DockHeader
        headingId="h"
        headingRef={null}
        title="Activity"
        closeLabel="Close"
      />
    )
    expect(screen.queryAllByRole("button")).toHaveLength(0)
  })

  it("toggles its panel, or closes the inbox covering it first", async () => {
    const user = userEvent.setup()
    const toggle = vi.fn()
    render(<DockToggle label="Activity" count={3} pressed onToggle={toggle} />)
    const button = screen.getByRole("button", { name: "Activity" })
    expect(button).toHaveAttribute("aria-pressed", "true")
    act(() => {
      useInboxPanelStore.getState().show()
    })
    expect(button).toHaveAttribute("aria-pressed", "false")
    await user.click(button)
    expect(useInboxPanelStore.getState().open).toBe(false)
    expect(toggle).not.toHaveBeenCalled()
    await user.click(button)
    expect(toggle).toHaveBeenCalledOnce()
  })
})

describe("useDockFocus", () => {
  function Pane({
    onClose,
    holdClose,
    active = true,
    modeKey = "",
    closeOnEscape = true,
  }: {
    onClose?: () => void
    holdClose?: () => boolean
    active?: boolean
    modeKey?: string
    closeOnEscape?: boolean
  }) {
    const pane = useRef<HTMLElement>(null)
    const heading = useRef<HTMLHeadingElement>(null)
    const { close } = useDockFocus({
      pane,
      heading,
      onClose,
      holdClose,
      active,
      modeKey,
      closeOnEscape,
    })
    return (
      <aside ref={pane} aria-labelledby="pane-title">
        <h2 id="pane-title" ref={heading} tabIndex={-1}>
          Pane
        </h2>
        <button type="button" onClick={close}>
          Done
        </button>
        <input aria-label="Inside" />
      </aside>
    )
  }

  function Page(props: Parameters<typeof Pane>[0] & { open: boolean }) {
    const { open, ...rest } = props
    return (
      <>
        <button type="button">Opener</button>
        {open ? <Pane {...rest} /> : null}
      </>
    )
  }

  it("moves focus to the heading of a pane that was announced and gives it back on close", () => {
    vi.useFakeTimers()
    const onClose = vi.fn()
    const { rerender } = render(<Page open={false} onClose={onClose} />)
    const opener = screen.getByRole("button", { name: "Opener" })
    opener.focus()
    announcePaneOpening()
    rerender(<Page open onClose={onClose} />)
    expect(screen.getByRole("heading", { name: "Pane" })).toHaveFocus()
    expect(pendingPaneHeading()).toBe(
      screen.getByRole("heading", { name: "Pane" })
    )
    act(() => {
      vi.advanceTimersByTime(2000)
    })
    expect(pendingPaneHeading()).toBeNull()
    fireEvent.keyDown(screen.getByRole("textbox", { name: "Inside" }), {
      key: "Escape",
    })
    expect(onClose).toHaveBeenCalledOnce()
    expect(opener).toHaveFocus()
  })

  it("leaves focus alone for a pane that opens unannounced", () => {
    render(<Page open={false} />)
    const opener = screen.getByRole("button", { name: "Opener" })
    opener.focus()
    render(<Pane />)
    expect(opener).toHaveFocus()
  })

  it("takes focus again when the pane changes mode, unless focus was kept", () => {
    const outside = document.createElement("button")
    document.body.append(outside)
    const { rerender } = render(<Pane modeKey="a" />)
    outside.focus()
    rerender(<Pane modeKey="b" />)
    expect(screen.getByRole("heading", { name: "Pane" })).toHaveFocus()
    outside.focus()
    keepFocusThroughPaneSwitch()
    rerender(<Pane modeKey="c" />)
    expect(outside).toHaveFocus()
    rerender(<Pane modeKey="c" active={false} />)
    outside.remove()
  })

  it("keeps the pane open while a close is held", () => {
    const onClose = vi.fn()
    render(<Pane onClose={onClose} holdClose={() => true} />)
    fireEvent.click(screen.getByRole("button", { name: "Done" }))
    fireEvent.keyDown(screen.getByRole("button", { name: "Done" }), {
      key: "Escape",
    })
    expect(onClose).not.toHaveBeenCalled()
  })

  it("ignores Escape outside the pane or when told to", () => {
    const onClose = vi.fn()
    const { unmount } = render(<Page open onClose={onClose} />)
    fireEvent.keyDown(screen.getByRole("button", { name: "Opener" }), {
      key: "Escape",
    })
    expect(onClose).not.toHaveBeenCalled()
    unmount()
    render(<Pane onClose={onClose} closeOnEscape={false} />)
    fireEvent.keyDown(screen.getByRole("button", { name: "Done" }), {
      key: "Escape",
    })
    expect(onClose).not.toHaveBeenCalled()
  })
})
