import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"

import { applyInboxChange, unreadAfter, type InboxPages } from "./inbox-cache"
import {
  groupItems,
  itemExcerpt,
  itemHint,
  itemLink,
  itemText,
  reasonLabel,
  unreadObservationIds,
  type InboxItem,
} from "./inbox-item"
import { inboxChoice } from "./inbox-views"
import { gateLiveToasts, planLiveToasts } from "./live-toasts"

const ada = {
  kind: "user" as const,
  id: "u2",
  name: "Ada",
  label: "Ada",
  run_id: null,
}

const observer = { kind: "builtin" as const, name: "Observer", client: null }
const saved = {
  kind: "custom" as const,
  name: "Checkout watcher",
  client: null,
}
const a2a = { kind: "a2a" as const, name: "Incident bot", client: null }
const pager = { kind: "service_account" as const, name: "pager", client: null }
const connected = { kind: "mcp" as const, name: "Cursor", client: "Cursor" }

function inboxItem(partial: Partially<InboxItem>): InboxItem {
  return fixture(componentSchemas.InboxItem, {
    seq: 1,
    type: "thread.mentioned",
    target: { kind: "thread", id: "t1" },
    actor: ada,
    data: {},
    reason: null,
    unread: false,
    state: "read",
    target_title: null,
    excerpt: null,
    question: null,
    chat_id: null,
    thread_id: null,
    dashboard_id: null,
    folder_id: null,
    created_at: "2026-12-01T10:00:00Z",
    ...partial,
  })
}

const text = (partial: Partially<InboxItem>) => {
  const { actor, verb, object } = itemText(inboxItem(partial))
  return [actor, verb, object].filter((part) => part !== "").join(" ")
}

const home = { path: "/", showsThread: () => false }

