import { createRef } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { Message } from "@/comments/thread-queries"
import { Toaster } from "@/components/ui/sonner"
import showPanelResult from "@/mcp-panel/fixtures/show-panel-result.json"
import type { DataPanel } from "@/spec"
import { fixture } from "@/test/api-fixtures"
import {
  created,
  editor,
  fakeApi,
  problem,
  renderSignedIn,
} from "@/test/signed-in"

import { AddToObservationPanel } from "./add-to-observation-panel"
import { AddToPage, blocksOfMessage } from "./add-to-page"
import { keepPlace } from "./kept-place"
import { addedBlock } from "./just-added"
import type { Block, Observation } from "./queries"

const panel = {
  ...showPanelResult.structuredContent.panel,
  id: "p1",
  gridPos: { x: 0, y: 0, w: 12, h: 8 },
} as DataPanel

const actor = {
  kind: "user" as const,
  id: editor.id,
  name: "Ada",
  origin: "web" as const,
  run_id: null,
  client: null,
  label: "Ada",
  acting_for: null,
  agent: null,
}

function observation(
  id: string,
  patch: Partial<Observation> = {}
): Observation {
  return fixture(componentSchemas.Observation, {
    id,
    title: `Observation ${id}`,
    state: "open",
    folder_id: "f-edit",
    ...patch,
  })
}

function envelope(item: Observation) {
  return fixture(componentSchemas.ObservationEnvelope, { observation: item })
}

function added(state: Block["state"] = "live") {
  return created({
    block: fixture(componentSchemas.ObservationBlock, { id: "b9", state }),
  })
}

function folder(id: string, edit: boolean) {
  return fixture(componentSchemas.Folder, {
    id,
    title: id,
    permissions: { comment: edit, edit, manage: false, create: edit },
  })
}

const folders = {
  folders: [folder("f-edit", true), folder("f-view", false)],
}

function panelUi(
  props: Partial<Parameters<typeof AddToObservationPanel>[0]> = {}
) {
  const onClose = vi.fn()
  return {
    onClose,
    ui: (
      <>
        <Toaster />
        <AddToObservationPanel
          panel={panel}
          from="now-1h"
          to="now"
          onClose={onClose}
          trigger={createRef()}
          {...props}
        />
      </>
    ),
  }
}

