import { QueryClientProvider } from "@tanstack/react-query"
import {
  act,
  fireEvent,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import type uPlot from "uplot"
import { afterEach, describe, expect, it, vi } from "vitest"

import { annotationKeys } from "@/api/keys"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { problem, serveApi } from "@/test/api-routes"
import { renderAuthed } from "@/test/authed-render"
import { must } from "@/test/must"
import { testQueryClient } from "@/test/render"

import { AnnotationActionsProvider, useAnnotationActions } from "./actions"
import { AddAnnotationItem } from "./annotation-controls"
import { AnnotationFilterItem, useTagFilter } from "./annotation-filter"
import { AnnotationLayer } from "./annotation-layer"
import { validateEdit, validateNew, type Fields } from "./form"
import { annotateGesture } from "./gesture"
import {
  annotationsFor,
  cardLeft,
  clusterFlags,
  linkParts,
  markerSpans,
  selectedRangeId,
} from "./markers"
import { annotationMarkersPlugin } from "./markers-plugin"
import {
  annotationActivityQuery,
  useDashboardAnnotations,
  useKnownAnnotationTags,
  type Annotation,
} from "./queries"
import { parseAnnotationTime, timeWithZone, zoneLabel } from "./time"

const dashboardId = "d1"

function annotation(partial: Partial<Annotation>): Annotation {
  return {
    id: "a1",
    dashboard_id: dashboardId,
    panel_id: null,
    time_from: "2026-12-04T10:00:00Z",
    time_to: null,
    text: "Deploy",
    tags: [],
    created_by: "u1",
    created_by_name: "Ada",
    actor: {
      kind: "user",
      id: "u1",
      name: "Ada",
      label: "Ada",
      origin: null,
      client: null,
      acting_for: null,
      agent: null,
      run_id: null,
    },
    created_at: "2026-12-04T10:00:00Z",
    ...partial,
  }
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("annotation times", () => {
  const now = Date.parse("2026-12-04T12:00:00Z")

  it.each([
    ["2026-11-18 14:22", "UTC", Date.parse("2026-11-18T14:22:00Z")],
    ["2026-11-18T14:22:05", "UTC", Date.parse("2026-11-18T14:22:05Z")],
    ["2026-11-18 14:22", "Asia/Kolkata", Date.parse("2026-11-18T08:52:00Z")],
    ["now-1h", "UTC", now - 3_600_000],
    ["", "UTC", null],
    ["2026-02-30 10:00", "UTC", null],
    ["2200-01-01 00:00", "UTC", null],
    ["soon", "UTC", null],
  ])("reads %j in %s", (input, zone, ms) => {
    expect(parseAnnotationTime(input, zone, now)).toBe(ms)
  })

  it("reads a wall time in the browser zone without a zone", () => {
    expect(parseAnnotationTime("2026-11-18 14:22", undefined, now)).toBe(
      new Date(2026, 10, 18, 14, 22).getTime()
    )
  })

  it("names the zone with the time", () => {
    expect(zoneLabel(0, "UTC")).toBe("UTC")
    expect(timeWithZone("2026-11-18T14:22:00Z", "UTC")).toBe(
      "2026-11-18 14:22:00 UTC"
    )
    expect(timeWithZone("nope", "UTC")).toBe("nope")
  })
})

describe("annotation form", () => {
  const fields: Fields = {
    text: " Deploy ",
    tags: "Incident, db db",
    from: "2026-11-18 14:22",
    to: "",
    scope: "dashboard",
  }
  const where = { dashboardId, panelId: "p1" }
  const now = Date.parse("2026-12-04T12:00:00Z")

  it("builds a moment on the dashboard with clean tags", () => {
    expect(validateNew(fields, where, "UTC", now)).toEqual({
      ok: true,
      body: {
        dashboard_id: dashboardId,
        time_from: "2026-11-18T14:22:00.000Z",
        text: "Deploy",
        tags: ["incident", "db"],
      },
    })
  })

  it("builds a range on a panel or on every dashboard", () => {
    const panel = validateNew(
      { ...fields, to: "2026-11-18 15:00", scope: "panel" },
      where,
      "UTC",
      now
    )
    expect(panel).toMatchObject({
      ok: true,
      body: { panel_id: "p1", time_to: "2026-11-18T15:00:00.000Z" },
    })
    const global = validateNew(
      { ...fields, scope: "global" },
      where,
      "UTC",
      now
    )
    expect(global).toMatchObject({ ok: true, body: { dashboard_id: null } })
  })

  it.each([
    [{ text: " " }, { text: "Enter what happened." }],
    [{ text: "x".repeat(2001) }, { text: "Use at most 2000 characters." }],
    [{ tags: "a b c d e f g h i j k" }, { tags: "Use at most 10 tags." }],
    [
      { tags: "ok -bad" },
      { tags: expect.stringContaining(": -bad") as string },
    ],
    [
      { from: "later" },
      { from: expect.stringContaining("Enter a time") as string },
    ],
    [
      { to: "later" },
      { to: expect.stringContaining("leave it empty") as string },
    ],
    [
      { to: "2026-11-18 14:00" },
      { to: "The end must not be before the start." },
    ],
  ])("refuses %j", (patch, errors) => {
    expect(validateNew({ ...fields, ...patch }, where, "UTC", now)).toEqual({
      ok: false,
      errors,
    })
  })

  it("checks an edit's text and tags", () => {
    expect(validateEdit({ text: " New ", tags: "a,b" })).toEqual({
      ok: true,
      body: { text: "New", tags: ["a", "b"] },
    })
    expect(validateEdit({ text: "", tags: "-x" })).toEqual({
      ok: false,
      errors: {
        text: "Enter what happened.",
        tags: expect.stringContaining("-x") as string,
      },
    })
  })
})

describe("markers", () => {
  const range = {
    fromMs: Date.parse("2026-12-04T10:00:00Z"),
    toMs: Date.parse("2026-12-04T11:00:00Z"),
    width: 600,
  }

  it("keeps annotations for the panel or the whole dashboard, by tag", () => {
    const list = [
      annotation({ id: "all", tags: ["deploy"] }),
      annotation({ id: "empty", panel_id: "" }),
      annotation({ id: "mine", panel_id: "p1", tags: ["db"] }),
      annotation({ id: "other", panel_id: "p2" }),
    ]
    expect(annotationsFor(list, "p1", undefined).map((a) => a.id)).toEqual([
      "all",
      "empty",
      "mine",
    ])
    expect(annotationsFor(list, "p1", []).map((a) => a.id)).toEqual([
      "all",
      "empty",
      "mine",
    ])
    expect(annotationsFor(list, "p1", ["db"]).map((a) => a.id)).toEqual([
      "mine",
    ])
  })

  it("places moments and ranges inside the visible time, left to right", () => {
    const spans = markerSpans(
      [
        annotation({ id: "late", time_from: "2026-12-04T10:30:00Z" }),
        annotation({
          id: "range",
          time_from: "2026-12-04T09:00:00Z",
          time_to: "2026-12-04T10:15:00Z",
        }),
        annotation({ id: "before", time_from: "2026-12-04T09:00:00Z" }),
        annotation({ id: "bad", time_from: "nope" }),
        annotation({ id: "badEnd", time_to: "nope" }),
        annotation({
          id: "rangeAfter",
          time_from: "2026-12-04T12:00:00Z",
          time_to: "2026-12-04T13:00:00Z",
        }),
      ],
      range
    )
    expect(spans.map((span) => [span.annotation.id, span.x, span.x2])).toEqual([
      ["range", 0, 150],
      ["late", 300, null],
    ])
    expect(markerSpans([annotation({})], { ...range, width: 0 })).toEqual([])
    expect(
      markerSpans([annotation({})], { ...range, toMs: range.fromMs })
    ).toEqual([])
  })

  it("clusters close flags with the newest first", () => {
    const flags = clusterFlags([
      {
        annotation: annotation({ id: "a", time_from: "2026-12-04T10:00:00Z" }),
        x: 10,
        x2: null,
      },
      {
        annotation: annotation({ id: "b", time_from: "2026-12-04T10:01:00Z" }),
        x: 15,
        x2: null,
      },
      { annotation: annotation({ id: "c" }), x: 40, x2: null },
    ])
    expect(
      flags.map((flag) => [flag.x, flag.annotations.map((a) => a.id)])
    ).toEqual([
      [10, ["b", "a"]],
      [40, ["c"]],
    ])
  })

  it("links only http(s) and same-origin paths", () => {
    expect(
      linkParts(
        "See https://x.io/a, /d/1. or //evil.io javascript:alert(1) http://[bad",
        "https://o.io"
      )
    ).toEqual([
      { text: "See " },
      { text: "https://x.io/a", href: "https://x.io/a" },
      { text: ", " },
      { text: "/d/1", href: "/d/1" },
      { text: ". or //evil.io javascript:alert(1) http://[bad" },
    ])
  })

  it("opens a root-relative link in the current workspace", () => {
    expect(
      linkParts(
        "See /d/1, /w/payments/d/3 and /w/other/d/2",
        "https://o.io",
        "/w/payments"
      )
    ).toEqual([
      { text: "See " },
      { text: "/d/1", href: "/w/payments/d/1" },
      { text: ", " },
      { text: "/w/payments/d/3", href: "/w/payments/d/3" },
      { text: " and " },
      { text: "/w/other/d/2", href: "/w/other/d/2" },
    ])
  })

  it.each([
    [100, 280, 1000, 0],
    [500, 280, 1000, 360],
    [990, 280, 1000, 720],
    [10, 280, 100, 0],
  ])("keeps a card for a flag at %i inside the area", (x, card, area, left) => {
    expect(cardLeft(x, card, area)).toBe(left)
  })
})

describe("AnnotationLayer", () => {
  const props = {
    fromMs: Date.parse("2026-12-04T10:00:00Z"),
    toMs: Date.parse("2026-12-04T11:00:00Z"),
    left: 0,
    top: 0,
    width: 600,
    height: 200,
    zone: "UTC",
  }

  it("draws nothing without visible annotations", () => {
    const { container } = render(
      <AnnotationLayer annotations={[]} {...props} />
    )
    expect(container).toBeEmptyDOMElement()
  })

  it("opens a card with the annotations under a flag and lets an Admin change them", async () => {
    const list = [
      annotation({
        id: "a",
        text: "Deploy see https://x.io",
        tags: ["deploy"],
        time_to: "2026-12-04T10:05:00Z",
        created_by: "u9",
      }),
      annotation({
        id: "b",
        time_from: "2026-12-04T10:00:30Z",
        dashboard_id: null,
        actor: null,
        text: "Cut /d/9",
      }),
    ]
    serveApi({ "DELETE /annotations/a": null })
    const { user } = renderAuthed(
      <AnnotationActionsProvider
        dashboardId={dashboardId}
        zone="UTC"
        panelTitle={(id) => id}
        canEdit
        principal={{ id: "u1", role: "admin" }}
      >
        <AnnotationLayer annotations={list} {...props} />
      </AnnotationActionsProvider>
    )
    const flag = await screen.findByRole("button", {
      name: "Annotation: Cut /d/9, 2026-12-04 10:00:30 and 1 more",
    })
    fireEvent.pointerOver(flag, { pointerType: "mouse" })
    const card = await screen.findByRole("group", { name: "Annotation" })
    expect(
      within(card).getByText("Unknown · Every dashboard")
    ).toBeInTheDocument()
    expect(
      within(card).getByText(
        "2026-12-04 10:00:00 UTC to 2026-12-04 10:05:00 UTC"
      )
    ).toBeInTheDocument()
    expect(
      within(card).getByRole("link", { name: "https://x.io" })
    ).toHaveAttribute("target", "_blank")
    expect(
      within(card).getByRole("link", { name: "/d/9" })
    ).not.toHaveAttribute("target")
    expect(within(card).getByText("deploy")).toBeInTheDocument()
    fireEvent.click(
      must(within(card).getAllByRole("button", { name: "Edit" })[0])
    )
    expect(
      await screen.findByRole("dialog", { name: "Edit annotation" })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole("group", { name: "Annotation" })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Cancel" }))

    fireEvent.pointerOver(flag, { pointerType: "mouse" })
    fireEvent.click(
      must(
        within(await screen.findByRole("group")).getAllByRole("button", {
          name: "Delete",
        })[1]
      )
    )
    const dialog = await screen.findByRole("alertdialog")
    expect(
      within(dialog).getByText("Removed from this dashboard")
    ).toBeInTheDocument()
    await user.click(within(dialog).getByRole("button", { name: "Delete" }))
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
    )
  })

  it("keeps a card open when its flag is clicked, after a hover or from closed", async () => {
    const user = userEvent.setup()
    renderAuthed(<AnnotationLayer annotations={[annotation({})]} {...props} />)
    const flag = await screen.findByRole("button", {
      name: /Annotation: Deploy/,
    })
    await user.click(flag)
    expect(flag).toHaveAttribute("aria-expanded", "true")
    await user.click(flag)
    expect(flag).toHaveAttribute("aria-expanded", "true")
    await user.keyboard("{Escape}")
    expect(flag).toHaveAttribute("aria-expanded", "false")
  })

  it("opens on hover and focus and closes on Escape, scroll and leaving", async () => {
    renderAuthed(<AnnotationLayer annotations={[annotation({})]} {...props} />)
    const flag = await screen.findByRole("button", {
      name: /Annotation: Deploy/,
    })
    fireEvent.pointerOver(flag, { pointerType: "mouse" })
    expect(flag).toHaveAttribute("aria-expanded", "true")
    expect(
      screen.queryByRole("button", { name: "Edit" })
    ).not.toBeInTheDocument()
    fireEvent.pointerOut(flag, {
      pointerType: "mouse",
      relatedTarget: document.body,
    })
    expect(flag).toHaveAttribute("aria-expanded", "false")
    act(() => flag.focus())
    expect(flag).toHaveAttribute("aria-expanded", "true")
    fireEvent.keyDown(flag, { key: "Escape" })
    expect(flag).toHaveAttribute("aria-expanded", "false")
    fireEvent.click(flag)
    expect(flag).toHaveAttribute("aria-expanded", "true")
    fireEvent.scroll(window)
    expect(flag).toHaveAttribute("aria-expanded", "false")
    fireEvent.click(flag)
    fireEvent.blur(flag, { relatedTarget: document.body })
    expect(flag).toHaveAttribute("aria-expanded", "false")
  })
})

describe("AnnotationActionsProvider", () => {
  function Opener({ panelId }: { panelId?: string }) {
    const actions = useAnnotationActions()
    return (
      <button
        type="button"
        onClick={() =>
          actions?.add({
            fromMs: Date.parse("2026-11-18T14:22:00Z"),
            ...(panelId === undefined ? {} : { panelId }),
          })
        }
      >
        Annotate
      </button>
    )
  }

  function renderProvider(
    role: "editor" | "commenter",
    panelId?: string,
    browserTime = false
  ) {
    return renderAuthed(
      <AnnotationActionsProvider
        dashboardId={dashboardId}
        zone={browserTime ? undefined : "UTC"}
        panelTitle={(id) => `Title ${id}`}
        canEdit
        principal={{ id: "u1", role }}
      >
        <Opener {...(panelId === undefined ? {} : { panelId })} />
        <AddFromMore />
      </AnnotationActionsProvider>
    )
  }

  it("names no zone when the times are in the browser's own", async () => {
    serveApi({})
    const { user } = renderProvider("editor", "p1", true)
    await user.click(await screen.findByRole("button", { name: "Annotate" }))
    const dialog = await screen.findByRole("dialog", { name: "Add annotation" })
    expect(within(dialog).queryByText(/Times are in/)).toBeNull()
  })

  it("adds an annotation on a panel after checking the fields", async () => {
    const api = serveApi({ "POST /annotations": {} })
    const { user } = renderProvider("editor", "p1")
    await user.click(await screen.findByRole("button", { name: "Annotate" }))
    const dialog = await screen.findByRole("dialog", { name: "Add annotation" })
    expect(within(dialog).getByLabelText("From")).toHaveValue(
      "2026-11-18 14:22:00"
    )
    expect(within(dialog).getByText(/Times are in UTC/)).toBeInTheDocument()
    expect(within(dialog).getByRole("combobox")).toHaveTextContent(
      "Panel: Title p1"
    )
    await user.click(within(dialog).getByRole("button", { name: "Add" }))
    expect(within(dialog).getByRole("alert")).toHaveTextContent(
      "Enter what happened."
    )
    expect(api.calls("POST", "/annotations")).toHaveLength(0)

    await user.type(within(dialog).getByLabelText("What happened"), "Deploy")
    await user.type(
      within(dialog).getByLabelText("To (optional)"),
      "2026-11-18 14:30"
    )
    await user.type(within(dialog).getByLabelText("Tags"), "deploy")
    await user.click(within(dialog).getByRole("combobox"))
    await user.click(
      await screen.findByRole("option", { name: "Every dashboard" })
    )
    await user.click(within(dialog).getByRole("button", { name: "Add" }))
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument()
    )
    expect(api.calls("POST", "/annotations")[0]?.body).toEqual({
      dashboard_id: null,
      time_from: "2026-11-18T14:22:00.000Z",
      time_to: "2026-11-18T14:30:00.000Z",
      text: "Deploy",
      tags: ["deploy"],
    })
  })

  it("shows a refused add and offers to try again", async () => {
    serveApi({
      "POST /annotations": problem(403, "forbidden", "You cannot annotate."),
    })
    const { user } = renderProvider("commenter")
    await user.click(await screen.findByRole("button", { name: "More" }))
    await user.click(
      await screen.findByRole("menuitem", { name: "Add annotation" })
    )
    const dialog = await screen.findByRole("dialog", { name: "Add annotation" })
    expect(within(dialog).queryByRole("combobox")).not.toBeInTheDocument()
    await user.type(within(dialog).getByLabelText("What happened"), "Deploy")
    await user.click(within(dialog).getByRole("button", { name: "Add" }))
    expect(
      await within(dialog).findByText("You cannot annotate.")
    ).toBeInTheDocument()
    expect(
      within(dialog).getByRole("button", { name: "Try again" })
    ).toBeInTheDocument()
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument()
    )
  })
})

