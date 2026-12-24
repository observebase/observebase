import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { must } from "@/test/must"
import {
  created,
  editor,
  fakeApi,
  problem,
  renderSignedIn,
} from "@/test/signed-in"

import { PromptPanelHost } from "./prompt-panel-host"
import { usePromptPanel } from "./prompt-panel-store"
import { SavedPrompts } from "./saved-prompts"

function prompt(
  id: string,
  name: string,
  extra: { shared?: boolean; can_edit?: boolean; owner?: string } = {}
) {
  return fixture(componentSchemas.SavedPrompt, {
    id,
    name,
    body: `${name} body`,
    shared: extra.shared ?? false,
    can_edit: extra.can_edit ?? true,
    owner: {
      id: extra.owner ?? editor.id,
      name: extra.owner === undefined ? editor.name : "Grace",
    },
  })
}

const agent = fixture(componentSchemas.AgentInfo, { available: true })

function page() {
  return renderSignedIn(
    <>
      <SavedPrompts />
      <PromptPanelHost />
    </>
  )
}

afterEach(() => usePromptPanel.setState({ target: null }))

describe("SavedPrompts", () => {
  it("lists the first five prompts with their scope and shows the rest on request", async () => {
    const prompts = [
      prompt("p1", "Mine"),
      prompt("p2", "Shared", { shared: true }),
      prompt("p3", "Theirs", { owner: "u2", can_edit: false }),
      prompt("p4", "Four"),
      prompt("p5", "Five"),
      prompt("p6", "Six"),
    ]
    fakeApi({ "GET /agent": agent, "GET /prompts": { prompts } })
    const { user } = await page()

    await screen.findByText("Mine")
    const list = screen.getByRole("list")
    expect(within(list).getAllByRole("listitem")).toHaveLength(5)
    expect(within(list).getAllByText("Only me")).toHaveLength(3)
    expect(within(list).getByText("Everyone")).toBeInTheDocument()
    expect(within(list).getByText("By Grace")).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "More for Theirs" })
    ).not.toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Show all 6" }))
    expect(within(list).getAllByRole("listitem")).toHaveLength(6)
    await user.click(screen.getByRole("button", { name: "Show fewer" }))
    expect(within(list).getAllByRole("listitem")).toHaveLength(5)
  })

  it("renders nothing when the agent is off or no prompt is saved", async () => {
    const offApi = fakeApi({
      "GET /agent": { ...agent, available: false },
      "GET /prompts": { prompts: [prompt("p1", "Mine")] },
    })
    const off = await page()
    await waitFor(() => expect(offApi.sent("GET", "/agent")).toHaveLength(1))
    await waitFor(() => expect(off.queryClient.isFetching()).toBe(0))
    expect(screen.queryByText("Saved prompts")).not.toBeInTheDocument()
    off.unmount()

    const api = fakeApi({
      "GET /agent": agent,
      "GET /prompts": { prompts: [] },
    })
    await page()
    await waitFor(() => expect(api.sent("GET", "/prompts")).toHaveLength(1))
    expect(screen.queryByText("Saved prompts")).not.toBeInTheDocument()
  })

  it("offers a retry when the prompts cannot load", async () => {
    let fail = true
    fakeApi({
      "GET /agent": agent,
      "GET /prompts": () =>
        fail
          ? problem(500, "internal", "boom")
          : { prompts: [prompt("p1", "Mine")] },
    })
    const { user } = await page()

    await screen.findByText("Could not load saved prompts.")
    fail = false
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(await screen.findByText("Mine")).toBeInTheDocument()
  })

  it("runs a prompt as a new ask and opens its chat", async () => {
    const run = fixture(componentSchemas.AgentRequest, {
      id: "r9",
      chat_id: null,
    })
    const api = fakeApi({
      "GET /agent": agent,
      "GET /prompts": { prompts: [prompt("p1", "Mine")] },
      "POST /runs": { request: run },
    })
    const { user, router } = await page()

    await user.click(await screen.findByRole("button", { name: "Run Mine" }))
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/chats/r9")
    )
    expect(api.sent("POST", "/runs")[0]?.body).toEqual({
      prompt: "Mine body",
      kind: "ask",
      time_zone: expect.any(String) as string,
    })
  })

  it("shares and unshares a prompt from its menu", async () => {
    const api = fakeApi({
      "GET /agent": agent,
      "GET /prompts": {
        prompts: [prompt("p1", "Mine"), prompt("p2", "Team", { shared: true })],
      },
      "PATCH /prompts/p1": prompt("p1", "Mine", { shared: true }),
      "PATCH /prompts/p2": problem(403, "not_owner"),
    })
    const { user } = await page()

    await user.click(
      await screen.findByRole("button", { name: "More for Mine" })
    )
    await user.click(
      await screen.findByRole("menuitem", { name: "Share with everyone" })
    )
    await waitFor(() =>
      expect(api.sent("PATCH", "/prompts/p1")[0]?.body).toEqual({
        shared: true,
      })
    )

    await user.click(screen.getByRole("button", { name: "More for Team" }))
    await user.click(
      await screen.findByRole("menuitem", { name: "Make private" })
    )
    await waitFor(() =>
      expect(api.sent("PATCH", "/prompts/p2")[0]?.body).toEqual({
        shared: false,
      })
    )
  })

  it("deletes a prompt after confirming and shows a refusal in the dialog", async () => {
    let refuse = true
    const api = fakeApi({
      "GET /agent": agent,
      "GET /prompts": { prompts: [prompt("p1", "Team", { shared: true })] },
      "DELETE /prompts/p1": () =>
        refuse ? problem(403, "not_owner") : undefined,
    })
    const { user } = await page()

    await user.click(
      await screen.findByRole("button", { name: "More for Team" })
    )
    await user.click(await screen.findByRole("menuitem", { name: "Delete..." }))
    const dialog = await screen.findByRole("alertdialog")

    await user.click(within(dialog).getByRole("button", { name: "Delete" }))
    expect(
      await within(dialog).findByText(
        "Only the owner or an admin can change this prompt."
      )
    ).toBeInTheDocument()

    refuse = false
    await user.click(within(dialog).getByRole("button", { name: "Delete" }))
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
    )
    expect(api.sent("DELETE", "/prompts/p1")).toHaveLength(2)
  })

  it("edits a prompt in the side panel and sends only what changed", async () => {
    const api = fakeApi({
      "GET /agent": agent,
      "GET /prompts": { prompts: [prompt("p1", "Mine")] },
      "PATCH /prompts/p1": prompt("p1", "Renamed"),
    })
    const { user } = await page()

    await user.click(
      await screen.findByRole("button", { name: "More for Mine" })
    )
    await user.click(await screen.findByRole("menuitem", { name: "Edit" }))
    const name = await screen.findByLabelText("Name")
    expect(name).toHaveValue("Mine")

    await user.clear(name)
    await user.type(name, "  Renamed  ")
    await user.click(
      screen.getByRole("radio", { name: "Everyone on this server" })
    )
    await user.click(screen.getByRole("button", { name: "Save changes" }))

    await waitFor(() => expect(usePromptPanel.getState().target).toBeNull())
    expect(api.sent("PATCH", "/prompts/p1")[0]?.body).toEqual({
      name: "Renamed",
      shared: true,
    })
  })

  it("closes the edit panel without a request when nothing changed", async () => {
    const api = fakeApi({
      "GET /agent": agent,
      "GET /prompts": { prompts: [prompt("p1", "Mine")] },
    })
    const { user } = await page()

    await screen.findByText("Mine")
    usePromptPanel
      .getState()
      .openPanel({ kind: "edit", promptId: "p1", returnFocusId: "none" })
    await user.click(
      await screen.findByRole("button", { name: "Save changes" })
    )
    await waitFor(() => expect(usePromptPanel.getState().target).toBeNull())
    expect(api.sent("PATCH", "/prompts/p1")).toHaveLength(0)
  })

  it("says when the prompt being edited no longer exists", async () => {
    fakeApi({
      "GET /agent": agent,
      "GET /prompts": { prompts: [prompt("p1", "Mine")] },
    })
    const { user } = await page()

    await screen.findByText("Mine")
    usePromptPanel
      .getState()
      .openPanel({ kind: "edit", promptId: "gone", returnFocusId: "none" })
    expect(
      await screen.findByText("This prompt no longer exists.")
    ).toBeInTheDocument()
    await user.click(
      must(screen.getAllByRole("button", { name: "Close" }).at(-1))
    )
    expect(usePromptPanel.getState().target).toBeNull()
  })
})