describe("AddToObservationPanel", () => {
  it("adds the panel to a chosen open observation", async () => {
    const api = fakeApi({
      "GET /observations": {
        observations: [observation("o1"), observation("o2")],
        next_cursor: null,
        total_count: 2,
      },
      "GET /folders": folders,
      "POST /observations/o2/blocks": added("requested"),
    })
    const { ui, onClose } = panelUi()
    const { user } = await renderSignedIn(ui)
    const side = await screen.findByRole("complementary", {
      name: "Add to observation",
    })
    expect(within(side).getByRole("button", { name: "Add" })).toHaveAttribute(
      "aria-disabled",
      "true"
    )
    await user.click(
      await within(side).findByRole("combobox", { name: "Observation" })
    )
    await user.click(
      await screen.findByRole("option", { name: "Observation o2" })
    )
    await user.click(within(side).getByRole("button", { name: "Add" }))
    expect(
      await screen.findByText("Suggested on Observation o2")
    ).toBeInTheDocument()
    expect(onClose).toHaveBeenCalled()
    expect(api.sent("POST", "/observations/o2/blocks")[0]?.body).toMatchObject({
      kind: "panel",
      body: {
        panel: { title: panel.title },
        from: expect.any(String) as string,
        to: expect.any(String) as string,
      },
    })
  })

  it("offers an observation it was opened from even when it is not listed, then opens it", async () => {
    keepPlace("o7", 3)
    const api = fakeApi({
      "GET /observations": {
        observations: [observation("o1")],
        next_cursor: null,
        total_count: 1,
      },
      "GET /observations/o7": envelope(observation("o7")),
      "GET /folders": folders,
      "POST /observations/o7/blocks": added(),
    })
    const { ui } = panelUi({ defaultObservationId: "o7" })
    const { user, router } = await renderSignedIn(ui)
    const side = await screen.findByRole("complementary", {
      name: "Add to observation",
    })
    await waitFor(() =>
      expect(
        within(side).getByRole("combobox", { name: "Observation" })
      ).toHaveValue("Observation o7")
    )
    await user.click(within(side).getByRole("button", { name: "Add" }))
    const notice = (await screen.findByText("Added to Observation o7")).closest(
      "li"
    )
    if (notice === null) throw new Error("no notice")
    expect(api.sent("POST", "/observations/o7/blocks")[0]?.body).toMatchObject({
      position: 3,
    })
    await waitFor(() => expect(router.state.location.pathname).toBe("/o/o7"))
    expect(within(notice).queryByRole("button", { name: "Open" })).toBeNull()
    expect(addedBlock("o1")).toBeNull()
    expect(addedBlock("o7")).toBe("b9")
  })

  it("starts a new observation when none is open, and adds again after a refused add", async () => {
    let calls = 0
    const api = fakeApi({
      "GET /observations": {
        observations: [],
        next_cursor: null,
        total_count: 0,
      },
      "GET /folders": folders,
      "POST /observations": created(
        envelope(observation("o9", { title: "Latency" }))
      ),
      "GET /observations/o9": envelope(observation("o9", { title: "Latency" })),
      "POST /observations/o9/blocks": () =>
        ++calls === 1
          ? problem(403, "forbidden", "you cannot add here")
          : added(),
    })
    const { ui } = panelUi()
    const { user } = await renderSignedIn(ui)
    const side = await screen.findByRole("complementary", {
      name: "Add to observation",
    })
    expect(
      await within(side).findByText("No open observations. Start a new one.")
    ).toBeVisible()
    const title = within(side).getByRole("textbox", { name: "Title" })
    expect(title).toHaveValue(panel.title)
    await user.clear(title)
    await user.type(title, "Latency")
    await user.click(within(side).getByRole("button", { name: "Add" }))
    expect(await within(side).findByText("You cannot add here.")).toBeVisible()
    expect(
      within(side).getByText(
        'The observation "Latency" was created. Add again to put the panel on it.'
      )
    ).toBeVisible()
    await user.click(within(side).getByRole("button", { name: "Add" }))
    expect(await screen.findByText("Added to Latency")).toBeInTheDocument()
    expect(api.sent("POST", "/observations")).toHaveLength(1)
  })

  it("switches to a new observation and reports one that could not be made", async () => {
    fakeApi({
      "GET /observations": {
        observations: [observation("o1")],
        next_cursor: null,
        total_count: 1,
      },
      "GET /folders": folders,
      "POST /observations": problem(500, "internal", "server fell over"),
    })
    const { ui } = panelUi()
    const { user } = await renderSignedIn(ui)
    const side = await screen.findByRole("complementary", {
      name: "Add to observation",
    })
    await user.click(
      await within(side).findByRole("radio", { name: "A new observation" })
    )
    await user.click(within(side).getByRole("button", { name: "Add" }))
    expect(await within(side).findByText("Server fell over.")).toBeVisible()
  })

  it("lists only observations the user may add to and says why others are missing", async () => {
    fakeApi({
      "GET /observations": {
        observations: [
          observation("o1"),
          observation("o2", { folder_id: "f-view" }),
        ],
        next_cursor: null,
        total_count: 2,
      },
      "GET /folders": folders,
    })
    const { ui } = panelUi()
    const { user } = await renderSignedIn(ui)
    const side = await screen.findByRole("complementary", {
      name: "Add to observation",
    })
    expect(
      await within(side).findByText(
        "Observations you can only view are not listed."
      )
    ).toBeVisible()
    await user.click(
      within(side).getByRole("combobox", { name: "Observation" })
    )
    expect(
      await screen.findByRole("option", { name: "Observation o1" })
    ).toBeVisible()
    expect(
      screen.queryByRole("option", { name: "Observation o2" })
    ).not.toBeInTheDocument()
  })

  it("starts a new observation when every open one is view only", async () => {
    fakeApi({
      "GET /observations": {
        observations: [observation("o2", { folder_id: "f-view" })],
        next_cursor: null,
        total_count: 1,
      },
      "GET /folders": folders,
    })
    const { ui } = panelUi()
    await renderSignedIn(ui)
    const side = await screen.findByRole("complementary", {
      name: "Add to observation",
    })
    expect(
      await within(side).findByText(
        "You can only view the open observations, so start a new one."
      )
    ).toBeVisible()
    expect(
      within(side).getByRole("radio", { name: "A new observation" })
    ).toBeChecked()
  })

  it("retries a list of open observations that could not load", async () => {
    let calls = 0
    fakeApi({
      "GET /observations": () =>
        ++calls === 1
          ? problem(500, "internal", "no list")
          : {
              observations: [observation("o1")],
              next_cursor: null,
              total_count: 1,
            },
      "GET /folders": folders,
    })
    const { ui } = panelUi()
    const { user } = await renderSignedIn(ui)
    expect(await screen.findByText("No list.")).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(
      await screen.findByRole("combobox", { name: "Observation" })
    ).toBeVisible()
  })
})

