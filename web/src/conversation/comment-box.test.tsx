import { screen, waitFor } from "@testing-library/react"
import { useState } from "react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { pageOf } from "@/test/paged"
import { problem, serveApi } from "@/test/api-routes"
import { renderAuthed } from "@/test/authed-render"

import { useCommentAsk, type ThreadSeed } from "./comment-ask"
import { Composer } from "./composer"
import { ungated, type GateInput, type Place } from "./delivery"
import type { Subject } from "./send-plan"
import { useComposer } from "./use-composer"

vi.mock("@/lib/scoped-storage", () => ({
  scopedKey: (base: string) => `${base}:u1`,
}))

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

function item(
  id: string,
  kind: "builtin" | "custom" | "mcp" | "a2a",
  name: string,
  extra: Partial<{
    grant_id: string
    write_mode: "direct" | "propose"
    owner: { kind: "user"; id: string; name: string }
  }> = {}
) {
  return fixture(componentSchemas.AgentListItem, { id, kind, name, ...extra })
}

const grant = "11111111-1111-4111-8111-111111111111"
const watcher = "33333333-3333-4333-8333-333333333333"
const bot = "44444444-4444-4444-8444-444444444444"

const choices = fixture(componentSchemas.AgentsOverview, {
  default_agent_id: "o1",
  agents: [
    item("o1", "builtin", "Observer"),
    item(watcher, "custom", "Checkout watcher", {
      owner: { kind: "user", id: "u1", name: "Ada" },
    }),
    item("c1", "mcp", "Claude Code", { grant_id: grant }),
    item(bot, "a2a", "Incident bot", { write_mode: "propose" }),
  ],
})

const sent = fixture(componentSchemas.ThreadSent, {
  thread: { id: "t9" },
  to: "everyone",
  replayed: false,
})

const dashboard: Subject = { kind: "dashboard", id: "d1" }

function Harness({
  subject = dashboard,
  place,
  context,
  thread = null,
  gate = ungated,
}: {
  subject?: Subject
  place: Place
  context?: string
  thread?: ThreadSeed | null
  gate?: GateInput
}) {
  const ask = useCommentAsk(subject, gate, thread)
  const model = useComposer({
    ask,
    subject,
    place,
    gate,
    onSent: () => undefined,
  })
  return (
    <Composer
      model={model}
      label="Write a comment"
      placeholder="Write a comment"
      context={context}
    />
  )
}

const threads = ["t1", "t2"]

function Switching() {
  const [at, setAt] = useState<string | null>("t1")
  const place: Place =
    at === null
      ? newComment
      : { kind: "thread", threadId: at, agent: null, agentOff: false }
  return (
    <>
      {threads.map((id) => (
        <button key={id} type="button" onClick={() => setAt(id)}>
          Go to {id}
        </button>
      ))}
      <button type="button" onClick={() => setAt(null)}>
        Go to a new comment
      </button>
      <Harness
        place={place}
        thread={at === null ? null : { id: at, agent: null, agentOff: false }}
      />
    </>
  )
}

const newComment: Place = { kind: "canvas", tool: "comment" }

function routes() {
  return {
    "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    "GET /agents": choices,
    "GET /agents/connected": pageOf("connected", []),
    "GET /agents/service-accounts": pageOf("service_accounts", []),
    "GET /threads/mentionable": { more: false, users: [] },
    "POST /threads": sent,
    "POST /threads/t1/messages": sent,
  }
}

function field() {
  return screen.getByRole("textbox", { name: "Write a comment" })
}