function AddFromMore() {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger>More</DropdownMenuTrigger>
      <DropdownMenuContent>
        <AddAnnotationItem />
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

describe("editing and deleting", () => {
  function Editor({ item }: { item: Annotation }) {
    const actions = useAnnotationActions()
    return (
      <>
        <p>{actions?.canChange(item) ? "can change" : "cannot change"}</p>
        <button type="button" onClick={() => actions?.edit(item)}>
          Edit it
        </button>
        <button type="button" onClick={() => actions?.remove(item)}>
          Delete it
        </button>
      </>
    )
  }

  function renderEditor(item: Annotation) {
    return renderAuthed(
      <AnnotationActionsProvider
        dashboardId={dashboardId}
        zone="UTC"
        panelTitle={(id) => id}
        canEdit={false}
        principal={{ id: "u1", role: "editor" }}
      >
        <Editor item={item} />
        <AddFromMore />
      </AnnotationActionsProvider>
    )
  }

  it("lets only the author or an Admin change an annotation", async () => {
    const { user } = renderEditor(annotation({ created_by: "u2" }))
    expect(await screen.findByText("cannot change")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "More" }))
    expect(
      screen.queryByRole("menuitem", { name: "Add annotation" })
    ).not.toBeInTheDocument()
  })

  it("saves changed text and tags, and closes when nothing changed", async () => {
    const api = serveApi({ "PATCH /annotations/a1": {} })
    const { user } = renderEditor(annotation({ tags: ["a"] }))
    expect(await screen.findByText("can change")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Edit it" }))
    let dialog = await screen.findByRole("dialog", { name: "Edit annotation" })
    await user.click(within(dialog).getByRole("button", { name: "Save" }))
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument()
    )
    expect(api.calls("PATCH", "/annotations/a1")).toHaveLength(0)

    await user.click(screen.getByRole("button", { name: "Edit it" }))
    dialog = await screen.findByRole("dialog", { name: "Edit annotation" })
    const text = within(dialog).getByLabelText("What happened")
    await user.clear(text)
    await user.click(within(dialog).getByRole("button", { name: "Save" }))
    expect(within(dialog).getByRole("alert")).toHaveTextContent(
      "Enter what happened."
    )
    await user.type(text, "Rollback")
    await user.type(within(dialog).getByLabelText("Tags"), " b")
    await user.click(within(dialog).getByRole("button", { name: "Save" }))
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument()
    )
    expect(api.calls("PATCH", "/annotations/a1")[0]?.body).toEqual({
      text: "Rollback",
      tags: ["a", "b"],
    })
  })

  it("shows a refused edit", async () => {
    serveApi({ "PATCH /annotations/a1": problem(500, "internal", "Boom.") })
    const { user } = renderEditor(annotation({}))
    await user.click(await screen.findByRole("button", { name: "Edit it" }))
    const dialog = await screen.findByRole("dialog", {
      name: "Edit annotation",
    })
    await user.type(within(dialog).getByLabelText("What happened"), "!")
    await user.click(within(dialog).getByRole("button", { name: "Save" }))
    expect(await within(dialog).findByText("Boom.")).toBeInTheDocument()
  })

  it("keeps the delete dialog open with the refusal", async () => {
    serveApi({ "DELETE /annotations/a1": problem(500, "internal", "Boom.") })
    const { user } = renderEditor(annotation({ dashboard_id: null }))
    await user.click(await screen.findByRole("button", { name: "Delete it" }))
    const dialog = await screen.findByRole("alertdialog")
    expect(
      within(dialog).getByText("Removed from every dashboard")
    ).toBeInTheDocument()
    await user.click(within(dialog).getByRole("button", { name: "Delete" }))
    expect(await within(dialog).findByText("Boom.")).toBeInTheDocument()
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
    )
  })
})