describe("itemText", () => {
  it.each<[Partially<InboxItem>, string]>([
    [
      {
        type: "run.input_requested",
        target: { kind: "run", id: "r1" },
        actor: { ...ada, label: "Observer", run_id: "r1", agent: observer },
        reason: "question",
        question: "Why is checkout slow?",
        excerpt: "Which region?",
      },
      "Observer asked you about Why is checkout slow?",
    ],
    [
      {
        type: "folder.renamed",
        target: { kind: "folder", id: "f1" },
        data: { title: "Billing", from_title: "Payments" },
      },
      "Ada renamed Billing",
    ],
    [
      {
        type: "custom_agent.updated",
        target: { kind: "custom_agent", id: "a1" },
        data: { name: "Checkout watcher", changed: ["tools"], version: 2 },
      },
      "Ada updated Checkout watcher",
    ],
    [
      {
        type: "home_dashboard.cleared",
        target: { kind: "home_dashboard", id: "d1" },
        data: { dashboard_id: "d1" },
      },
      "Ada cleared a home dashboard",
    ],
    [
      { type: "proposal.opened", data: { title: "Add notes" } },
      "Ada proposed Add notes",
    ],
    [{ type: "proposal.opened" }, "Ada proposed a change to a dashboard"],
    [
      {
        type: "observation.block_added",
        data: { state: "requested" },
        target_title: "Outage",
      },
      "Ada suggested a block on Outage",
    ],
    [
      { type: "observation.block_added" },
      "Ada added a block to an observation",
    ],
    [
      { type: "proposal.merged", data: { title: "Notes", version: 4 } },
      "Ada merged your proposal Notes as version 4",
    ],
    [
      { type: "proposal.discarded", target_title: "Notes" },
      "Ada discarded your proposal Notes",
    ],
    [{ type: "proposal.merged" }, "Ada merged your proposal a proposal"],
    [
      {
        type: "thread.mentioned",
        target_title: "Hi @[Bo](user:11111111-1111-4111-8111-111111111111)",
      },
      "Ada mentioned you on Hi @Bo",
    ],
    [
      {
        type: "thread.mentioned",
        data: { object: { kind: "observation", id: "o1" } },
      },
      "Ada mentioned you on an observation",
    ],
    [
      {
        type: "thread.mentioned",
        data: { object: { kind: "nope", id: "o1" } },
      },
      "Ada mentioned you on a thread",
    ],
    [
      { type: "thread.mentioned", data: { object: { kind: 3 } } },
      "Ada mentioned you on a thread",
    ],
    [
      { type: "thread.replied", question: "Why slow?" },
      'Ada answered "Why slow?"',
    ],
    [
      {
        type: "thread.replied",
        question: "Why slow?",
        actor: { ...ada, run_id: "r1", label: "Observer", agent: observer },
      },
      'Observer answered "Why slow?"',
    ],
    [
      {
        type: "thread.replied",
        actor: { ...ada, run_id: "r1", label: "Observer", agent: observer },
      },
      "Observer answered on a thread",
    ],
    [
      {
        type: "thread.replied",
        question: "Why slow?",
        actor: {
          ...ada,
          run_id: "r1",
          label: "Checkout watcher",
          agent: saved,
        },
      },
      'Checkout watcher answered "Why slow?"',
    ],
    [
      {
        type: "thread.replied",
        actor: { ...ada, run_id: "r1", label: "Incident bot", agent: a2a },
      },
      "Incident bot answered on a thread",
    ],
    [
      {
        type: "thread.replied",
        actor: { ...ada, run_id: "r1", label: "pager", agent: pager },
      },
      "pager answered on a thread",
    ],
    [
      {
        type: "thread.replied",
        actor: {
          ...ada,
          run_id: "r1",
          label: "Cursor",
          acting_for: { kind: "user", id: "u2", name: "Ada" },
          agent: connected,
        },
      },
      "Cursor, Ada's agent replied on a thread",
    ],
    [
      {
        type: "thread.replied",
        actor: { ...ada, agent: connected },
      },
      "Ada, via Cursor replied on a thread",
    ],
    [
      { type: "thread.replied", target_title: "Latency" },
      "Ada replied on Latency",
    ],
    [
      {
        type: "access_request.opened",
        data: { object: { kind: "observation", id: "o" } },
      },
      "Ada asked for comment access to an observation",
    ],
    [
      { type: "access_request.opened" },
      "Ada asked for comment access to a dashboard",
    ],
    [
      { type: "datasource_access.requested", target_title: "CH" },
      "Ada asked for read access to CH",
    ],
    [
      { type: "datasource_access.requested" },
      "Ada asked for read access to a datasource",
    ],
    [
      { type: "run.failed", target: { kind: "run", id: "r" } },
      "Your run failed on a request",
    ],
    [{ type: "run.failed", question: "Why?" }, "Your run failed on Why?"],
    [
      { type: "run.failed", question: "Why?", target_title: "Checkout" },
      "Your run failed on Checkout: Why?",
    ],
    [
      {
        type: "run.succeeded",
        reason: "repaired",
        data: { dashboard_title: "API", panels_repaired: 1 },
      },
      "Ada repaired 1 panel on API",
    ],
    [
      {
        type: "run.succeeded",
        reason: "repaired",
        data: { dashboard_title: "API", panels_repaired: 3 },
      },
      "Ada repaired 3 panels on API",
    ],
    [
      {
        type: "run.succeeded",
        reason: "repaired",
        data: { result_version: 7 },
      },
      "Your repair saved version 7",
    ],
    [
      {
        type: "run.succeeded",
        reason: "repaired",
        data: { result_version: 1.5 },
      },
      "Your repair saved a version",
    ],
    [
      {
        type: "dashboard.version_created",
        target: { kind: "dashboard", id: "d" },
      },
      "Ada version created a dashboard",
    ],
  ])("describes %j", (partial, sentence) => {
    expect(text(partial)).toBe(sentence)
  })
})