function message(patch: Partial<Message> = {}): Message {
  return fixture(componentSchemas.Message, {
    id: "m1",
    body: "Checkout got slow at noon",
    actor,
    answer: null,
    ...patch,
  })
}

const answered = message({
  actor: { ...actor, run_id: "r1" },
  answer: {
    finding: fixture(componentSchemas.Finding, {
      title: "Cache was cold",
      markdown: "After the deploy.",
      evidence: [{ ...panel }],
      from: "2026-11-25T10:00:00Z",
      to: "2026-11-25T11:00:00Z",
    }),
    can_save: true,
    run: null,
  },
})

describe("adding a discussion message to the page", () => {
  it("turns a user's message into a text block and an answer into its text and evidence", () => {
    expect(blocksOfMessage(message())).toEqual([
      { kind: "text", body: { markdown: "Checkout got slow at noon" } },
    ])
    expect(
      blocksOfMessage(message({ actor: { ...actor, run_id: "r1" } }))
    ).toBeNull()
    for (const agent of [
      { kind: "custom" as const, name: "Checkout watcher", client: null },
      { kind: "a2a" as const, name: "Incident bot", client: null },
      { kind: "service_account" as const, name: "pager", client: null },
      { kind: "mcp" as const, name: "Cursor", client: "Cursor" },
    ]) {
      expect(
        blocksOfMessage(message({ actor: { ...actor, run_id: "r1", agent } }))
      ).toEqual([
        { kind: "text", body: { markdown: "Checkout got slow at noon" } },
      ])
    }
    expect(
      blocksOfMessage(
        message({
          actor: {
            ...actor,
            run_id: "r1",
            agent: { kind: "builtin", name: "Observer", client: null },
          },
        })
      )
    ).toBeNull()
    expect(blocksOfMessage(answered)).toEqual([
      {
        kind: "text",
        body: { markdown: "## Cache was cold\n\nAfter the deploy." },
      },
      {
        kind: "panel",
        body: {
          panel,
          from: "2026-11-25T10:00:00Z",
          to: "2026-11-25T11:00:00Z",
        },
      },
    ])
  })

  it("adds every block of an answer and reveals the first", async () => {
    const onAdded = vi.fn()
    const api = fakeApi({ "POST /observations/o1/blocks": added() })
    const { user } = await renderSignedIn(
      <>
        <Toaster />
        <AddToPage
          observationId="o1"
          message={answered}
          canEdit
          onAdded={onAdded}
        />
      </>
    )
    await user.click(screen.getByRole("button", { name: "Add to page" }))
    expect(await screen.findByText("Added to the page")).toBeInTheDocument()
    expect(api.sent("POST", "/observations/o1/blocks")).toHaveLength(2)
    expect(onAdded).toHaveBeenCalledWith("b9")
  })

  it("says how many blocks were suggested before one failed", async () => {
    let calls = 0
    fakeApi({
      "POST /observations/o1/blocks": () =>
        ++calls === 1 ? added("requested") : problem(504, "timeout"),
    })
    const { user } = await renderSignedIn(
      <>
        <Toaster />
        <AddToPage
          observationId="o1"
          message={answered}
          canEdit={false}
          onAdded={vi.fn()}
        />
      </>
    )
    await user.click(screen.getByRole("button", { name: "Suggest for page" }))
    expect(
      await screen.findByText(
        /^Added 1 of 2 blocks: A datasource did not answer in time/
      )
    ).toBeInTheDocument()
  })

  it("offers nothing for an agent's message without an answer", async () => {
    fakeApi({})
    await renderSignedIn(
      <AddToPage
        observationId="o1"
        message={message({ actor: { ...actor, run_id: "r1" } })}
        canEdit
        onAdded={vi.fn()}
      />
    )
    expect(screen.queryByRole("button")).toBeNull()
  })
})