describe("annotation tag filter", () => {
  const path = "/d/$dashboardId/{-$slug}"

  function FilterInMenu() {
    const filter = useTagFilter(dashboardId)
    return filter === null ? null : (
      <DropdownMenu>
        <DropdownMenuTrigger>More</DropdownMenuTrigger>
        <DropdownMenuContent>
          <AnnotationFilterItem filter={filter} />
        </DropdownMenuContent>
      </DropdownMenu>
    )
  }

  it("filters the dashboard's annotations by the tags in view", async () => {
    const queryClient = testQueryClient()
    queryClient.setQueryData(
      annotationKeys.range(dashboardId, "now-1h", "now"),
      [
        annotation({ tags: ["deploy", "db"] }),
        annotation({ id: "a2", tags: ["db"] }),
      ]
    )
    const { user, router } = renderAuthed(<FilterInMenu />, {
      path,
      url: `/d/${dashboardId}?ann=gone`,
      queryClient,
    })
    await user.click(await screen.findByRole("button", { name: "More" }))
    await screen.findByRole("menuitem", { name: "Annotations: gone" })
    await user.keyboard("{ArrowDown}{ArrowRight}")
    await screen.findByRole("menuitemcheckbox", { name: "db" })
    expect(
      screen.getAllByRole("menuitemcheckbox").map((item) => item.textContent)
    ).toEqual(["All annotations", "db", "deploy", "gone"])
    await user.click(screen.getByRole("menuitemcheckbox", { name: "db" }))
    await waitFor(() =>
      expect(router.state.location.search).toEqual({ ann: "gone,db" })
    )
    await user.click(screen.getByRole("menuitemcheckbox", { name: "gone" }))
    await waitFor(() =>
      expect(router.state.location.search).toEqual({ ann: "db" })
    )
    await user.click(
      screen.getByRole("menuitemcheckbox", { name: "All annotations" })
    )
    await waitFor(() => expect(router.state.location.search).toEqual({}))
  })

  it("filters by tag from the More menu, with its whole label", async () => {
    const queryClient = testQueryClient()
    queryClient.setQueryData(
      annotationKeys.range(dashboardId, "now-1h", "now"),
      [annotation({ tags: ["deploy"] })]
    )
    const { user, router } = renderAuthed(<FilterInMenu />, {
      path,
      url: `/d/${dashboardId}`,
      queryClient,
    })
    await user.click(await screen.findByRole("button", { name: "More" }))
    await screen.findByRole("menuitem", { name: "Annotations: All" })
    await user.keyboard("{ArrowDown}{ArrowRight}")
    await screen.findByRole("menuitemcheckbox", { name: "deploy" })
    await user.keyboard("{ArrowDown}{Enter}")
    await waitFor(() =>
      expect(router.state.location.search).toEqual({ ann: "deploy" })
    )
  })

  it("has no filter without tags", async () => {
    const { container } = renderAuthed(<FilterInMenu />, {
      path,
      url: `/d/${dashboardId}`,
    })
    await waitFor(() => expect(container).toBeEmptyDOMElement())
  })
})