describe("itemLink", () => {
  it.each<[Partially<InboxItem>, unknown]>([
    [
      { type: "folder.created", target: { kind: "folder", id: "f1" } },
      { to: "/f/f1" },
    ],
    [
      {
        type: "home_dashboard.set",
        target: { kind: "home_dashboard", id: "d1" },
      },
      { to: "/d/d1" },
    ],
    [{ target: { kind: "proposal", id: "p1" } }, { to: "/proposals/p1" }],
    [{ target: { kind: "observation", id: "o1" } }, { to: "/o/o1" }],
    [{ target: { kind: "alert", id: "a1" } }, { to: "/alerts/a1" }],
    [{ target: { kind: "run", id: "r1" } }, { to: "/c/r1" }],
    [
      {
        type: "run.failed",
        reason: "run_failed",
        target: { kind: "run", id: "r1" },
        chat_id: null,
        thread_id: null,
      },
      { to: "/c/r1" },
    ],
    [{ target: { kind: "run", id: "r1" }, chat_id: "c1" }, { to: "/chats/c1" }],
    [
      {
        type: "run.input_requested",
        reason: "question",
        target: { kind: "run", id: "r8" },
        chat_id: "c1",
        thread_id: "t1",
      },
      { to: "/chats/c1/t/t1" },
    ],
    [
      { target: { kind: "run", id: "r1" }, chat_id: "c1", thread_id: "t1" },
      { to: "/chats/c1/t/t1" },
    ],
    [{ target: { kind: "finding", id: "f1" } }, { to: "/findings/f1" }],
    [
      { type: "finding.created", target: { kind: "run", id: "r1" } },
      { to: "/findings/r1" },
    ],
    [
      { target: { kind: "dashboard", id: "d1" }, data: { title: "My API" } },
      { to: "/d/d1/my-api" },
    ],
    [
      { target: { kind: "datasource_access", id: "x" } },
      { to: "/datasources" },
    ],
    [
      { target: { kind: "annotation", id: "a" }, dashboard_id: "d1" },
      { to: "/d/d1" },
    ],
    [{ target: { kind: "annotation", id: "a" } }, null],
    [
      { target: { kind: "custom_agent", id: "a1" } },
      { to: "/agents/custom/a1" },
    ],
    [{ target: { kind: "webhook", id: "w" } }, null],
    [
      {
        target: { kind: "thread", id: "t1" },
        data: { object: { kind: "dashboard", id: "d1" } },
      },
      { to: "/d/d1", search: { thread: "t1" } },
    ],
    [
      {
        target: { kind: "thread", id: "t1" },
        data: { object: { kind: "observation", id: "o1" } },
      },
      { to: "/o/o1", search: { thread: "t1" } },
    ],
    [
      {
        target: { kind: "thread", id: "t1" },
        data: { object: { kind: "proposal", id: "p1" } },
      },
      { to: "/proposals/p1", search: { thread: "t1" } },
    ],
    [
      {
        target: { kind: "thread", id: "t1" },
        dashboard_id: "d1",
        data: { object: { kind: "annotation", id: "a" } },
      },
      { to: "/d/d1" },
    ],
    [
      {
        target: { kind: "thread", id: "t1" },
        data: { object: { kind: "annotation", id: "a" } },
      },
      null,
    ],
    [
      {
        target: { kind: "thread", id: "t1" },
        data: { object: { kind: "run", id: "r" } },
      },
      null,
    ],
    [{ target: { kind: "thread", id: "t1" } }, null],
    [
      { target: { kind: "access_request", id: "x" }, data: { general: true } },
      { to: "/users" },
    ],
    [
      {
        target: { kind: "access_request", id: "x" },
        data: { general: true },
        actor: { ...ada, kind: "service_account" },
      },
      { to: "/keys" },
    ],
    [
      {
        target: { kind: "access_request", id: "x" },
        data: { object: { kind: "dashboard", id: "d1" } },
      },
      { to: "/d/d1", search: { share: "1" } },
    ],
    [
      { target: { kind: "access_request", id: "x" }, folder_id: "f1" },
      { to: "/f/f1", search: { settings: "1" } },
    ],
    [{ target: { kind: "access_request", id: "x" } }, null],
    [{ type: "run.succeeded", reason: "repaired" }, null],
    [
      { type: "run.succeeded", reason: "repaired", dashboard_id: "d1" },
      { to: "/d/d1" },
    ],
    [
      {
        type: "run.succeeded",
        reason: "repaired",
        dashboard_id: "d1",
        data: { result_version: 3 },
      },
      { to: "/d/d1/versions", search: { from: 2, to: 3 } },
    ],
  ])("links %j", (partial, link) => {
    expect(itemLink(inboxItem(partial))).toEqual(link)
  })
})