describe("saving a new prompt", () => {
  function openCreate(body: string) {
    usePromptPanel
      .getState()
      .openPanel({ kind: "create", body, returnFocusId: "none" })
  }

  it("suggests a name from the chat and saves it privately", async () => {
    const api = fakeApi({
      "GET /agent": agent,
      "GET /prompts": { prompts: [prompt("p1", "Mine")] },
      "POST /prompts": created(prompt("p2", "Why is checkout")),
    })
    const { user } = await page()
    await screen.findByText("Mine")
    openCreate("why is checkout slow\nsecond line")

    expect(await screen.findByLabelText("Name")).toHaveValue("Why is checkout")
    await user.click(screen.getByRole("button", { name: "Save prompt" }))
    await waitFor(() => expect(usePromptPanel.getState().target).toBeNull())
    expect(api.sent("POST", "/prompts")[0]?.body).toEqual({
      name: "Why is checkout",
      body: "why is checkout slow\nsecond line",
      shared: false,
    })
  })

  it("checks the fields before sending anything", async () => {
    const api = fakeApi({
      "GET /agent": agent,
      "GET /prompts": { prompts: [prompt("p1", "Mine")] },
    })
    const { user } = await page()
    await screen.findByText("Mine")
    openCreate("")

    await user.click(await screen.findByRole("button", { name: "Save prompt" }))
    expect(screen.getByText("Enter a name.")).toBeInTheDocument()
    expect(screen.getByLabelText("Name")).toHaveFocus()

    await user.type(screen.getByLabelText("Name"), "Valid")
    await user.click(screen.getByRole("button", { name: "Save prompt" }))
    expect(
      screen.getByText("Prompt must not be empty; enter 1 to 4000 characters.")
    ).toBeInTheDocument()
    expect(screen.getByLabelText("Prompt")).toHaveFocus()
    expect(api.sent("POST", "/prompts")).toHaveLength(0)
  })

  it.each([
    [
      problem(409, "name_taken"),
      'You already have a prompt named "Deploys".',
      "Name",
    ],
    [
      problem(422, "invalid_body"),
      "Use 1 to 4000 characters, without control characters.",
      "Prompt",
    ],
  ])(
    "puts a server refusal next to its field %#",
    async (answer, text, field) => {
      fakeApi({
        "GET /agent": agent,
        "GET /prompts": { prompts: [prompt("p1", "Mine")] },
        "POST /prompts": answer,
      })
      const { user } = await page()
      await screen.findByText("Mine")
      openCreate("deploys today")
      const name = await screen.findByLabelText("Name")
      await user.clear(name)
      await user.type(name, "Deploys")
      await user.click(screen.getByRole("button", { name: "Save prompt" }))

      expect(await screen.findByText(text)).toBeInTheDocument()
      expect(screen.getByLabelText(field)).toHaveFocus()
      await user.type(screen.getByLabelText(field), "x")
      expect(screen.queryByText(text)).not.toBeInTheDocument()
    }
  )

  it("shows a refusal that names no field above the form", async () => {
    fakeApi({
      "GET /agent": agent,
      "GET /prompts": { prompts: [prompt("p1", "Mine")] },
      "POST /prompts": problem(422, "too_many_prompts"),
    })
    const { user } = await page()
    await screen.findByText("Mine")
    openCreate("deploys today")
    await user.click(await screen.findByRole("button", { name: "Save prompt" }))
    expect(
      await screen.findByText(
        "You have 100 saved prompts, the most you can keep. Delete one first."
      )
    ).toBeInTheDocument()
  })

  it("shows no panel to a role that cannot save prompts", async () => {
    fakeApi({
      "GET /agent": agent,
      "GET /prompts": { prompts: [prompt("p1", "Mine")] },
    })
    await renderSignedIn(<PromptPanelHost />, {
      principal: { ...editor, role: "viewer" },
    })
    openCreate("anything")
    await waitFor(() => expect(usePromptPanel.getState().target).not.toBeNull())
    expect(screen.queryByLabelText("Name")).not.toBeInTheDocument()
  })
})
