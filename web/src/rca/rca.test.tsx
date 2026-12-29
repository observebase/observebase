import { Suspense, createRef } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { ApiError } from "@/api/errors"
import { componentSchemas } from "@/api/schema.zod.gen"
import { Toaster } from "@/components/ui/sonner"
import showPanelResult from "@/mcp-panel/fixtures/show-panel-result.json"
import { fixture } from "@/test/api-fixtures"
import { created, fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import { PublicRcaLoadError, PublicRcaPage } from "./public-rca-page"
import { publishProblem } from "./publish-problem"
import { RcaPanel } from "./rca-panel"
import { RcaRevisionPage } from "./rca-revision-page"

const frozenData = componentSchemas.PanelData.parse(
  showPanelResult.structuredContent.data
)

const actor = { name: "Ada", label: "Ada" }

function summary(
  revision: number,
  patch: {
    state?: "published" | "shared"
    allowed?: ("share" | "withdraw")[]
  } = {}
) {
  return fixture(componentSchemas.ObservationRCASummary, {
    id: `rca${revision}`,
    revision,
    title: "Checkout outage",
    state: patch.state ?? "published",
    allowed_actions: patch.allowed ?? ["share", "withdraw"],
    created_by: actor,
    created_at: "2026-11-25T15:00:00Z",
  })
}

function link(id: string, state: "active" | "expired" = "active") {
  return fixture(componentSchemas.RCAPublicLink, {
    id,
    revision: 1,
    prefix: `pre-${id}`,
    state,
    expired: state === "expired",
    expires_at: state === "expired" ? "2026-11-01T00:00:00Z" : null,
    created_by: actor,
    created_at: "2026-11-25T15:00:00Z",
  })
}

function observation(actions: ("publish" | "update")[] = ["publish"]) {
  return fixture(componentSchemas.Observation, {
    id: "o1",
    title: "Checkout outage",
    allowed_actions: actions,
  })
}

const snapshotBlock = {
  kind: "snapshot" as const,
  snapshot_id: "s1",
  title: "Errors",
  panel: { type: "timeseries", gridPos: { x: 0, y: 0, w: 12, h: 8 } },
  width: "full" as const,
}

const textBlock = {
  kind: "text" as const,
  markdown: "Root cause: **the deploy** <i>oops</i>",
  agent_text: true,
  width: "full" as const,
}

describe("publish problems", () => {
  const block = fixture(componentSchemas.ObservationBlock, {
    id: "b2",
    kind: "panel",
    position: 2,
    body: { panel: { title: "Latency" } },
  })

  function failed(path: string) {
    return new ApiError(422, "panel_failed", "failed", [
      { path, code: "query", message: "timeout" },
    ])
  }

  it.each([
    [
      failed("/blocks/2"),
      {
        text: 'The panel "Latency" could not be frozen: timeout',
        blockId: "b2",
      },
    ],
    [failed("/blocks/9"), { text: "A panel could not be frozen: timeout" }],
    [failed("/title"), { text: "A panel could not be frozen: timeout" }],
    [
      new ApiError(409, "rca_limit", "limit"),
      { text: "This observation has 50 revisions, the most it can have." },
    ],
    [
      new ApiError(409, "observation_changed", "changed"),
      {
        text: "The page changed while it was being published. Publish again.",
      },
    ],
    [
      new ApiError(413, "snapshot_too_large", "big"),
      {
        text: "A panel returned too much data to freeze. Narrow its time range and publish again.",
      },
    ],
    [new Error("x"), { text: "Could not publish" }],
  ])("explains %s", (error, expected) => {
    expect(publishProblem(error, [block])).toEqual(expected)
  })
})

function panel(
  props: Partial<Parameters<typeof RcaPanel>[0]> = {},
  options: Parameters<typeof renderSignedIn>[1] = {}
) {
  const onClose = vi.fn()
  const result = renderSignedIn(
    <>
      <Toaster />
      <RcaPanel
        observation={observation()}
        onClose={onClose}
        trigger={createRef()}
        personal={false}
        {...props}
      />
    </>,
    options
  )
  return { onClose, result }
}

describe("RcaPanel", () => {
  it("publishes the next revision and opens its links", async () => {
    let list = [summary(1)]
    const api = fakeApi({
      "GET /observations/o1/rcas": () => ({ rcas: list }),
      "POST /observations/o1/rcas": () => {
        list = [summary(2), summary(1)]
        return created({
          rca: fixture(componentSchemas.ObservationRCA, { revision: 2 }),
        })
      },
      "GET /observations/o1/rcas/2/public-links": { public_links: [] },
    })
    const { result } = panel()
    const { user } = await result

    await user.click(
      await screen.findByRole("button", { name: "Publish revision 2" })
    )
    expect(await screen.findByText("Published revision 2")).toBeInTheDocument()
    expect(
      await screen.findByRole("region", { name: "Public links of revision 2" })
    ).toBeInTheDocument()
    expect(screen.getByRole("button", { name: /^Revision 2/ })).toHaveAttribute(
      "aria-pressed",
      "true"
    )
    expect(api.sent("POST", "/observations/o1/rcas")).toHaveLength(1)
  })

  it("names the sections nobody has written and still publishes", async () => {
    const text = (id: string, markdown: string) =>
      fixture(componentSchemas.ObservationBlock, {
        id,
        kind: "text",
        body: { markdown },
      })
    const api = fakeApi({
      "GET /observations/o1/rcas": { rcas: [] },
      "POST /observations/o1/rcas": created({
        rca: fixture(componentSchemas.ObservationRCA, { revision: 1 }),
      }),
      "GET /observations/o1/rcas/1/public-links": { public_links: [] },
    })
    const { result } = panel({
      blocks: [
        text(
          "b1",
          "## Impact\n\n_Say who was affected, how, and for how long._"
        ),
        text("b2", "## Root cause\n\nThe _new_ deploy."),
        text("b3", "## Follow-ups\n\n_List what to do next._"),
      ],
    })
    const { user } = await result

    expect(
      await screen.findByText(
        /Nobody has written these sections yet: Impact, Follow-ups\./
      )
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Publish revision 1" }))
    await waitFor(() =>
      expect(api.sent("POST", "/observations/o1/rcas")).toHaveLength(1)
    )
  })

  it("names the panel that could not be frozen and shows it", async () => {
    const block = fixture(componentSchemas.ObservationBlock, {
      id: "b0",
      kind: "snapshot",
      position: 0,
    })
    fakeApi({
      "GET /observations/o1/rcas": { rcas: [] },
      "POST /observations/o1/rcas": Response.json(
        {
          error: "failed",
          code: "panel_failed",
          issues: [{ path: "/blocks/0", code: "q", message: "no data" }],
        },
        { status: 422 }
      ),
    })
    const onShowBlock = vi.fn()
    const { onClose, result } = panel({ blocks: [block], onShowBlock })
    const { user } = await result

    expect(await screen.findByText("Not published yet.")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Publish revision 1" }))
    expect(
      await screen.findByText(
        'The panel "Snapshot" could not be frozen: no data'
      )
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Show block" }))
    expect(onShowBlock).toHaveBeenCalledWith("b0")
    expect(onClose).toHaveBeenCalled()
  })

  it("creates a public link, shows it once, and revokes links", async () => {
    let links = [link("l1"), link("l2", "expired")]
    const api = fakeApi({
      "GET /observations/o1/rcas": { rcas: [summary(1)] },
      "GET /observations/o1/rcas/1/public-links": () => ({
        public_links: links,
      }),
      "POST /observations/o1/rcas/1/public-links": () => {
        links = [link("l3"), ...links]
        return created({
          link: link("l3"),
          token: "tok",
          url: "https://observebase.test/r/tok",
        })
      },
      "DELETE /observations/o1/public-links/l1": () => {
        links = links.filter((item) => item.id !== "l1")
        return undefined
      },
      "DELETE /observations/o1/public-links/l2": problem(
        500,
        "internal",
        "broken"
      ),
    })
    const { result } = panel()
    const { user } = await result

    await user.click(await screen.findByRole("button", { name: /^Revision 1/ }))
    const region = await screen.findByRole("region", {
      name: "Public links of revision 1",
    })
    expect(await within(region).findByText("Active, no expiry")).toBeVisible()
    expect(within(region).getByText("Expired")).toBeVisible()

    await user.click(
      within(region).getByRole("button", { name: "Create link" })
    )
    expect(
      await within(region).findByRole("textbox", { name: "Public link" })
    ).toHaveValue("https://observebase.test/r/tok")
    expect(within(region).getByText("Shown once")).toBeInTheDocument()
    expect(
      api.sent("POST", "/observations/o1/rcas/1/public-links")[0]?.body
    ).toEqual({ expires_at: null })
    expect(
      await within(region).findByRole("button", { name: "Copy link" })
    ).toBeInTheDocument()

    await user.click(
      within(region).getByRole("button", { name: "Revoke public link pre-l1" })
    )
    await user.click(
      within(await screen.findByRole("alertdialog")).getByRole("button", {
        name: "Revoke link",
      })
    )
    await waitFor(() =>
      expect(within(region).queryByText("pre-l1")).not.toBeInTheDocument()
    )

    await user.click(
      within(region).getByRole("button", { name: "Revoke public link pre-l2" })
    )
    const dialog = await screen.findByRole("alertdialog")
    await user.click(
      within(dialog).getByRole("button", { name: "Revoke link" })
    )
    expect(await within(dialog).findByText("Broken.")).toBeInTheDocument()
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
    )
  })

  it("opens an expired link again by changing its expiry", async () => {
    const api = fakeApi({
      "GET /observations/o1/rcas": { rcas: [summary(1)] },
      "GET /observations/o1/rcas/1/public-links": {
        public_links: [link("l2", "expired")],
      },
      "PATCH /observations/o1/public-links/l2": link("l2"),
    })
    const { result } = panel()
    const { user } = await result
    await user.click(await screen.findByRole("button", { name: /^Revision 1/ }))
    const region = await screen.findByRole("region", {
      name: "Public links of revision 1",
    })
    await user.click(
      await within(region).findByRole("button", {
        name: "Change when public link pre-l2 expires",
      })
    )
    const dialog = await screen.findByRole("dialog")
    await user.click(within(dialog).getByRole("combobox", { name: "Expires" }))
    await user.click(await screen.findByRole("option", { name: "No expiry" }))
    await user.click(
      within(dialog).getByRole("button", { name: "Save expiry" })
    )
    await waitFor(() =>
      expect(
        api.sent("PATCH", "/observations/o1/public-links/l2")
      ).toHaveLength(1)
    )
    expect(
      api.sent("PATCH", "/observations/o1/public-links/l2")[0]?.body
    ).toEqual({ expires_at: null })
  })

  it("asks for a date when the link should stop on one", async () => {
    fakeApi({
      "GET /observations/o1/rcas": { rcas: [summary(1)] },
      "GET /observations/o1/rcas/1/public-links": { public_links: [] },
    })
    const { result } = panel()
    const { user } = await result

    await user.click(await screen.findByRole("button", { name: /^Revision 1/ }))
    await user.click(await screen.findByRole("combobox", { name: "Expires" }))
    await user.click(await screen.findByRole("option", { name: "On a date" }))
    expect(screen.getByLabelText("Stops working after")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Create link" }))
    expect(await screen.findByText("Choose a date.")).toBeInTheDocument()
  })

  it("withdraws a revision after confirming", async () => {
    let list = [summary(1)]
    const api = fakeApi({
      "GET /observations/o1/rcas": () => ({ rcas: list }),
      "GET /observations/o1/rcas/1/public-links": { public_links: [] },
      "DELETE /observations/o1/rcas/1": () => {
        list = []
        return undefined
      },
    })
    const { result } = panel()
    const { user } = await result

    await user.click(await screen.findByRole("button", { name: /^Revision 1/ }))
    expect(
      screen.getByRole("link", { name: "Open revision 1" })
    ).toHaveAttribute("href", "/o/o1/rca/1")
    await user.click(screen.getByRole("button", { name: "Withdraw" }))
    await user.click(
      within(await screen.findByRole("alertdialog")).getByRole("button", {
        name: "Withdraw revision",
      })
    )
    expect(await screen.findByText("Withdrew revision 1")).toBeInTheDocument()
    expect(await screen.findByText("Not published yet.")).toBeInTheDocument()
    expect(api.sent("DELETE", "/observations/o1/rcas/1")).toHaveLength(1)
  })

  it("explains a revision that public links hold, and a refused withdrawal", async () => {
    fakeApi({
      "GET /observations/o1/rcas": {
        rcas: [summary(2), summary(1, { state: "shared", allowed: [] })],
      },
      "GET /observations/o1/rcas/1/public-links": {
        public_links: [link("l1"), link("l2"), link("l3", "expired")],
      },
      "GET /observations/o1/rcas/2/public-links": { public_links: [] },
      "DELETE /observations/o1/rcas/2": problem(
        409,
        "rca_shared",
        "it is shared"
      ),
    })
    const { result } = panel()
    const { user } = await result

    await user.click(await screen.findByRole("button", { name: /^Revision 1/ }))
    const held = screen.getByRole("button", { name: "Withdraw" })
    expect(held).toBeDisabled()
    expect(await screen.findByText("Held by 2 links")).toBeInTheDocument()
    expect(
      screen.getByText("Only Admins can read this folder.")
    ).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: /^Revision 2/ }))
    await user.click(screen.getByRole("button", { name: "Withdraw" }))
    await user.click(
      within(await screen.findByRole("alertdialog")).getByRole("button", {
        name: "Withdraw revision",
      })
    )
    expect(
      await screen.findByText(
        "It is shared. Revoke its public links below, then withdraw it."
      )
    ).toBeInTheDocument()
  })

  it.each([
    [{ privateFolder: vi.fn(), observation: observation([]) }, true],
    [{ observation: observation([]) }, false],
  ])(
    "offers Move to folder only to a private observation %#",
    async (props, offered) => {
      fakeApi({ "GET /observations/o1/rcas": { rcas: [] } })
      const { result } = panel(props)
      await result
      expect(
        await screen.findByRole("heading", { name: "RCA revisions" })
      ).toBeVisible()
      expect(
        screen.queryByText(/Move it to a shared folder to publish/) !== null
      ).toBe(offered)
      const move = screen.queryByRole("button", { name: "Move to folder" })
      expect(move !== null).toBe(offered)
    }
  )

  it("explains links that cannot be made in My Dashboards and links that cannot be read", async () => {
    fakeApi({
      "GET /observations/o1/rcas": { rcas: [summary(1, { allowed: [] })] },
      "GET /observations/o1/rcas/1/public-links": problem(
        403,
        "forbidden",
        "you cannot see these links"
      ),
    })
    const { result } = panel({ personal: true })
    const { user } = await result
    await user.click(await screen.findByRole("button", { name: /^Revision 1/ }))
    expect(
      await screen.findByText("You cannot see these links.")
    ).toBeInTheDocument()
  })

  it("offers a retry when revisions cannot load", async () => {
    let fail = true
    fakeApi({
      "GET /observations/o1/rcas": () =>
        fail ? problem(500, "internal", "down") : { rcas: [] },
    })
    const { result } = panel()
    const { user } = await result
    expect(await screen.findByText("Could not load revisions")).toBeVisible()
    fail = false
    await user.click(screen.getByRole("button", { name: /Retry/ }))
    expect(await screen.findByText("Not published yet.")).toBeInTheDocument()
  })
})

describe("RcaRevisionPage", () => {
  const rca = fixture(componentSchemas.ObservationRCA, {
    id: "rca1",
    observation_id: "o1",
    revision: 1,
    title: "Checkout outage",
    summary: "Rolled back.",
    observation_state: "resolved",
    from: "2026-11-25T14:00:00Z",
    to: "2026-11-25T15:00:00Z",
    blocks: [textBlock, snapshotBlock],
    created_by: actor,
    created_at: "2026-11-25T15:00:00Z",
  })

  it("renders a stored revision with its frozen panels and points to a newer one", async () => {
    const api = fakeApi({
      "GET /observations/o1/rcas/1": { rca },
      "GET /observations/o1/rcas": { rcas: [summary(3), summary(1)] },
      "GET /snapshots/s1": fixture(componentSchemas.Snapshot, {
        id: "s1",
        data: frozenData,
      }),
    })
    await renderSignedIn(<RcaRevisionPage observationId="o1" revision={1} />)

    expect(
      await screen.findByRole("heading", { name: "Checkout outage" })
    ).toBeVisible()
    expect(screen.getByText("Resolved")).toBeVisible()
    expect(screen.getByText("Rolled back.")).toBeVisible()
    expect(await screen.findByText("the deploy")).toBeVisible()
    expect(document.querySelector("i")).toBeNull()
    expect(await screen.findByRole("note")).toHaveTextContent(
      "Revision 3 is newer"
    )
    expect(
      screen.getByRole("link", { name: "Open revision 3" })
    ).toHaveAttribute("href", "/o/o1/rca/3")
    expect(
      screen.getByRole("link", { name: "Back to the observation" })
    ).toHaveAttribute("href", "/o/o1?rca=1")
    await waitFor(() =>
      expect(api.sent("GET", "/snapshots/s1")).toHaveLength(1)
    )
    expect(document.title).toBe("Checkout outage, revision 1 - Observebase")
  })

  it.each([
    [0, {}],
    [2, { "GET /observations/o1/rcas/2": problem(404, "not_found") }],
  ])("says when revision %i is not found", async (revision, routes) => {
    fakeApi({ "GET /observations/o1/rcas": { rcas: [] }, ...routes })
    await renderSignedIn(
      <RcaRevisionPage observationId="o1" revision={revision} />
    )
    expect(
      await screen.findByRole("heading", { name: "Revision not found" })
    ).toBeVisible()
  })

  it("offers a retry when the revision cannot load", async () => {
    fakeApi({
      "GET /observations/o1/rcas": { rcas: [] },
      "GET /observations/o1/rcas/1": problem(500, "internal", "down"),
    })
    await renderSignedIn(<RcaRevisionPage observationId="o1" revision={1} />)
    expect(
      await screen.findByText("Could not load this revision")
    ).toBeVisible()
  })
})

describe("PublicRcaPage", () => {
  it("renders the shared revision from the public routes only", async () => {
    const api = fakeApi({
      "GET /public/tok/rca": fixture(componentSchemas.PublicRCA, {
        revision: 2,
        title: "Checkout outage",
        observation_state: "open",
        from: null,
        to: null,
        blocks: [snapshotBlock, { ...textBlock, agent_text: false }],
        published_by: "Ada",
        created_at: "2026-11-25T15:00:00Z",
        superseded_by: null,
      }),
      "GET /public/tok/rca/snapshots/s1": frozenData,
    })
    await renderSignedIn(
      <Suspense fallback="loading">
        <PublicRcaPage token="tok" />
      </Suspense>
    )
    expect(
      await screen.findByRole("heading", { name: "Checkout outage" })
    ).toBeVisible()
    expect(screen.getByText("Open at publish time")).toBeVisible()
    expect(screen.getByText("Frozen when published")).toBeVisible()
    expect(screen.queryByRole("note")).not.toBeInTheDocument()
    await waitFor(() =>
      expect(api.sent("GET", "/public/tok/rca/snapshots/s1")).toHaveLength(1)
    )
    expect(
      api.requests.every((request) => request.path.startsWith("/public/"))
    ).toBe(true)
  })

  it("offers a retry when the shared revision cannot load", async () => {
    const onRetry = vi.fn()
    const { user } = await renderSignedIn(
      <PublicRcaLoadError
        error={new ApiError(500, "internal", "down")}
        retrying={false}
        onRetry={onRetry}
      />
    )
    expect(screen.getByText("Could not load this RCA")).toBeVisible()
    await user.click(screen.getByRole("button", { name: /Retry/ }))
    expect(onRetry).toHaveBeenCalled()
  })
})
