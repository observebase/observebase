import { screen, waitFor, within } from "@testing-library/react"
import { useState } from "react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { pageOf } from "@/test/paged"
import { problem, serveApi } from "@/test/api-routes"
import { renderAuthed } from "@/test/authed-render"

import { useCommentAsk, type ThreadSeed } from "./comment-ask"
import { Composer } from "./composer"
import { ungated, type Place } from "./delivery"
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

const choices = fixture(componentSchemas.AgentsOverview, {
  default_agent_id: "o1",
  agents: [
    item("o1", "builtin", "Observer"),
    item("s1", "custom", "Checkout watcher", {
      owner: { kind: "user", id: "u1", name: "Ada" },
    }),
    item("c1", "mcp", "Claude Code", { grant_id: grant }),
    item("a1", "a2a", "Incident bot", { write_mode: "propose" }),
  ],
})

const sent = fixture(componentSchemas.ThreadSent, {
  thread: { id: "t9" },
  to: "everyone",
  replayed: false,
})

const dashboard: Subject = { kind: "dashboard", id: "d1" }
const other: Subject = { kind: "dashboard", id: "d2" }

function Harness({
  subject = dashboard,
  place,
  context,
  thread = null,
}: {
  subject?: Subject
  place: Place
  context?: string
  thread?: ThreadSeed | null
}) {
  const ask = useCommentAsk(subject, ungated, thread)
  const model = useComposer({
    ask,
    subject,
    place,
    gate: ungated,
    onSent: () => undefined,
  })
  return (
    <Composer
      model={model}
      size="comment"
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
  it("asks the picked agent when Ask is ticked", async () => {
    const api = serveApi(routes())
    const { user } = renderAuthed(<Harness place={newComment} />)
    const tick = await screen.findByRole("checkbox", { name: "Ask" })
    expect(tick).not.toBeChecked()
    await screen.findByRole("button", { name: /^Agent: Observer/ })
    await user.click(tick)
    await user.type(field(), "Why the dip?")
    await user.click(screen.getByRole("button", { name: "Ask" }))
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
    const tick = await screen.findByRole("checkbox", { name: "Ask" })
    await screen.findByRole("button", { name: /^Agent: Observer/ })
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
    const tick = await screen.findByRole("checkbox", { name: "Ask" })
    await screen.findByRole("button", { name: /^Agent: Observer/ })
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

  it("shows Ask ticked while the text names an agent", async () => {
    serveApi(routes())
    const { user } = renderAuthed(<Harness place={newComment} />)
    const tick = await screen.findByRole("checkbox", { name: "Ask" })
    await user.type(field(), "@observer is this the cause")
    expect(tick).toBeChecked()
    expect(tick).toHaveAttribute("aria-disabled", "true")
    await user.clear(field())
    expect(tick).not.toBeChecked()
  })

  it("posts a plain comment when Ask is unticked", async () => {
    const api = serveApi(routes())
    const { user } = renderAuthed(<Harness place={newComment} />)
    expect(
      await screen.findByRole("checkbox", { name: "Ask" })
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
    const tick = await screen.findByRole("checkbox", { name: "Ask" })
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

  it("asks a connected agent by its connection", async () => {
    const api = serveApi(routes())
    const { user } = renderAuthed(<Harness place={newComment} />)
    await user.click(
      await screen.findByRole("button", {
        name: "Agent: Observer. Choose another agent",
      })
    )
    const menu = await screen.findByRole("menu", {
      name: "Which agent answers",
    })
    for (const label of [
      "Built in",
      "Custom agents",
      "Your connected agents",
      "A2A agents",
    ]) {
      expect(within(menu).getByText(label)).toBeVisible()
    }
    expect(
      within(
        within(menu).getByRole("menuitemradio", { name: /Observer/ })
      ).getByText("Default")
    ).toBeVisible()
    expect(
      within(
        within(menu).getByRole("menuitemradio", { name: /Checkout watcher/ })
      ).getByText("Yours")
    ).toBeVisible()
    expect(
      within(
        within(menu).getByRole("menuitemradio", { name: /Incident bot/ })
      ).getByText("Proposes only")
    ).toBeVisible()
    await user.click(
      within(menu).getByRole("menuitemradio", { name: /Claude Code/ })
    )
    await user.click(screen.getByRole("checkbox", { name: "Ask" }))
    await user.type(field(), "Look at this{Enter}")
    await waitFor(() => expect(api.calls("POST", "/threads")).toHaveLength(1))
    expect(api.calls("POST", "/threads")[0]?.body).toMatchObject({
      body: `Look at this @[Claude Code](mcp:${grant})`,
      to: "agent",
    })
  })

  it("asks the agent list for comments on the subject", async () => {
    const api = serveApi(routes())
    renderAuthed(<Harness place={newComment} />)
    await screen.findByRole("checkbox", { name: "Ask" })
    const [listed] = api.calls("GET", "/agents")
    const search = new URLSearchParams(listed?.search)
    expect(search.get("purpose")).toBe("comment_agent")
    expect(search.get("subject")).toBe("dashboard:d1")
  })

  it("remembers the agent for the subject and not for another", async () => {
    serveApi(routes())
    const first = renderAuthed(<Harness place={newComment} />)
    await first.user.click(
      await screen.findByRole("button", {
        name: "Agent: Observer. Choose another agent",
      })
    )
    await first.user.click(
      await screen.findByRole("menuitemradio", { name: /Incident bot/ })
    )
    expect(
      await screen.findByRole("button", {
        name: "Agent: Incident bot. Choose another agent",
      })
    ).toBeVisible()
    first.unmount()

    renderAuthed(<Harness place={newComment} />)
    expect(
      await screen.findByRole("button", {
        name: "Agent: Incident bot. Choose another agent",
      })
    ).toBeVisible()
  })

  it("does not carry the agent to another subject", async () => {
    serveApi(routes())
    const first = renderAuthed(<Harness place={newComment} />)
    await first.user.click(
      await screen.findByRole("button", {
        name: "Agent: Observer. Choose another agent",
      })
    )
    await first.user.click(
      await screen.findByRole("menuitemradio", { name: /Incident bot/ })
    )
    await screen.findByRole("button", {
      name: "Agent: Incident bot. Choose another agent",
    })
    first.unmount()

    renderAuthed(<Harness subject={other} place={newComment} />)
    expect(
      await screen.findByRole("button", {
        name: "Agent: Observer. Choose another agent",
      })
    ).toBeVisible()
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
    await screen.findByRole("checkbox", { name: "Ask" })
    expect(screen.queryByText(/ · /)).toBeNull()
  })

  it("has no recipient or visibility chips and no hint line", async () => {
    serveApi(routes())
    const { container } = renderAuthed(<Harness place={newComment} />)
    await screen.findByRole("checkbox", { name: "Ask" })
    expect(container.textContent).not.toMatch(/To:|Visible to|Enter to send/)
    expect(screen.queryByText(/In a new thread/)).toBeNull()
  })

  it("seeds a reply with the agent the thread follows", async () => {
    const api = serveApi(routes())
    const place: Place = {
      kind: "thread",
      threadId: "t1",
      agent: { kind: "mcp", id: grant },
      agentOff: false,
    }
    const { user } = renderAuthed(
      <Harness
        place={place}
        thread={{
          id: "t1",
          agent: { kind: "mcp", id: grant },
          agentOff: false,
        }}
      />
    )
    await screen.findByRole("button", {
      name: "Agent: Claude Code. Choose another agent",
    })
    await user.type(field(), "And now?{Enter}")
    await waitFor(() =>
      expect(api.calls("POST", "/threads/t1/messages")).toHaveLength(1)
    )
    expect(api.calls("POST", "/threads/t1/messages")[0]?.body).toMatchObject({
      body: `And now? @[Claude Code](mcp:${grant})`,
      to: "agent",
    })
  })

  it("leaves the pick alone for a thread whose agent is off or not offered", async () => {
    serveApi(routes())
    const place: Place = {
      kind: "thread",
      threadId: "t1",
      agent: { kind: "mcp", id: grant },
      agentOff: true,
    }
    renderAuthed(
      <Harness
        place={place}
        thread={{
          id: "t1",
          agent: { kind: "mcp", id: grant },
          agentOff: true,
        }}
      />
    )
    expect(
      await screen.findByRole("button", {
        name: "Agent: Observer. Choose another agent",
      })
    ).toBeVisible()
  })

  it("starts a new comment unticked, and asks once ticked", async () => {
    serveApi(routes())
    const { user } = renderAuthed(<Harness place={newComment} />)
    await screen.findByRole("button", { name: "Comment" })
    const tick = screen.getByRole("checkbox", { name: "Ask" })
    expect(tick).not.toBeChecked()
    await user.click(tick)
    expect(screen.getByRole("button", { name: "Ask" })).toBeVisible()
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
    expect(screen.getByRole("checkbox", { name: "Ask" })).not.toBeChecked()
    await user.type(field(), "Plain reply{Enter}")
    await waitFor(() =>
      expect(api.calls("POST", "/threads/t1/messages")).toHaveLength(1)
    )
    expect(api.calls("POST", "/threads/t1/messages")[0]?.body).toMatchObject({
      body: "Plain reply",
      to: "everyone",
    })
    await user.click(screen.getByRole("checkbox", { name: "Ask" }))
    expect(screen.getByRole("button", { name: "Ask" })).toBeVisible()
  })

  it("forgets the tick when the reply moves to another target", async () => {
    serveApi({ ...routes(), "POST /threads/t2/messages": sent })
    const { user } = renderAuthed(<Switching />)
    const tick = await screen.findByRole("checkbox", { name: "Ask" })
    expect(tick).not.toBeChecked()
    await user.click(tick)
    expect(tick).toBeChecked()
    await user.click(screen.getByRole("button", { name: "Go to t2" }))
    expect(screen.getByRole("checkbox", { name: "Ask" })).not.toBeChecked()
    await user.click(
      screen.getByRole("button", { name: "Go to a new comment" })
    )
    expect(screen.getByRole("checkbox", { name: "Ask" })).not.toBeChecked()
  })

  it("holds Ask while the agents load and lets the user comment", async () => {
    const api = serveApi({
      ...routes(),
      "GET /agents": () => new Promise(() => undefined),
    })
    const { user } = renderAuthed(<Harness place={newComment} />)
    const tick = await screen.findByRole("checkbox", { name: "Ask" })
    expect(tick).not.toBeChecked()
    expect(screen.queryByRole("button", { name: /^Agent:/ })).toBeNull()
    await user.click(tick)
    await user.type(field(), "Early{Enter}")
    expect(screen.getByRole("button", { name: "Ask" })).toHaveAttribute(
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
    expect(screen.queryByRole("checkbox", { name: "Ask" })).toBeNull()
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
      expect(screen.queryByRole("checkbox", { name: "Ask" })).toBeNull()
    )
    expect(screen.getByRole("button", { name: "Comment" })).toBeVisible()
  })
})
