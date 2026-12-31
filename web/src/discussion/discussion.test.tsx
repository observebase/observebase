import { act, screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { threadKeys } from "@/api/keys"
import { componentSchemas } from "@/api/schema.zod.gen"
import { isReplyWantedIn } from "@/chat/thread/reply-focus"
import type {
  Message,
  Thread,
  ThreadWithMessages,
} from "@/comments/thread-queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import { problem, serveApi, type Routes } from "@/test/api-routes"
import { renderAuthed } from "@/test/authed-render"
import { observerActor, runQuestion } from "@/test/run-question"

import { Discussion, DiscussionFeed } from "./discussion"
import {
  askedTitle,
  discussionEntries,
  firstReplyLine,
  foldPageEdits,
  hasThreadLine,
  messagesInOrder,
  messagesOutsideThreads,
  messageVerb,
  quotedText,
  type DiscussionChange,
} from "./discussion-model"
import { threadParam } from "./thread-param"

const target = "observation:o1"

function actor(id: string, label: string) {
  return {
    kind: "user" as const,
    id,
    name: label,
    label,
    origin: null,
    client: null,
    run_id: null,
    acting_for: null,
    agent: null,
  }
}

function thread(partial: Partially<Thread>): Thread {
  return fixture(componentSchemas.Thread, {
    status: "open",
    allowed_actions: ["reply", "resolve"],
    anchor: null,
    block_id: null,
    created_at: "2026-12-01T10:00:00Z",
    ...partial,
  })
}

function message(partial: Partially<Message>): Message {
  return fixture(componentSchemas.Message, {
    is_root: partial.id === partial.thread_id,
    actor: actor("u2", "Grace"),
    created_at: "2026-12-01T10:00:00Z",
    block_id: null,
    reply_to: null,
    edited_at: null,
    ...partial,
  })
}

function change(partial: Partial<DiscussionChange>): DiscussionChange {
  return {
    key: "c1",
    at: "2026-12-01T10:30:00Z",
    actor: actor("u3", "Lin"),
    verb: "edited",
    subject: { id: "b1", title: "Latency" },
    detail: null,
    ...partial,
  }
}

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe("threadParam", () => {
  it.each([
    ["t-1_A", "t-1_A"],
    [["t1", "t2"], "t1"],
    ["bad id", undefined],
    ["x".repeat(65), undefined],
    [3, undefined],
  ])("reads %j as %j", (value, id) => {
    expect(threadParam(value)).toBe(id)
  })
})

describe("discussion model", () => {
  it.each([
    [message({ id: "m1", thread_id: "m1" }), "commented"],
    [message({ id: "m2", thread_id: "m1" }), "replied"],
    [message({ id: "m1", thread_id: "t0", is_root: true }), "commented"],
    [
      message({
        id: "m2",
        thread_id: "m1",
        reply_to: { id: "m1", actor: actor("u1", "Ada"), excerpt: "" },
      }),
      "replied to Ada",
    ],
    [
      message({
        id: "m1",
        thread_id: "m1",
        mentions: [{ kind: "agent", id: "a", name: "observer" }],
      }),
      "mentioned the agent",
    ],
    [
      message({
        id: "m1",
        thread_id: "m1",
        mentions: [{ kind: "agent", id: "a", name: "observer" }],
        run: { id: "r1", status: "running", assigned_kind: "builtin" },
      }),
      "asked the agent",
    ],
    [
      message({
        id: "m1",
        thread_id: "m1",
        mentions: [{ kind: "user", id: "u1", name: "Ada" }],
      }),
      "commented",
    ],
  ])("names what a message did", (item, verb) => {
    expect(messageVerb(item)).toBe(verb)
  })

  describe("what a discussion shows outside its threads", () => {
    const byRun = { ...actor("agent", "Observer"), run_id: "r1" }
    const run = { id: "r1", status: "succeeded", assigned_kind: "builtin" }

    function entryOf(
      about: Partially<Thread>,
      root: Partially<Message>,
      ...replies: Partially<Message>[]
    ): ThreadWithMessages {
      const home = { thread_id: "m1" }
      return {
        thread: thread({ id: "m1", ...about }),
        messages: [
          message({ id: "m1", ...home, ...root }),
          ...replies.map((reply, index) =>
            message({ id: `r${index + 1}`, ...home, ...reply })
          ),
        ],
      }
    }

    const outside = (entry: ThreadWithMessages) =>
      messagesOutsideThreads([entry]).map((item) => item.id)

    it.each([
      ["a comment nobody answered", entryOf({}, {}), ["m1"], false],
      ["a comment with replies", entryOf({}, {}, {}, {}), ["m1"], true],
      [
        "an asked comment, its answer and a reply",
        entryOf({}, { run } as Partially<Message>, { actor: byRun }, {}),
        ["m1", "r1"],
        true,
      ],
      [
        "an answer asked for in a reply",
        entryOf({}, {}, {}, { actor: byRun }),
        ["m1", "r2"],
        true,
      ],
      [
        "a comment on a block",
        entryOf({ block_id: "b1" }, {}, { actor: byRun }),
        ["m1"],
        true,
      ],
    ])("keeps the right messages of %s", (_, entry, ids, line) => {
      expect(outside(entry)).toEqual(ids)
      expect(hasThreadLine(entry)).toBe(line)
    })

    it("puts the messages of all threads in the order they were written", () => {
      const at = (id: string, created_at: string) => ({
        thread: thread({ id }),
        messages: [message({ id, thread_id: id, created_at })],
      })
      const threads = [
        at("b", "2026-12-01T11:00:00Z"),
        at("c", "2026-12-01T10:00:00Z"),
        at("a", "2026-12-01T11:00:00Z"),
      ]
      expect(messagesInOrder(threads).map((item) => item.id)).toEqual([
        "c",
        "a",
        "b",
      ])
    })
  })

  it("quotes mentions by name", () => {
    expect(
      quotedText("hi @[Ada](user:11111111-1111-4111-8111-111111111111) look")
    ).toBe("hi @Ada look")
  })

  it("names a thread by the question, without the agent it asks", () => {
    expect(askedTitle("Is it slow? @observer\nMore")).toBe("Is it slow?")
  })

  it("orders changes before messages at the same moment", () => {
    const entries = discussionEntries(
      [
        message({
          id: "m1",
          thread_id: "m1",
          created_at: "2026-12-01T10:30:00Z",
        }),
      ],
      [change({ key: "b" }), change({ key: "a", at: "2026-12-01T09:00:00Z" })]
    )
    expect(entries.map((entry) => entry.key)).toEqual([
      "change:a",
      "change:b",
      "message:m1",
    ])
  })

  it("folds neighbouring page edits by one person on one day", () => {
    const edit = (key: string, at: string, by = actor("u1", "Ada")) =>
      change({ key, at, actor: by, editsPage: true })
    const rows = foldPageEdits(
      discussionEntries(
        [
          message({
            id: "m1",
            thread_id: "m1",
            created_at: "2026-12-01T10:30:00Z",
          }),
        ],
        [
          edit("a", "2026-12-01T10:00:00Z"),
          edit("b", "2026-12-01T10:10:00Z"),
          change({ key: "asked", at: "2026-12-01T10:15:00Z" }),
          edit("c", "2026-12-01T10:20:00Z"),
          edit("d", "2026-12-01T10:40:00Z"),
          edit("e", "2026-12-01T10:50:00Z", actor("u2", "Grace")),
          edit("f", "2026-12-04T10:50:00Z", actor("u2", "Grace")),
        ]
      )
    )
    expect(
      rows.map((row) =>
        row.kind === "edits" ? row.changes.map(({ key }) => key) : row.key
      )
    ).toEqual([
      ["a", "b"],
      "change:asked",
      ["c"],
      "message:m1",
      ["d"],
      ["e"],
      ["f"],
    ])
  })
})

describe("Discussion", () => {
  function serveThreads(
    pages: {
      threads: Thread[]
      messages: Message[]
      can_comment: boolean
    },
    routes: Routes = {}
  ) {
    return serveApi({
      "GET /threads": { ...pages, next_cursor: null },
      "GET /mentionables": { users: [], agents: [] },
      ...routes,
    })
  }

  it("shows a round of page edits as one line that opens", async () => {
    serveThreads({ threads: [], messages: [], can_comment: true })
    const onSelect = vi.fn()
    const edit = (key: string, title: string) =>
      change({
        key,
        verb: "changed a block",
        subject: { id: key, title },
        editsPage: true,
      })
    const { user } = renderAuthed(
      <DiscussionFeed
        target={target}
        emptyText="Nothing yet"
        changes={{
          entries: [edit("b1", "Cause"), edit("b2", "Fix")],
          onSelect,
        }}
      />
    )
    const toggle = await screen.findByRole("button", { name: "2 changes" })
    expect(screen.getByText("edited the page")).toBeInTheDocument()
    expect(screen.queryByText("changed a block")).not.toBeInTheDocument()
    await user.click(toggle)
    expect(toggle).toHaveAttribute("aria-expanded", "true")
    await user.click(screen.getByRole("button", { name: "Fix" }))
    expect(onSelect).toHaveBeenCalledWith("b2")
  })

  it("shows messages and changes by day and jumps to a changed block", async () => {
    serveThreads({
      threads: [thread({ id: "m1", block_id: "b1" })],
      messages: [
        message({
          id: "m1",
          thread_id: "m1",
          body: "Latency is up",
          block_id: "b1",
        }),
        message({
          id: "m2",
          thread_id: "m1",
          body: "Agreed",
          actor: actor("u1", "Ada"),
          created_at: "2026-12-01T12:00:00Z",
          edited_at: "2026-12-01T12:05:00Z",
          reply_to: {
            id: "m1",
            actor: actor("u2", "Grace"),
            excerpt:
              "Latency @[Ada](user:11111111-1111-4111-8111-111111111111)",
          },
        }),
      ],
      can_comment: true,
    })
    const onSelect = vi.fn()
    const onShow = vi.fn()
    const { user } = renderAuthed(
      <DiscussionFeed
        target={target}
        emptyText="Nothing yet"
        changes={{ entries: [change({})], onSelect }}
        blocks={{
          items: [{ id: "b1", title: "Latency" }],
          anchor: null,
          onAnchorChange: () => {},
          onShow,
        }}
      />
    )
    const list = await screen.findByRole("list", { name: "Discussion" })
    expect(within(list).getByText("Latency is up")).toBeInTheDocument()
    expect(within(list).getByText("Latency @Ada")).toBeInTheDocument()
    expect(
      within(list).getByText("Latency is up").closest("li")
    ).toHaveAttribute("data-shown-thread", "m1")
    expect(within(list).getByText("replied to Grace")).toBeInTheDocument()
    expect(within(list).getAllByText("edited")).toHaveLength(2)
    await user.click(within(list).getByRole("button", { name: "Show Latency" }))
    expect(onShow).toHaveBeenCalledWith("b1")
    expect(
      screen.getByRole("combobox", { name: "Write on" })
    ).toHaveTextContent("On the whole page")
  })

  it("shows a question of the agent as a card, and its run once", async () => {
    const question = runQuestion()
    serveThreads(
      {
        threads: [thread({ id: "m1" })],
        messages: [
          message({
            id: "m1",
            thread_id: "m1",
            body: "Why is checkout slow?",
            run: { id: "r1", status: "running", assigned_kind: "builtin" },
          }),
          message({
            id: "m2",
            thread_id: "m1",
            body: "The body of the question",
            actor: observerActor,
            question,
          }),
        ],
        can_comment: true,
      },
      {
        "GET /runs/r1": {
          request: fixture(componentSchemas.AgentRequest, {
            id: "r1",
            state: "input_required",
            status: "running",
            started_at: "2026-11-25T14:00:00Z",
            requested_by: { kind: "user", id: "u2", name: "Grace" },
            steps: [],
            question,
          }),
        },
      }
    )
    renderAuthed(<DiscussionFeed target={target} emptyText="Nothing yet" />)
    expect(
      await screen.findByRole("group", { name: "Observer asks Waiting on you" })
    ).toBeVisible()
    expect(await screen.findAllByText(/^Paused after 40 s/)).toHaveLength(1)
    expect(screen.queryByText("The body of the question")).toBeNull()
  })

  describe("block threads", () => {
    function serveBlockThread() {
      serveThreads({
        threads: [
          thread({ id: "m1", block_id: "b1" }),
          thread({ id: "m9", block_id: null }),
        ],
        messages: [
          message({
            id: "m1",
            thread_id: "m1",
            body: "Too tight",
            block_id: "b1",
          }),
          message({ id: "m2", thread_id: "m1", body: "Agreed, widening" }),
          message({ id: "m3", thread_id: "m1", body: "Done" }),
          message({ id: "m9", thread_id: "m9", body: "Plain note" }),
        ],
        can_comment: true,
      })
    }

    it("shows the root of a block thread with a line and keeps its replies out of the feed", async () => {
      serveBlockThread()
      const onOpen = vi.fn()
      const onHover = vi.fn()
      const { user } = renderAuthed(
        <DiscussionFeed
          target={target}
          emptyText="Nothing yet"
          blocks={{
            items: [{ id: "b1", title: "Latency" }],
            onShow: () => {},
            thread: { onOpen, onHover },
          }}
        />
      )
      const list = await screen.findByRole("list", { name: "Discussion" })
      expect(within(list).getByText("Too tight")).toBeInTheDocument()
      expect(within(list).getByText("Plain note")).toBeInTheDocument()
      const card = within(list).getByRole("button", {
        name: "Open the thread on Latency",
      })
      expect(within(list).getAllByText("Agreed, widening")).toEqual([
        within(card).getByText("Agreed, widening"),
      ])
      expect(within(list).queryByText("Done")).toBeNull()
      expect(card).toHaveTextContent("2 replies")
      expect(within(list).queryByText("On Latency")).toBeNull()
      expect(
        within(list).getAllByRole("button", { name: /^Open the thread/ })
      ).toHaveLength(1)
      await user.hover(card)
      expect(onHover).toHaveBeenLastCalledWith("m1")
      await user.unhover(card)
      expect(onHover).toHaveBeenLastCalledWith(null)
      await user.click(card)
      expect(onOpen).toHaveBeenCalledWith("m1")
    })

    it("shows a question about a block with the agent's answer as a reply, and what people add as a line", async () => {
      serveThreads({
        threads: [thread({ id: "m1", block_id: "b1" })],
        messages: [
          message({
            id: "m1",
            thread_id: "m1",
            body: "Add a chart",
            block_id: "b1",
            run: { id: "r1", status: "succeeded" },
          }),
          message({
            id: "m2",
            thread_id: "m1",
            body: "I added the chart.",
            actor: { ...actor("u1", "Observer"), run_id: "r1" },
          }),
          message({ id: "m3", thread_id: "m1", body: "Thanks" }),
        ],
        can_comment: true,
      })
      renderAuthed(
        <DiscussionFeed
          target={target}
          emptyText="Nothing yet"
          blocks={{
            items: [{ id: "b1", title: "Latency" }],
            onShow: () => {},
            thread: { onOpen: () => {}, onHover: () => {} },
          }}
        />
      )
      const list = await screen.findByRole("list", { name: "Discussion" })
      expect(within(list).getByText("I added the chart.")).toBeVisible()
      expect(within(list).getByText("On Latency")).toBeVisible()
      expect(
        within(list).getByRole("button", { name: "Open thread: Thanks" })
      ).toBeVisible()
    })

    it("shows an agent's answer as a line that opens its thread and tells how the run went", async () => {
      serveApi({
        "GET /threads": {
          threads: [thread({ id: "m5" })],
          messages: [
            message({ id: "m5", thread_id: "m5", body: "Why the 5xx?" }),
            message({
              id: "m6",
              thread_id: "m5",
              body: "Answered.",
              actor: { ...actor("agent", "Observer"), run_id: "r1" },
              answer: {
                finding: fixture(componentSchemas.Finding, {
                  id: "f1",
                  agent_request_id: "r1",
                  observation_id: "o1",
                  title: "Payment timed out",
                  markdown:
                    "Payment waited 30 s for the **bank**.\n\n- Read 12 traces.",
                }),
                can_save: false,
                run: null,
              },
            }),
          ],
          can_comment: true,
          next_cursor: null,
        },
        "GET /mentionables": { users: [], agents: [] },
        "GET /runs/r1": {
          request: fixture(componentSchemas.AgentRequest, {
            id: "r1",
            kind: "investigate",
            state: "succeeded",
            started_at: "2026-12-01T10:00:00Z",
            finished_at: "2026-12-01T10:02:10Z",
          }),
        },
      })
      const onOpen = vi.fn()
      const { user } = renderAuthed(
        <DiscussionFeed
          target={target}
          emptyText="Nothing yet"
          blocks={{
            items: [],
            onShow: () => {},
            thread: { onOpen, onHover: () => {} },
          }}
        />
      )
      const card = await screen.findByRole("button", {
        name: "Open thread: Payment timed out",
      })
      expect(card).toHaveAccessibleDescription("Done")
      expect(
        await screen.findByText(/^Payment waited 30 s for the/)
      ).toHaveTextContent("Payment waited 30 s for the bank.")
      expect(screen.queryByText("Read 12 traces.")).toBeNull()
      act(() => card.focus())
      expect(
        await screen.findByText(/^Investigated for 2 min 10 s/)
      ).toBeVisible()
      expect(
        screen.getByText(/^Added to the observation · 1 reply/)
      ).toBeVisible()
      await user.click(card)
      expect(onOpen).toHaveBeenCalledWith("m5")
    })

    it("shows the live step of a custom agent under its name", async () => {
      serveApi({
        "GET /threads": {
          threads: [thread({ id: "m5" })],
          messages: [
            message({
              id: "m5",
              thread_id: "m5",
              body: "Why the 5xx?",
              run: { id: "r1", status: "running", assigned_kind: "builtin" },
            }),
          ],
          can_comment: true,
          next_cursor: null,
        },
        "GET /mentionables": { users: [], agents: [] },
        "GET /runs/r1": {
          request: fixture(componentSchemas.AgentRequest, {
            id: "r1",
            state: "running",
            status: "running",
            steps: [{ status: "ok", message: "Read the error logs" }],
            scope: { custom_agent: { id: "a1", name: "Triage" } },
          }),
        },
      })
      renderAuthed(<DiscussionFeed target={target} emptyText="Nothing yet" />)
      expect(await screen.findByText("Read the error logs")).toBeVisible()
      expect(screen.getByText("Triage")).toBeVisible()
    })

    it("answers at once with the line of the thread a run works in", async () => {
      serveApi({
        "GET /threads": {
          threads: [thread({ id: "m5" })],
          messages: [
            message({
              id: "m5",
              thread_id: "m5",
              body: "Why the 5xx?",
              run: { id: "r1", status: "running", assigned_kind: "builtin" },
            }),
          ],
          can_comment: true,
          next_cursor: null,
        },
        "GET /mentionables": { users: [], agents: [] },
        "GET /runs/r1": {
          request: fixture(componentSchemas.AgentRequest, {
            id: "r1",
            state: "running",
            status: "running",
          }),
        },
      })
      const onOpen = vi.fn()
      const { user } = renderAuthed(
        <DiscussionFeed
          target={target}
          emptyText="Nothing yet"
          blocks={{
            items: [],
            onShow: () => {},
            thread: { onOpen, onHover: () => {} },
          }}
        />
      )
      expect(
        await screen.findByText(/I'm working on this in a thread/)
      ).toBeVisible()
      const line = screen.getByRole("button", {
        name: "Open thread: Why the 5xx?",
      })
      expect(line).toHaveAccessibleDescription("Working")
      await user.click(line)
      expect(onOpen).toHaveBeenCalledWith("m5")
    })

    it("offers to retry a failed answer and links to its run", async () => {
      let retried = false
      serveApi({
        "GET /threads": {
          threads: [thread({ id: "m5" })],
          messages: [
            message({ id: "m5", thread_id: "m5", body: "Why the 5xx?" }),
            message({
              id: "m6",
              thread_id: "m5",
              body: "The run failed: the model did not answer.",
              actor: { ...actor("agent", "Observer"), run_id: "r1" },
            }),
          ],
          can_comment: true,
          next_cursor: null,
        },
        "GET /mentionables": { users: [], agents: [] },
        "GET /runs/r1": () => ({
          request: fixture(componentSchemas.AgentRequest, {
            id: "r1",
            state: "failed",
            status: "failed",
            allowed_actions: retried ? [] : ["retry"],
          }),
        }),
        "POST /runs/r1/retry": () => {
          retried = true
          return {
            request: fixture(componentSchemas.AgentRequest, { id: "r2" }),
          }
        },
      })
      const { user } = renderAuthed(
        <DiscussionFeed target={target} emptyText="Nothing yet" />
      )
      const list = within(
        await screen.findByRole("list", { name: "Discussion" })
      )
      await user.click(await list.findByRole("button", { name: "Retry" }))
      await waitFor(() =>
        expect(list.queryByRole("button", { name: "Retry" })).toBeNull()
      )
      expect(retried).toBe(true)
      expect(screen.getByRole("link", { name: "View the run" })).toBeVisible()
    })

    it("keeps every reply in the feed when the page opens no thread", async () => {
      serveBlockThread()
      renderAuthed(
        <DiscussionFeed
          target={target}
          emptyText="Nothing yet"
          blocks={{
            items: [{ id: "b1", title: "Latency" }],
            onShow: () => {},
          }}
        />
      )
      expect(await screen.findByText("Agreed, widening")).toBeInTheDocument()
      expect(
        screen.queryByRole("button", { name: /^Open the thread/ })
      ).toBeNull()
    })

    it("offers no block to write on when the page only shows blocks", async () => {
      serveBlockThread()
      renderAuthed(
        <DiscussionFeed
          target={target}
          emptyText="Nothing yet"
          blocks={{
            items: [{ id: "b1", title: "Latency" }],
            onShow: () => {},
          }}
        />
      )
      await screen.findByText("Plain note")
      expect(screen.queryByRole("combobox", { name: "Write on" })).toBeNull()
    })
  })

  it("writes about what the page asked about, and forgets it when removed", async () => {
    serveThreads({ threads: [], messages: [], can_comment: true })
    const onRemove = vi.fn()
    const { user } = renderAuthed(
      <DiscussionFeed
        target={target}
        emptyText="Nothing yet"
        about={{ target: { blockId: "b1" }, label: "Root cause", onRemove }}
      />
    )
    expect(await screen.findByText("About Root cause")).toBeVisible()
    await user.click(
      screen.getByRole("button", { name: "Write about the whole page" })
    )
    expect(onRemove).toHaveBeenCalledOnce()
  })

  it("asks the picked agent from a new comment and names the block it is on", async () => {
    const api = serveApi({
      "GET /threads": {
        threads: [],
        messages: [],
        next_cursor: null,
        can_comment: true,
      },
      "GET /mentionables": { users: [], agents: [] },
      "GET /agents": fixture(componentSchemas.AgentsOverview, {
        default_agent_id: "o1",
        agents: [
          fixture(componentSchemas.AgentListItem, {
            id: "o1",
            kind: "builtin",
            name: "Observer",
          }),
        ],
      }),
      "POST /threads": fixture(componentSchemas.ThreadSent, {
        thread: { id: "t9" },
        to: "everyone",
        replayed: false,
      }),
    })
    const { user } = renderAuthed(
      <DiscussionFeed
        target={target}
        emptyText="Nothing yet"
        blocks={{
          items: [{ id: "b1", title: "Latency" }],
          anchor: "b1",
          onAnchorChange: () => {},
          onShow: () => {},
        }}
      />
    )
    expect(await screen.findByText("Latency")).toBeVisible()
    await screen.findByRole("checkbox", { name: "Send to Observer" })
    const tick = screen.getByRole("checkbox", { name: "Send to Observer" })
    expect(tick).not.toBeChecked()
    await user.click(tick)
    const field = screen.getByPlaceholderText("Write a comment")
    await user.type(field, "Why?{Enter}")
    await waitFor(() => expect(api.calls("POST", "/threads")).toHaveLength(1))
    expect(api.calls("POST", "/threads")[0]?.body).toMatchObject({
      target,
      body: "Why? @observer",
      to: "agent",
      block_id: "b1",
    })
  })

  it("opens the thread of a message to reply in it", async () => {
    serveThreads({
      threads: [
        thread({ id: "m1" }),
        thread({ id: "m2", allowed_actions: ["resolve"] }),
      ],
      messages: [
        message({ id: "m1", thread_id: "m1", body: "First" }),
        message({
          id: "m2",
          thread_id: "m2",
          body: "Second",
          actor: actor("u3", "Mei"),
        }),
      ],
      can_comment: true,
    })
    const onOpenThread = vi.fn()
    const { user } = renderAuthed(
      <DiscussionFeed
        target={target}
        emptyText="Nothing yet"
        onOpenThread={onOpenThread}
      />
    )
    const reply = await screen.findByRole("button", {
      name: "Reply in thread to Grace",
    })
    expect(reply).toHaveTextContent("Reply in thread")
    expect(
      screen.queryByRole("button", { name: "Reply in thread to Mei" })
    ).toBeNull()
    await user.click(reply)
    expect(onOpenThread).toHaveBeenCalledExactlyOnceWith("m1")
    expect(isReplyWantedIn("m1")).toBe(true)
  })

  it("shows a line for a reply that follows an agent's message", async () => {
    const run = { id: "r1", status: "succeeded", assigned_kind: "builtin" }
    serveThreads({
      threads: [thread({ id: "m1" })],
      messages: [
        message({ id: "m1", thread_id: "m1", run } as Partially<Message>),
        message({
          id: "m2",
          thread_id: "m1",
          body: "Saved version 4",
          actor: { ...actor("agent", "Observer"), run_id: "r1" },
        }),
        message({ id: "m3", thread_id: "m1", body: "This broke the layout" }),
      ],
      can_comment: true,
    })
    const { container } = renderAuthed(
      <DiscussionFeed
        target={target}
        emptyText="Nothing yet"
        onOpenThread={vi.fn()}
      />
    )
    expect(await screen.findByText("Saved version 4")).toBeVisible()
    const line = "Open thread: This broke the layout"
    expect(screen.getByRole("button", { name: line })).toBeVisible()
    expect(container.querySelector("[data-shown-thread]")).toBeNull()
  })

  it("offers no reply where no thread can open", async () => {
    serveThreads({
      threads: [thread({ id: "m1" })],
      messages: [message({ id: "m1", thread_id: "m1", body: "First" })],
      can_comment: true,
    })
    renderAuthed(<DiscussionFeed target={target} emptyText="Nothing yet" />)
    await screen.findByText("First")
    expect(screen.queryByRole("button", { name: /^Reply/ })).toBeNull()
  })

  it("puts the reader's own message on the right with its actions, and nobody else's", async () => {
    serveThreads({
      threads: [thread({ id: "m1" }), thread({ id: "m2" })],
      messages: [
        message({ id: "m1", thread_id: "m1", body: "From Grace" }),
        message({
          id: "m2",
          thread_id: "m2",
          body: "From me",
          actor: actor("u1", "Ada"),
          edited_at: "2026-12-01T12:05:00Z",
          can_edit: true,
          reactions: [{ emoji: "👍", count: 1, mine: false, actors: [] }],
        }),
      ],
      can_comment: true,
    })
    const onSelect = vi.fn()
    renderAuthed(
      <DiscussionFeed
        target={target}
        emptyText="Nothing yet"
        changes={{
          entries: [change({ actor: actor("u1", "Ada") })],
          onSelect,
        }}
        messageActions={(item) => (
          <button type="button">Keep {item.body}</button>
        )}
      />
    )
    const mine = (await screen.findByText("From me")).closest<HTMLElement>(
      "[data-own]"
    )!
    expect(
      within(mine).getByRole("button", { name: "Thread actions" })
    ).toBeInTheDocument()
    expect(
      within(mine).getByRole("button", { name: "Keep From me" })
    ).toBeInTheDocument()
    expect(within(mine).getByRole("button", { name: /👍/ })).toBeInTheDocument()
    expect(within(mine).getByText("edited")).toBeInTheDocument()
    expect(within(mine).queryByText("commented")).toBeNull()
    expect(screen.getByText("commented")).toBeInTheDocument()
    expect(screen.getByText("From Grace").closest("[data-own]")).toBeNull()
    expect(
      screen.getByRole("button", { name: "Latency" }).closest("[data-own]")
    ).toBeNull()
  })

  describe("reactions", () => {
    const thumbs = "%F0%9F%91%8D"
    const rocket = "%F0%9F%9A%80"
    const grace = { kind: "user" as const, id: "u2", name: "Grace" }
    const ada = { kind: "user" as const, id: "u1", name: "Ada" }
    type Reactions = Message["reactions"]

    function serveReactions(
      initial: Reactions,
      react: (emoji: string, on: boolean) => Reactions,
      canComment = true
    ) {
      let current = initial
      const held: { release: () => void; stale: Reactions | null } = {
        release: () => {},
        stale: null,
      }
      const api = serveApi({
        "GET /threads": async () => {
          const stale = held.stale
          held.stale = null
          if (stale !== null) {
            await new Promise<void>((resolve) => {
              held.release = resolve
            })
          }
          const answer = stale ?? current
          return {
            threads: [thread({ id: "m1" })],
            messages: [
              message({ id: "m1", thread_id: "m1", reactions: answer }),
            ],
            next_cursor: null,
            can_comment: canComment,
          }
        },
        "GET /mentionables": { users: [], agents: [] },
        [`PUT /messages/m1/reactions/${thumbs}`]: () => {
          current = react("👍", true)
          return { message_id: "m1", reactions: current }
        },
        [`DELETE /messages/m1/reactions/${thumbs}`]: () => {
          current = react("👍", false)
          return { message_id: "m1", reactions: current }
        },
        [`PUT /messages/m1/reactions/${rocket}`]: () => {
          current = react("🚀", true)
          return { message_id: "m1", reactions: current }
        },
      })
      return { api, held }
    }

    const graceThumb: Reactions = [
      { emoji: "👍", count: 1, mine: false, actors: [grace] },
    ]

    it("adds the caller's reaction to an emoji others used and takes it back", async () => {
      const { api } = serveReactions(graceThumb, (_, on) =>
        on
          ? [{ emoji: "👍", count: 2, mine: true, actors: [grace, ada] }]
          : graceThumb
      )
      const { user } = renderAuthed(
        <DiscussionFeed target={target} emptyText="Nothing yet" />
      )
      const chip = await screen.findByRole("button", {
        name: "1 reacted 👍, Grace",
      })
      expect(chip).toHaveAttribute("aria-pressed", "false")
      await user.click(chip)
      const mine = await screen.findByRole("button", {
        name: "2 reacted 👍, Grace, Ada",
      })
      expect(mine).toHaveAttribute("aria-pressed", "true")
      expect(api.calls("PUT", `/messages/m1/reactions/${thumbs}`)).toHaveLength(
        1
      )
      await user.click(mine)
      expect(
        await screen.findByRole("button", { name: "1 reacted 👍, Grace" })
      ).toHaveAttribute("aria-pressed", "false")
      expect(
        api.calls("DELETE", `/messages/m1/reactions/${thumbs}`)
      ).toHaveLength(1)
    })

    it("offers a palette for a new reaction, also to someone who cannot comment, and sends it once", async () => {
      const { api } = serveReactions(
        [],
        () => [{ emoji: "🚀", count: 1, mine: true, actors: [ada] }],
        false
      )
      const { user } = renderAuthed(
        <DiscussionFeed target={target} emptyText="Nothing yet" />
      )
      await user.click(
        await screen.findByRole("button", { name: "Add a reaction" })
      )
      const rocketButton = await screen.findByRole("button", {
        name: "React with 🚀",
      })
      await user.dblClick(rocketButton)
      expect(
        await screen.findByRole("button", { name: "1 reacted 🚀, Ada" })
      ).toHaveAttribute("aria-pressed", "true")
      expect(api.calls("PUT", `/messages/m1/reactions/${rocket}`)).toHaveLength(
        1
      )
    })

    it("moves focus to the add button when the last reaction of an emoji goes", async () => {
      serveReactions(
        [{ emoji: "👍", count: 1, mine: true, actors: [ada] }],
        () => []
      )
      const { user } = renderAuthed(
        <DiscussionFeed target={target} emptyText="Nothing yet" />
      )
      await user.click(
        await screen.findByRole("button", { name: "1 reacted 👍, Ada" })
      )
      await waitFor(() =>
        expect(
          screen.getByRole("button", { name: "Add a reaction" })
        ).toHaveFocus()
      )
    })

    it("keeps a reaction made while a refetch was already in flight", async () => {
      const { held } = serveReactions(graceThumb, () => [
        { emoji: "👍", count: 2, mine: true, actors: [grace, ada] },
      ])
      const { user, queryClient } = renderAuthed(
        <DiscussionFeed target={target} emptyText="Nothing yet" />
      )
      const chip = await screen.findByRole("button", {
        name: "1 reacted 👍, Grace",
      })
      held.stale = graceThumb
      void queryClient.invalidateQueries({ queryKey: threadKeys.list(target) })
      await user.click(chip)
      held.release()
      expect(
        await screen.findByRole("button", {
          name: "2 reacted 👍, Grace, Ada",
        })
      ).toHaveAttribute("aria-pressed", "true")
      await new Promise((resolve) => setTimeout(resolve, 50))
      expect(
        screen.getByRole("button", { name: "2 reacted 👍, Grace, Ada" })
      ).toBeInTheDocument()
    })
  })

  it("folds resolved threads away until they are asked for", async () => {
    serveThreads({
      threads: [
        thread({ id: "m1" }),
        thread({ id: "m2", status: "resolved", allowed_actions: ["reopen"] }),
        thread({ id: "m3", status: "resolved", allowed_actions: ["reopen"] }),
      ],
      messages: [
        message({ id: "m1", thread_id: "m1", body: "Still open" }),
        message({ id: "m2", thread_id: "m2", body: "Settled one" }),
        message({ id: "m3", thread_id: "m3", body: "Settled two" }),
      ],
      can_comment: true,
    })
    const { user } = renderAuthed(
      <DiscussionFeed target={target} emptyText="Nothing yet" />
    )
    expect(await screen.findByText("Still open")).toBeInTheDocument()
    expect(screen.queryByText("Settled one")).not.toBeInTheDocument()
    const fold = screen.getByRole("button", { name: "2 resolved threads" })
    expect(fold).toHaveAttribute("aria-expanded", "false")
    await user.click(fold)
    expect(screen.getByText("Settled one")).toBeInTheDocument()
    expect(screen.getByText("Settled two")).toBeInTheDocument()
    expect(fold).toHaveAttribute("aria-expanded", "true")
    await user.click(fold)
    expect(screen.queryByText("Settled one")).not.toBeInTheDocument()
  })

  it("keeps the focused thread out of the fold", async () => {
    serveThreads({
      threads: [
        thread({ id: "m1" }),
        thread({ id: "m2", status: "resolved", allowed_actions: ["reopen"] }),
        thread({ id: "m3", status: "resolved", allowed_actions: ["reopen"] }),
      ],
      messages: [
        message({ id: "m1", thread_id: "m1", body: "Still open" }),
        message({ id: "m2", thread_id: "m2", body: "Settled one" }),
        message({ id: "m3", thread_id: "m3", body: "Settled two" }),
      ],
      can_comment: true,
    })
    renderAuthed(
      <DiscussionFeed
        target={target}
        emptyText="Nothing yet"
        focusedThreadId="m2"
      />
    )
    expect(await screen.findByText("Settled one")).toBeInTheDocument()
    expect(screen.queryByText("Settled two")).not.toBeInTheDocument()
    expect(
      screen.getByRole("button", { name: "1 resolved thread" })
    ).toBeInTheDocument()
  })

  it("highlights the root of a focused thread whose id is not its root message id", async () => {
    serveThreads({
      threads: [thread({ id: "legacy" })],
      messages: [
        message({
          id: "m1",
          thread_id: "legacy",
          is_root: true,
          body: "The root",
        }),
        message({
          id: "m2",
          thread_id: "legacy",
          is_root: false,
          body: "A reply",
        }),
      ],
      can_comment: true,
    })
    renderAuthed(
      <DiscussionFeed
        target={target}
        emptyText="Nothing yet"
        focusedThreadId="legacy"
      />
    )
    const root = (await screen.findByText("The root")).closest("li")
    expect(root).toHaveAttribute("aria-current", "true")
    expect(screen.getByText("A reply").closest("li")).not.toHaveAttribute(
      "aria-current"
    )
  })

  it("says so when every thread is resolved and folded", async () => {
    serveThreads({
      threads: [
        thread({ id: "m2", status: "resolved", allowed_actions: ["reopen"] }),
      ],
      messages: [message({ id: "m2", thread_id: "m2", body: "Settled" })],
      can_comment: true,
    })
    renderAuthed(<DiscussionFeed target={target} emptyText="Nothing yet" />)
    expect(
      await screen.findByText("Every thread here is resolved.")
    ).toBeInTheDocument()
    expect(screen.queryByText("Nothing yet")).not.toBeInTheDocument()
    expect(screen.queryByText("Settled")).not.toBeInTheDocument()
  })

  it("offers no fold when every thread is open", async () => {
    serveThreads({
      threads: [thread({ id: "m1" })],
      messages: [message({ id: "m1", thread_id: "m1", body: "Open" })],
      can_comment: true,
    })
    renderAuthed(<DiscussionFeed target={target} emptyText="Nothing yet" />)
    expect(await screen.findByText("Open")).toBeInTheDocument()
    expect(screen.queryByText(/resolved thread/)).not.toBeInTheDocument()
  })

  it("says so when a discussion is empty", async () => {
    serveThreads({ threads: [], messages: [], can_comment: true })
    renderAuthed(<DiscussionFeed target={target} emptyText="No messages yet" />)
    expect(await screen.findByText("No messages yet")).toBeInTheDocument()
  })

  it("shows a read-only reader the read-only action instead of writing", async () => {
    serveThreads({
      threads: [thread({ id: "t1", allowed_actions: [] })],
      messages: [],
      can_comment: false,
    })
    renderAuthed(
      <DiscussionFeed
        target={target}
        emptyText="Nothing"
        readOnlyAction={<button type="button">Ask for access</button>}
      />
    )
    expect(
      await screen.findByRole("button", { name: "Ask for access" })
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        "You can read this discussion. Users who can comment write here."
      )
    ).toBeInTheDocument()
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument()
  })

  it("offers a retry when the discussion cannot load", async () => {
    let fail = true
    serveApi({
      "GET /agents": fixture(componentSchemas.AgentsOverview, { agents: [] }),
      "GET /threads": () =>
        fail
          ? problem(500, "internal", "database is down")
          : { threads: [], messages: [], next_cursor: null, can_comment: true },
    })
    const { user } = renderAuthed(
      <DiscussionFeed target={target} emptyText="Nothing here" />
    )
    expect(
      await screen.findByText("Could not load the discussion")
    ).toBeInTheDocument()
    expect(screen.getByText("Database is down.")).toBeInTheDocument()
    fail = false
    await user.click(screen.getByRole("button", { name: /Try again|Retry/ }))
    expect(await screen.findByText("Nothing here")).toBeInTheDocument()
  })

  it("announces new messages from other users", async () => {
    let messages = [message({ id: "m1", thread_id: "m1" })]
    serveApi({
      "GET /threads": () => ({
        threads: [thread({ id: "m1" })],
        messages,
        next_cursor: null,
        can_comment: true,
      }),
    })
    const { queryClient } = renderAuthed(
      <Discussion target={target} emptyText="Nothing" />
    )
    expect(
      await screen.findByRole("complementary", { name: "Discussion" })
    ).toBeInTheDocument()
    await screen.findByRole("list", { name: "Discussion" })
    messages = [
      ...messages,
      message({
        id: "m2",
        thread_id: "m1",
        actor: actor("u5", "Lin"),
        created_at: "2026-12-01T11:00:00Z",
      }),
      message({
        id: "m3",
        thread_id: "m1",
        actor: actor("u1", "Ada"),
        created_at: "2026-12-01T11:01:00Z",
      }),
    ]
    await queryClient.invalidateQueries()
    const statusText = () =>
      screen
        .getAllByRole("status")
        .map((status) => status.textContent)
        .join(" ")
    await waitFor(() => expect(statusText()).toContain("New message from Lin"))
    expect(statusText()).not.toContain("from Ada")
  })
  describe("on a dashboard", () => {
    const dashboardTarget = "dashboard:d1"
    const panels = [{ id: "p1", title: "Errors by route" }]

    function serveDashboardThreads(extra: Routes = {}) {
      return serveApi({
        "GET /threads": {
          threads: [
            thread({
              id: "m1",
              panel_id: "p1",
              anchor: {
                kind: "time",
                pos: { x: 0.2, y: 0.4 },
                from: "2026-12-01T13:43:00Z",
              },
            }),
          ],
          messages: [
            message({
              id: "m1",
              thread_id: "m1",
              body: "The spike lines up with the deploy. Which routes?",
              created_at: "2026-12-01T14:05:00Z",
            }),
            message({
              id: "m2",
              thread_id: "m1",
              body: "Only the payment routes",
              actor: actor("u3", "Mei"),
              created_at: "2026-12-01T14:06:00Z",
            }),
          ],
          next_cursor: null,
          can_comment: true,
        },
        "GET /mentionables": { users: [], agents: [] },
        "GET /objects/thread/card": {
          kind: "thread",
          id: "m1",
          parent_id: null,
          title: "Which routes?",
          text: "",
          links: [{ kind: "chat", id: "c1", parent_id: null }],
          state: { name: "open", allowed_actions: [] },
        },
        ...extra,
      })
    }

    it("lists a reply under its comment and shows no card for a plain thread", async () => {
      serveDashboardThreads()
      renderAuthed(
        <DiscussionFeed
          target={dashboardTarget}
          emptyText="Nothing yet"
          blocks={{
            items: panels,
            anchor: null,
            onAnchorChange: () => {},
            onShow: () => {},
          }}
        />
      )
      const list = await screen.findByRole("list", { name: "Discussion" })
      expect(
        await within(list).findByText("Only the payment routes")
      ).toBeVisible()
      expect(
        within(list).getAllByText(
          "The spike lines up with the deploy. Which routes?"
        )
      ).toHaveLength(1)
      expect(within(list).queryByText(/Open thread/)).toBeNull()
      expect(within(list).queryByText("1 reply · Mei")).toBeNull()
    })

    it("turns an asked comment into its answer within 10 seconds of the run's end, with no event from the stream", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true })
      let ended = false
      const root = message({
        id: "m7",
        thread_id: "m7",
        body: "Why the dip? @observer",
        run: { id: "r7", status: "running", assigned_kind: "builtin" },
      })
      const answer = message({
        id: "m8",
        thread_id: "m7",
        body: "Answered.",
        actor: { ...actor("agent", "Observer"), run_id: "r7" },
      })
      serveApi({
        "GET /threads": () => ({
          threads: [thread({ id: "m7", panel_id: null })],
          messages: ended ? [root, answer] : [root],
          next_cursor: null,
          can_comment: true,
        }),
        "GET /mentionables": { users: [], agents: [] },
        "GET /objects/thread/card": () => problem(404, "not_found"),
        "GET /runs/r7": () => ({
          request: fixture(componentSchemas.AgentRequest, {
            id: "r7",
            state: ended ? "succeeded" : "running",
            status: ended ? "succeeded" : "running",
            usage: null,
          }),
        }),
      })
      renderAuthed(
        <DiscussionFeed target={dashboardTarget} emptyText="Nothing yet" />
      )
      expect(await screen.findByText("Thinking")).toBeInTheDocument()
      ended = true
      await act(() => vi.advanceTimersByTimeAsync(10_000))
      await waitFor(() => expect(screen.queryByText("Thinking")).toBeNull())
    })

    it("puts the panel and the time of its spot above a message anchored to a panel", async () => {
      serveDashboardThreads()
      const onShow = vi.fn()
      const { user } = renderAuthed(
        <DiscussionFeed
          target={dashboardTarget}
          emptyText="Nothing yet"
          blocks={{
            items: panels,
            anchor: null,
            onAnchorChange: () => {},
            onShow,
          }}
        />
      )
      const chip = await screen.findByRole("button", {
        name: "Show Errors by route",
      })
      expect(chip).toHaveTextContent("Errors by route · 2026-12-01 13:43")
      expect(screen.queryByText("On Errors by route")).toBeNull()
      await user.click(chip)
      expect(onShow).toHaveBeenCalledWith("p1")
    })

    it("shows the reply a focused address names, even in a resolved thread", async () => {
      serveApi({
        "GET /threads": {
          threads: [thread({ id: "m1", status: "resolved" })],
          messages: [
            message({ id: "m1", thread_id: "m1", body: "Which routes?" }),
            message({
              id: "m2",
              thread_id: "m1",
              body: "Only the payment routes",
              actor: actor("u3", "Mei"),
              created_at: "2026-12-01T10:05:00Z",
            }),
          ],
          next_cursor: null,
          can_comment: true,
        },
        "GET /mentionables": { users: [], agents: [] },
        "GET /objects/thread/card": () => problem(404, "not_found"),
      })
      renderAuthed(
        <DiscussionFeed
          target={dashboardTarget}
          emptyText="Nothing yet"
          focusedThreadId="m2"
        />
      )
      const reply = await screen.findByText("Only the payment routes")
      expect(reply.closest("li")).toHaveAttribute("aria-current", "true")
    })
  })
})

it.each([
  ["Answered.", "Payment waited for the bank."],
  ["Agreed, widening", "Agreed, widening"],
])("names a thread whose reply says %s by %s", (body, line) => {
  const reply = message({
    id: "m2",
    thread_id: "m1",
    body,
    answer: {
      finding: fixture(componentSchemas.Finding, {
        markdown: "Payment waited for the **bank**.\n\n- Read 12 traces.",
      }),
      can_save: false,
      run: null,
    },
  })
  const entry = { thread: thread({ id: "m1" }), messages: [reply] }
  expect(firstReplyLine([entry], "m1")).toBe(line)
})