describe("inbox item details", () => {
  it("hints how to grant access to General", () => {
    expect(itemHint(inboxItem({}))).toBeNull()
    expect(itemHint(inboxItem({ data: { general: true } }))).toContain(
      "Raise Ada's role on Users"
    )
    expect(
      itemHint(
        inboxItem({
          data: { general: true },
          actor: { ...ada, kind: "service_account" },
        })
      )
    ).toContain("on API keys")
  })

  it("shows only a non-empty excerpt", () => {
    expect(itemExcerpt(inboxItem({ excerpt: "" }))).toBeNull()
    expect(itemExcerpt(inboxItem({ excerpt: "Look" }))).toBe("Look")
    expect(
      itemExcerpt(
        inboxItem({
          reason: "run_failed",
          excerpt: "the model provider returned an error",
        })
      )
    ).toBe("The model provider returned an error")
    expect(itemExcerpt(inboxItem({ reason: "mention", excerpt: "lgtm" }))).toBe(
      "lgtm"
    )
  })

  it("labels reasons", () => {
    expect(reasonLabel("datasource_access")).toBe("Read access")
    expect(reasonLabel("custom_agent_wake")).toBe("Agent wake")
    expect(reasonLabel("question")).toBe("Question")
    expect(reasonLabel("custom_agent_finding")).toBe("Agent finding")
  })

  it("reads a custom agent's finding as from the agent, with the finding as its excerpt", () => {
    const found = {
      type: "custom_agent.found" as const,
      reason: "custom_agent_finding" as const,
      target: { kind: "custom_agent" as const, id: "a1" },
      data: { name: "Checkout watcher", text: "Checkout errors doubled" },
      excerpt: "Checkout errors doubled",
    }
    expect(text(found)).toBe("Finding from Checkout watcher")
    expect(itemExcerpt(inboxItem(found))).toBe("Checkout errors doubled")
    expect(itemLink(inboxItem(found))).toEqual({ to: "/agents/custom/a1" })
  })

  describe("a custom agent's wake", () => {
    const woke = {
      type: "custom_agent.woke" as const,
      reason: "custom_agent_wake" as const,
      target: { kind: "custom_agent" as const, id: "a1" },
      data: {
        name: "Checkout watcher",
        text: "Woke Checkout watcher: error_rate of checkout was 6.1, above 5",
      },
    }
    const refused = {
      ...woke,
      type: "custom_agent.wake_refused" as const,
      data: {
        name: "Checkout watcher",
        text: "Did not wake Checkout watcher (it woke 6 minutes ago and is quiet for 30 minutes): schedule every 10m0s",
      },
    }

    it("reads Woke agent and the cause", () => {
      expect(text(woke)).toBe("Woke Checkout watcher")
      expect(itemExcerpt(inboxItem(woke))).toBe(
        "error_rate of checkout was 6.1, above 5"
      )
    })

    it("reads Did not wake agent with the reason, and the cause", () => {
      expect(text(refused)).toBe(
        "Did not wake Checkout watcher (it woke 6 minutes ago and is quiet for 30 minutes)"
      )
      expect(itemExcerpt(inboxItem(refused))).toBe("schedule every 10m0s")
    })

    it("falls back to the server's excerpt when the text does not parse", () => {
      const odd = {
        ...woke,
        data: { name: "Checkout watcher", text: "Odd" },
        excerpt: "Odd",
      }
      expect(text(odd)).toBe("Woke Checkout watcher")
      expect(itemExcerpt(inboxItem(odd))).toBe("Odd")
      expect(text({ ...refused, data: {} })).toBe("Did not wake a custom agent")
      expect(
        text({
          ...refused,
          data: { name: "A", text: "Did not wake A (no end" },
        })
      ).toBe("Did not wake A")
      expect(
        text({ ...woke, data: { name: "A", text: "Did not wake A (x): y" } })
      ).toBe("Woke A")
    })
  })

  it("puts what needs the reader before workspace activity", () => {
    const needs = inboxItem({ seq: 2, reason: "mention" })
    const rest = inboxItem({ seq: 1 })
    expect(groupItems([rest, needs])).toEqual([
      { key: "needs", label: "Needs you", items: [needs] },
      { key: "activity", label: "Other activity", items: [rest] },
    ])
    expect(groupItems([rest]).map((group) => group.key)).toEqual(["activity"])
  })

  it("collects observations with unread items", () => {
    expect([
      ...unreadObservationIds([
        inboxItem({ unread: true, target: { kind: "observation", id: "o1" } }),
        inboxItem({
          unread: true,
          data: { object: { kind: "observation", id: "o2" } },
        }),
        inboxItem({ unread: false, target: { kind: "observation", id: "o3" } }),
        inboxItem({ unread: true, target: { kind: "dashboard", id: "d" } }),
      ]),
    ]).toEqual(["o1", "o2"])
  })
})

describe("inboxChoice", () => {
  it.each([
    [{}, { view: "for_you", filter: "open" }],
    [
      { view: "mentions", filter: "done", item: "42" },
      { view: "mentions", filter: "done", item: 42 },
    ],
    [
      { view: "nope", filter: "nope", item: 7 },
      { view: "for_you", filter: "open", item: 7 },
    ],
    [{ item: "x1" }, { view: "for_you", filter: "open" }],
  ])("reads %j from the address", (search, choice) => {
    expect(inboxChoice(search)).toEqual(choice)
  })
})