describe("annotation queries", () => {
  function wrapper(queryClient = testQueryClient()) {
    return ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    )
  }

  it("loads a saved dashboard's annotations for the time range", async () => {
    const api = serveApi({
      "GET /annotations": { annotations: [annotation({})], next_cursor: null },
    })
    const { result } = renderHook(
      () =>
        useDashboardAnnotations({
          source: { kind: "version", dashboardId, version: 3 },
          from: "2026-12-04T10:00:00Z",
          to: "2026-12-04T11:00:00Z",
          timezone: "UTC",
          refreshMs: null,
        }),
      { wrapper: wrapper() }
    )
    await waitFor(() => expect(result.current).toHaveLength(1))
    const search = new URLSearchParams(api.sent[0]?.search)
    expect(search.get("dashboard_id")).toBe(dashboardId)
    expect(search.get("from")).toBe("2026-12-04T10:00:00.000Z")
  })

  it("loads nothing for an unsaved source or an empty range", () => {
    const api = serveApi({})
    const draft = renderHook(
      () =>
        useDashboardAnnotations({
          source: { kind: "draft" } as never,
          from: "now-1h",
          to: "now",
          timezone: undefined,
          refreshMs: undefined,
        }),
      { wrapper: wrapper() }
    )
    const backwards = renderHook(
      () =>
        useDashboardAnnotations({
          source: { kind: "version", dashboardId, version: 3 },
          from: "now",
          to: "now-1h",
          timezone: undefined,
          refreshMs: undefined,
        }),
      { wrapper: wrapper() }
    )
    expect(draft.result.current).toBeUndefined()
    expect(backwards.result.current).toBeUndefined()
    expect(api.sent).toHaveLength(0)
  })

  it("follows every page of a dashboard's annotation activity", async () => {
    serveApi({
      "GET /annotations": (request: Request) =>
        new URL(request.url).searchParams.get("cursor") === "c2"
          ? { annotations: [annotation({ id: "a3" })], next_cursor: null }
          : {
              annotations: [
                annotation({ id: "a1" }),
                annotation({ id: "a2", dashboard_id: null }),
              ],
              next_cursor: "c2",
            },
    })
    const list = await testQueryClient().query(
      annotationActivityQuery(dashboardId)
    )
    expect(list.map((item) => item.id)).toEqual(["a1", "a3"])
  })

  it("collects the known tags from cached ranges", () => {
    const queryClient = testQueryClient()
    const { result } = renderHook(() => useKnownAnnotationTags(dashboardId), {
      wrapper: wrapper(queryClient),
    })
    expect(result.current).toEqual([])
    act(() => {
      queryClient.setQueryData(annotationKeys.range(dashboardId, "a", "b"), [
        annotation({ tags: ["z", "a"] }),
      ])
    })
    expect(result.current).toEqual(["a", "z"])
  })
})