describe("the comment box", () => {
  it("asks Observer when Send to Observer is ticked", async () => {
    const api = serveApi(routes())
    const { user } = renderAuthed(<Harness place={newComment} />)
    const tick = await screen.findByRole("checkbox", {
      name: "Send to Observer",
    })
    expect(tick).not.toBeChecked()
    await user.click(tick)
    await user.type(field(), "Why the dip?")
    await user.click(screen.getByRole("button", { name: "Send" }))
    await waitFor(() => expect(api.calls("POST", "/threads")).toHaveLength(1))
    expect(api.calls("POST", "/threads")[0]?.body).toMatchObject({
      body: "Why the dip? @observer",
      to: "agent",
    })
  })

  it("recalls comments while Ask is off and prompts while it is on", async () => {
    localStorage.setItem(
      "observebase-prompt-history:u1",
      JSON.stringify(["Why the dip?"])
    )
    localStorage.setItem(
      "observebase-comment-history:u1",
      JSON.stringify(["Nice panel"])
    )
    serveApi(routes())
    const { user } = renderAuthed(<Harness place={newComment} />)
    const tick = await screen.findByRole("checkbox", {
      name: "Send to Observer",
    })
    await user.click(field())
    await user.keyboard("{ArrowUp}")
    expect(field()).toHaveValue("Nice panel")
    await user.keyboard("{ArrowDown}")
    expect(field()).toHaveValue("")
    await user.click(tick)
    await user.click(field())
    await user.keyboard("{ArrowUp}")
    expect(field()).toHaveValue("Why the dip?")
  })

  it("records an asked comment in the prompts and a plain one in the comments", async () => {
    const api = serveApi(routes())
    const { user } = renderAuthed(<Harness place={newComment} />)
    const tick = await screen.findByRole("checkbox", {
      name: "Send to Observer",
    })
    await user.type(field(), "Keeping this{Enter}")
    await waitFor(() => expect(api.calls("POST", "/threads")).toHaveLength(1))
    await user.click(tick)
    await user.type(field(), "Why the dip?{Enter}")
    await waitFor(() => expect(api.calls("POST", "/threads")).toHaveLength(2))
    expect(
      JSON.parse(localStorage.getItem("observebase-comment-history:u1") ?? "")
    ).toEqual(["Keeping this"])
    expect(
      JSON.parse(localStorage.getItem("observebase-prompt-history:u1") ?? "")
    ).toEqual(["Why the dip?"])
  })

  it("hides the checkbox while the text names an agent", async () => {
    serveApi(routes())
    const { user } = renderAuthed(<Harness place={newComment} />)
    await screen.findByRole("checkbox", { name: "Send to Observer" })
    await user.type(field(), "@observer is this the cause")
    expect(screen.queryByRole("checkbox")).toBeNull()
    expect(screen.getByRole("button", { name: "Send" })).toBeVisible()
    await user.clear(field())
    expect(
      screen.getByRole("checkbox", { name: "Send to Observer" })
    ).not.toBeChecked()
  })

  it("posts a plain comment when Send to Observer is unticked", async () => {
    const api = serveApi(routes())
    const { user } = renderAuthed(<Harness place={newComment} />)
    expect(
      await screen.findByRole("checkbox", { name: "Send to Observer" })
    ).not.toBeChecked()
    await user.type(field(), "Keeping this panel")
    await user.click(screen.getByRole("button", { name: "Comment" }))
    await waitFor(() => expect(api.calls("POST", "/threads")).toHaveLength(1))
    const body = api.calls("POST", "/threads")[0]?.body
    expect(body).toMatchObject({ body: "Keeping this panel", to: "everyone" })
  })

  it("keeps an unticked reply plain in a thread with an agent", async () => {
    const api = serveApi(routes())
    const place: Place = {
      kind: "thread",
      threadId: "t1",
      agent: { kind: "builtin", id: null },
      agentOff: false,
    }
    const { user } = renderAuthed(
      <Harness
        place={place}
        thread={{
          id: "t1",
          agent: { kind: "builtin", id: null },
          agentOff: false,
        }}
      />
    )
    const tick = await screen.findByRole("checkbox", {
      name: "Send to Observer",
    })
    await waitFor(() => expect(tick).toBeChecked())
    await user.click(tick)
    await user.type(field(), "Thanks{Enter}")
    await waitFor(() =>
      expect(api.calls("POST", "/threads/t1/messages")).toHaveLength(1)
    )
    expect(api.calls("POST", "/threads/t1/messages")[0]?.body).toMatchObject({
      body: "Thanks",
      to: "everyone",
    })
  })

  it.each([
    ["Checkout", `@[Checkout watcher](agent:${watcher})`],
    ["Claude", `@[Claude Code](mcp:${grant})`],
    ["Incident", `@[Incident bot](agent:${bot})`],
  ])("asks %s when it is picked after @", async (typed, token) => {
    const api = serveApi(routes())
    const { user } = renderAuthed(<Harness place={newComment} />)
    await screen.findByRole("checkbox", { name: "Send to Observer" })
    await user.type(field(), `Look at this @${typed}`)
    expect(await screen.findByRole("option")).toHaveTextContent(typed)
    await user.keyboard("{Enter}")
    expect(screen.queryByRole("checkbox")).toBeNull()
    await user.keyboard("{Enter}")
    await waitFor(() => expect(api.calls("POST", "/threads")).toHaveLength(1))
    expect(api.calls("POST", "/threads")[0]?.body).toMatchObject({
      body: `Look at this ${token}`,
      to: "agent",
    })
  })

  it("has no button for a mention and no menu of agents beside Ask", async () => {
    serveApi(routes())
    renderAuthed(<Harness place={newComment} />)
    await screen.findByRole("checkbox", { name: "Send to Observer" })
    expect(
      screen.getAllByRole("button").map((button) => button.textContent)
    ).toEqual([""])
    expect(screen.queryByRole("combobox")).toBeNull()
  })

  it("asks the agent list for comments on the subject", async () => {
    const api = serveApi(routes())
    renderAuthed(<Harness place={newComment} />)
    await screen.findByRole("checkbox", { name: "Send to Observer" })
    const [listed] = api.calls("GET", "/agents")
    const search = new URLSearchParams(listed?.search)
    expect(search.get("purpose")).toBe("comment_agent")
    expect(search.get("subject")).toBe("dashboard:d1")
  })

  it("shows the context line on a new comment and none on a reply", async () => {
    serveApi(routes())
    const reply: Place = {
      kind: "thread",
      threadId: "t1",
      agent: null,
      agentOff: false,
    }
    const first = renderAuthed(
      <Harness place={newComment} context="CPU · Point at 10:00 · 18.4 req/s" />
    )
    expect(
      await screen.findByText("CPU · Point at 10:00 · 18.4 req/s")
    ).toBeVisible()
    first.unmount()

    renderAuthed(<Harness place={reply} />)
    await screen.findByRole("checkbox", { name: "Send to Observer" })
    expect(screen.queryByText(/ · /)).toBeNull()
  })

  it("has no recipient or visibility chips and no hint line", async () => {
    serveApi(routes())
    const { container } = renderAuthed(<Harness place={newComment} />)
    await screen.findByRole("checkbox", { name: "Send to Observer" })
    expect(container.textContent).not.toMatch(/To:|Visible to|Enter to send/)
    expect(screen.queryByText(/In a new thread/)).toBeNull()
  })

  it.each([
    ["mcp" as const, grant, "Claude Code", `@[Claude Code](mcp:${grant})`],
    [
      "custom" as const,
      watcher,
      "Checkout watcher",
      `@[Checkout watcher](agent:${watcher})`,
    ],
  ])(
    "names and asks the %s agent that the thread follows",
    async (kind, id, name, token) => {
      const api = serveApi(routes())
      const agent = { kind, id }
      const { user } = renderAuthed(
        <Harness
          place={{ kind: "thread", threadId: "t1", agent, agentOff: false }}
          thread={{ id: "t1", agent, agentOff: false }}
        />
      )
      expect(
        await screen.findByRole("checkbox", { name: `Send to ${name}` })
      ).toBeChecked()
      await user.type(field(), "And now?{Enter}")
      await waitFor(() =>
        expect(api.calls("POST", "/threads/t1/messages")).toHaveLength(1)
      )
      expect(api.calls("POST", "/threads/t1/messages")[0]?.body).toMatchObject({
        body: `And now? ${token}`,
        to: "agent",
      })
    }
  )

  it("asks the agent of a thread again after a reply that did not ask", async () => {
    const api = serveApi(routes())
    const agent = { kind: "custom" as const, id: watcher }
    const { user } = renderAuthed(
      <Harness
        place={{ kind: "thread", threadId: "t1", agent, agentOff: true }}
        thread={{ id: "t1", agent, agentOff: true }}
      />
    )
    const tick = await screen.findByRole("checkbox", {
      name: "Send to Checkout watcher",
    })
    expect(tick).not.toBeChecked()
    await user.click(tick)
    await user.type(field(), "And now?{Enter}")
    await waitFor(() =>
      expect(api.calls("POST", "/threads/t1/messages")).toHaveLength(1)
    )
    expect(api.calls("POST", "/threads/t1/messages")[0]?.body).toMatchObject({
      body: `And now? @[Checkout watcher](agent:${watcher})`,
      to: "agent",
    })
  })

  it("asks a connected agent while no model is connected", async () => {
    serveApi({ ...routes(), "GET /agent": { available: false } })
    const { user } = renderAuthed(
      <Harness
        place={newComment}
        gate={{ ...ungated, agentAvailable: false }}
      />
    )
    const tick = await screen.findByRole("checkbox", {
      name: "Send to Claude Code",
    })
    expect(tick).toBeEnabled()
    await user.click(tick)
    expect(tick).toBeChecked()
  })

  it("tells a screen reader which suggestion Enter picks", async () => {
    serveApi(routes())
    const { user } = renderAuthed(<Harness place={newComment} />)
    await screen.findByRole("checkbox", { name: "Send to Observer" })
    await user.type(field(), "@")
    const list = await screen.findByRole("listbox", {
      name: "People and agents",
    })
    expect(field()).toHaveAttribute("aria-controls", list.id)
    const selected = () => screen.getByRole("option", { selected: true })
    expect(selected()).toHaveTextContent("Observer")
    expect(field()).toHaveAttribute("aria-activedescendant", selected().id)
    await user.keyboard("{ArrowDown}")
    expect(selected()).toHaveTextContent("Checkout watcher")
    expect(field()).toHaveAttribute("aria-activedescendant", selected().id)
    await user.keyboard("{Escape}")
    expect(field()).not.toHaveAttribute("aria-activedescendant")
  })

  it("starts a new comment unticked, and asks once ticked", async () => {
    serveApi(routes())
    const { user } = renderAuthed(<Harness place={newComment} />)
    const tick = await screen.findByRole("checkbox", {
      name: "Send to Observer",
    })
    expect(tick).not.toBeChecked()
    await user.click(tick)
    expect(screen.getByRole("button", { name: "Send" })).toBeVisible()
  })

  it("starts unticked in a thread whose agent is not offered here", async () => {
    const api = serveApi(routes())
    const away = "22222222-2222-4222-8222-222222222222"
    const place: Place = {
      kind: "thread",
      threadId: "t1",
      agent: { kind: "mcp", id: away },
      agentOff: false,
    }
    const { user } = renderAuthed(
      <Harness
        place={place}
        thread={{
          id: "t1",
          agent: { kind: "mcp", id: away },
          agentOff: false,
        }}
      />
    )
    await screen.findByRole("button", { name: "Comment" })
    expect(
      screen.getByRole("checkbox", { name: "Send to Observer" })
    ).not.toBeChecked()
    await user.type(field(), "Plain reply{Enter}")
    await waitFor(() =>
      expect(api.calls("POST", "/threads/t1/messages")).toHaveLength(1)
    )
    expect(api.calls("POST", "/threads/t1/messages")[0]?.body).toMatchObject({
      body: "Plain reply",
      to: "everyone",
    })
    await user.click(screen.getByRole("checkbox", { name: "Send to Observer" }))
    expect(screen.getByRole("button", { name: "Send" })).toBeVisible()
  })

  it("forgets the tick when the reply moves to another target", async () => {
    serveApi({ ...routes(), "POST /threads/t2/messages": sent })
    const { user } = renderAuthed(<Switching />)
    const tick = await screen.findByRole("checkbox", {
      name: "Send to Observer",
    })
    expect(tick).not.toBeChecked()
    await user.click(tick)
    expect(tick).toBeChecked()
    await user.click(screen.getByRole("button", { name: "Go to t2" }))
    expect(
      screen.getByRole("checkbox", { name: "Send to Observer" })
    ).not.toBeChecked()
    await user.click(
      screen.getByRole("button", { name: "Go to a new comment" })
    )
    expect(
      screen.getByRole("checkbox", { name: "Send to Observer" })
    ).not.toBeChecked()
  })

  it("holds Ask while the agents load and lets the user comment", async () => {
    const api = serveApi({
      ...routes(),
      "GET /agents": () => new Promise(() => undefined),
    })
    const { user } = renderAuthed(<Harness place={newComment} />)
    const tick = await screen.findByRole("checkbox", {
      name: "Send to agent",
    })
    expect(tick).not.toBeChecked()
    await user.click(tick)
    await user.type(field(), "Early{Enter}")
    expect(screen.getByRole("button", { name: "Send" })).toHaveAttribute(
      "aria-disabled",
      "true"
    )
    expect(api.calls("POST", "/threads")).toHaveLength(0)
    await user.click(tick)
    await user.click(screen.getByRole("button", { name: "Comment" }))
    await waitFor(() => expect(api.calls("POST", "/threads")).toHaveLength(1))
    expect(api.calls("POST", "/threads")[0]?.body).toMatchObject({
      body: "Early",
      to: "everyone",
    })
  })

  it("says the agents could not load and allows only a comment", async () => {
    const api = serveApi({
      ...routes(),
      "GET /agents": () => problem(500, "internal"),
    })
    const { user } = renderAuthed(<Harness place={newComment} />)
    expect(await screen.findByText("Could not load who answers")).toBeVisible()
    expect(screen.getByRole("button", { name: "Retry" })).toBeVisible()
    expect(
      screen.queryByRole("checkbox", { name: "Send to Observer" })
    ).toBeNull()
    await user.type(field(), "Plain{Enter}")
    await waitFor(() => expect(api.calls("POST", "/threads")).toHaveLength(1))
    expect(api.calls("POST", "/threads")[0]?.body).toMatchObject({
      body: "Plain",
      to: "everyone",
    })
  })

  it("hides the tick when no agent can be asked", async () => {
    serveApi({
      ...routes(),
      "GET /agents": fixture(componentSchemas.AgentsOverview, {
        default_agent_id: null,
        agents: [],
      }),
    })
    renderAuthed(<Harness place={newComment} />)
    await screen.findByRole("textbox", { name: "Write a comment" })
    await waitFor(() =>
      expect(
        screen.queryByRole("checkbox", { name: "Send to Observer" })
      ).toBeNull()
    )
    expect(screen.getByRole("button", { name: "Comment" })).toBeVisible()
  })
})