describe("inbox cache", () => {
  function pages(items: InboxItem[], unread: number): InboxPages {
    return {
      pages: [{ items, next_cursor: null, unread_count: unread }],
      pageParams: [undefined],
    }
  }
  const a = inboxItem({
    seq: 1,
    reason: "mention",
    unread: true,
    state: "unread",
  })
  const b = inboxItem({
    seq: 2,
    reason: "reply",
    unread: true,
    state: "unread",
  })
  const c = inboxItem({ seq: 3, reason: null, unread: true, state: "unread" })
  const list = pages([a, b, c], 2)

  it("counts only newer unread items needing the reader after reading through", () => {
    expect(unreadAfter(2, [list], { kind: "readThrough", seq: 1 })).toBe(1)
    expect(unreadAfter(2, [list], { kind: "readThrough", seq: 3 })).toBe(0)
  })

  it.each([
    [{ kind: "unread", seq: 1, unread: false }, 2, 1],
    [{ kind: "done", seq: 1, done: true }, 2, 1],
    [{ kind: "unread", seq: 3, unread: false }, 2, 2],
    [{ kind: "unread", seq: 9, unread: false }, 2, 2],
    [{ kind: "unread", seq: 1, unread: false }, 100, 100],
    [{ kind: "unread", seq: 1, unread: true }, 2, 2],
  ] as const)("adjusts the unread count for %j", (change, count, after) => {
    expect(unreadAfter(count, [list], change)).toBe(after)
  })

  it("applies read, unread and done changes to the items", () => {
    const states = (change: Parameters<typeof applyInboxChange>[1]) =>
      applyInboxChange(list, change, 5).pages[0]?.items.map((item) => [
        item.unread,
        item.state,
      ])
    expect(states({ kind: "readThrough", seq: 2 })).toEqual([
      [false, "read"],
      [false, "read"],
      [true, "unread"],
    ])
    expect(states({ kind: "unread", seq: 3, unread: false })?.[2]).toEqual([
      false,
      "read",
    ])
    expect(states({ kind: "done", seq: 1, done: true })?.[0]).toEqual([
      false,
      "done",
    ])
    const done = pages([inboxItem({ seq: 1, state: "done" })], 0)
    expect(
      applyInboxChange(done, { kind: "done", seq: 1, done: false }, 0).pages[0]
        ?.items[0]?.state
    ).toBe("read")
    expect(
      applyInboxChange(done, { kind: "readThrough", seq: 1 }, 0).pages[0]
        ?.items[0]?.state
    ).toBe("done")
    expect(
      applyInboxChange(list, { kind: "unread", seq: 3, unread: true }, 9)
        .pages[0]?.unread_count
    ).toBe(9)
  })
})

describe("live toasts", () => {
  it.each([
    [5, null, { panelOpen: false, hidden: false }, { seen: 5, fresh: false }],
    [5, 3, { panelOpen: true, hidden: false }, { seen: 5, fresh: false }],
    [5, 3, { panelOpen: false, hidden: true }, { seen: 3, fresh: false }],
    [5, 3, { panelOpen: false, hidden: false }, { seen: 3, fresh: true }],
    [3, 3, { panelOpen: false, hidden: false }, { seen: 3, fresh: false }],
  ])("gates toasts for newest %i after %j", (newest, seen, context, gate) => {
    expect(gateLiveToasts(newest, seen, context)).toEqual(gate)
  })

  it("toasts new items needing the reader in order", () => {
    const items = [
      inboxItem({ seq: 6, reason: "reply" }),
      inboxItem({ seq: 4, reason: "mention" }),
      inboxItem({ seq: 5, reason: null }),
      inboxItem({ seq: 2, reason: "mention" }),
    ]
    const plan = planLiveToasts(items, 3, home)
    expect(plan.seen).toBe(6)
    expect(plan.items.map((item) => item.seq)).toEqual([4, 6])
    expect(plan.overflow).toBe(0)
  })

  it("sums up more than three new items in one toast", () => {
    const items = [5, 6, 7, 8].map((seq) =>
      inboxItem({ seq, reason: "mention" })
    )
    expect(planLiveToasts(items, 1, home)).toEqual({
      seen: 8,
      items: [],
      overflow: 4,
    })
  })
})

it.each([
  ["/chats/c1", 0],
  ["/chats/c1/t/t1", 0],
  ["/chats/c10", 1],
  ["/", 1],
])("on %s shows %i toasts about a run in the chat c1", (path, shown) => {
  const item = inboxItem({
    seq: 5,
    reason: "question",
    chat_id: "c1",
    target: { kind: "run", id: "r1" },
  })
  const plan = planLiveToasts([item], 4, { ...home, path })
  expect(plan.items).toHaveLength(shown)
  expect(plan.seen).toBe(5)
})

it.each([
  ["t1", 0],
  ["t2", 1],
])("with the thread %s open shows %i toasts about t1", (open, shown) => {
  const item = inboxItem({ seq: 5, reason: "reply", thread_id: "t1" })
  const screen = { path: "/o/o1", showsThread: (id: string) => id === open }
  expect(planLiveToasts([item], 4, screen).items).toHaveLength(shown)
})