describe("plot plugins", () => {
  function plot(
    over: HTMLElement,
    scales: object = { x: { min: 1_764_842_400, max: 1_764_846_000 } }
  ) {
    const ctx = {
      save: vi.fn(),
      restore: vi.fn(),
      beginPath: vi.fn(),
      rect: vi.fn(),
      clip: vi.fn(),
      fillRect: vi.fn(),
      moveTo: vi.fn(),
      lineTo: vi.fn(),
      stroke: vi.fn(),
    }
    const u = {
      over,
      posToVal: (x: number) => 1000 + x,
      scales,
      bbox: { left: 10, top: 5, width: 600, height: 200 },
      ctx,
    } as unknown as uPlot
    return { u, ctx }
  }

  function run<T extends (...args: never[]) => void>(
    hook: T | (T | undefined)[] | undefined,
    ...args: Parameters<T>
  ) {
    for (const each of [hook].flat()) each?.(...args)
  }

  it("annotates a modifier click but not a drag", () => {
    const onAnnotate = vi.fn()
    let enabled = true
    const gesture = annotateGesture(() => (enabled ? onAnnotate : undefined))
    const over = document.createElement("div")
    run(gesture.hooks.init, plot(over).u, {} as uPlot.Options, [])
    fireEvent.mouseDown(over, { clientX: 20, clientY: 5, metaKey: true })
    fireEvent.mouseUp(document, { clientX: 21, clientY: 5 })
    expect(onAnnotate).toHaveBeenCalledWith({ fromMs: 1_020_000 })
    expect(gesture.consumeSelect()).toBe(false)

    fireEvent.mouseDown(over, { clientX: 20, clientY: 5, ctrlKey: true })
    fireEvent.mouseUp(document, { clientX: 60, clientY: 5 })
    expect(onAnnotate).toHaveBeenCalledOnce()
    expect(gesture.consumeSelect()).toBe(true)

    enabled = false
    fireEvent.mouseDown(over, { clientX: 20, clientY: 5, metaKey: true })
    expect(gesture.consumeSelect()).toBe(false)
  })

  it("paints annotation bands and lines and reports where the plot is", () => {
    const onPlace = vi.fn()
    const plugin = annotationMarkersPlugin(
      () => [
        annotation({
          time_from: "2025-12-04T10:10:00Z",
          time_to: "2025-12-04T10:20:00Z",
        }),
        annotation({ id: selectedRangeId, time_from: "2025-12-04T10:30:00Z" }),
      ],
      onPlace
    )
    const { u, ctx } = plot(document.createElement("div"))
    run(plugin.hooks.draw, u)
    expect(ctx.fillRect).toHaveBeenCalledOnce()
    expect(ctx.stroke).toHaveBeenCalledTimes(2)
    expect(onPlace).toHaveBeenCalledWith(
      expect.objectContaining({
        fromMs: 1_764_842_400_000,
        toMs: 1_764_846_000_000,
      })
    )
    run(plugin.hooks.destroy, u)
    expect(onPlace).toHaveBeenLastCalledWith(null)
    onPlace.mockClear()
    run(plugin.hooks.draw, plot(document.createElement("div"), { x: {} }).u)
    expect(onPlace).not.toHaveBeenCalled()
  })
})
