import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import { ada, problem, renderApp, type Routes } from "@/test/web-app"
import type { Chat } from "@/chat/chats-queries"
import type { Block, ObservationEnvelope } from "@/observations/queries"
import type { ObservebaseRequest } from "@/observebase/queries"

import type { CustomAgent } from "./queries"
import { useShownObservation } from "./shown-observation"

const agentId = "0a1b2c3d-0000-4000-8000-0000000000c1"
const chatId = "0a1b2c3d-0000-4000-8000-0000000000e7"
const observationId = "0a1b2c3d-0000-4000-8000-0000000000e1"
const folderId = "0a1b2c3d-0000-4000-8000-0000000000f0"
const runId = "0a1b2c3d-0000-4000-8000-0000000000d1"
const blockId = "0a1b2c3d-0000-4000-8000-0000000000f2"
const proposalPath = `/runs/${runId}/proposal`
const offer = "Propose to observation"
const answerText = "The deploy at 20:48 lowered the client timeout to 3 s."

const asker = {
  kind: "user" as const,
  id: ada.id,
  name: ada.name,
  origin: "web" as const,
  client: null,
  run_id: null,
  label: ada.name,
  acting_for: null,
  agent: null,
}

function proposedBlock(patch: Partially<Block> = {}): Block {
  return fixture(componentSchemas.ObservationBlock, {
    id: blockId,
    observation_id: observationId,
    kind: "run",
    state: "requested",
    width: "full",
    version: 1,
    body: { run_id: runId, cites: [] },
    snapshot_id: null,
    run_id: runId,
    created_by: asker,
    created_at: "2026-12-04T21:05:00Z",
    allowed_actions: ["keep", "discard"],
    ...patch,
  })
}

type World = {
  agent?: Partially<CustomAgent>
  chat?: Partially<Chat>
  run?: Partially<ObservebaseRequest>
  finding?: Partially<NonNullable<ObservebaseRequest["finding"]>> | null
  comment?: boolean
  blocks?: () => Block[]
  adminsOnly?: boolean
  routes?: Routes
}

function open(world: World = {}) {
  const finding =
    world.finding === null
      ? null
      : fixture(componentSchemas.Finding, {
          id: runId,
          agent_request_id: runId,
          observation_id: null,
          title: "The deploy broke card payments",
          markdown: answerText,
          restricted: false,
          evidence: [],
          ...world.finding,
        })
  const chat = fixture(componentSchemas.Chat, {
    id: chatId,
    title: "Why did payments fail?",
    visibility: "private",
    subject: { kind: "agent", id: agentId },
    read_only: false,
    queued_turn: null,
    ...world.chat,
  })
  return renderApp(`/agents/custom/${agentId}`, {
    routes: {
      [`GET /custom-agents/${agentId}`]: fixture(componentSchemas.CustomAgent, {
        id: agentId,
        name: "Checkout watcher",
        state: "active",
        observation_id: observationId,
        may_ask: true,
        chat_id: null,
        ...world.agent,
      }),
      "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
      "GET /folders": {
        folders: [
          fixture(componentSchemas.Folder, {
            id: folderId,
            title: "Payments",
            admins_only: world.adminsOnly ?? false,
          }),
        ],
      },
      "POST /chats": chat,
      [`GET /chats/${chatId}`]: { chat, turns: [] },
      [`GET /chats/${chatId}/messages`]: chatMessages(
        [
          chatMessage({
            id: runId,
            kind: "run",
            body: answerText,
            run: { id: runId, kind: "ask", state: "succeeded" },
          }),
        ],
        { chat_id: chatId }
      ),
      [`GET /runs/${runId}`]: {
        request: fixture(componentSchemas.AgentRequest, {
          id: runId,
          state: "succeeded",
          status: "succeeded",
          result_kind: "answer",
          trigger: "user",
          chat_id: chatId,
          read_only: false,
          redacted: false,
          requested_by: { kind: "user", id: ada.id, name: ada.name },
          scope: { custom_agent: { id: agentId, name: "Checkout watcher" } },
          finding,
          ...world.run,
        }),
      },
      [`GET /runs/${runId}/answer`]: { finding },
      [`GET /observations/${observationId}`]: (): ObservationEnvelope =>
        fixture(componentSchemas.ObservationEnvelope, {
          observation: {
            id: observationId,
            folder_id: folderId,
            summary: null,
            findings: [],
            blocks: world.blocks?.() ?? [],
          },
          permissions: {
            comment: world.comment ?? true,
            edit: false,
            manage: false,
            create: false,
          },
        }),
      ...world.routes,
    },
  })
}

afterEach(() => {
  localStorage.clear()
  useShownObservation.setState(useShownObservation.getInitialState())
})

describe("Proposing an answer for the agent's observation", () => {
  it("shows what is shared, proposes it and leads to the observation", async () => {
    let proposed = false
    const { user, calls } = open({
      blocks: () => (proposed ? [proposedBlock()] : []),
      routes: {
        [`POST ${proposalPath}`]: () => {
          proposed = true
          return {
            observation_id: observationId,
            block_id: blockId,
            state: "requested",
            replayed: false,
          }
        },
      },
    })
    await user.click(await screen.findByRole("button", { name: offer }))
    const form = await screen.findByRole("dialog", { name: offer })
    expect(form).toHaveTextContent(
      "Checkout watcher will read this in later runs, once someone who can edit its observation keeps it."
    )
    const shared = within(form).getByRole("group", { name: "Finding" })
    expect(shared).toHaveTextContent("The deploy broke card payments")
    expect(shared).toHaveTextContent(answerText)
    expect(within(form).queryByRole("textbox")).toBeNull()
    expect(form).toHaveTextContent(
      "Your question and the rest of your chat stay private."
    )
    await user.click(within(form).getByRole("button", { name: "Propose" }))

    const link = await screen.findByRole("link", {
      name: "Proposed to observation",
    })
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(link).toHaveFocus()
    expect(calls("POST", proposalPath)).toHaveLength(1)
    expect(calls("POST", proposalPath)[0]?.body).toBeUndefined()
    expect(screen.queryByRole("button", { name: offer })).toBeNull()

    await user.click(link)
    const panel = await screen.findByRole("complementary", {
      name: "Checkout watcher",
    })
    expect(
      await within(panel).findByText("proposes from their chat")
    ).toBeVisible()
    expect(within(panel).getByText("Ada Lovelace")).toBeVisible()
  })

  it("shares nothing when the person cancels", async () => {
    const { user, calls } = open()
    await user.click(await screen.findByRole("button", { name: offer }))
    await user.click(await screen.findByRole("button", { name: "Cancel" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(calls("POST", proposalPath)).toHaveLength(0)
    expect(screen.getByRole("button", { name: offer })).toHaveFocus()
  })

  it("says after a reload that the answer was proposed", async () => {
    open({ blocks: () => [proposedBlock()] })
    expect(
      await screen.findByRole("link", { name: "Proposed to observation" })
    ).toBeVisible()
    expect(screen.queryByRole("button", { name: offer })).toBeNull()
  })

  it("says that a kept answer is in the observation", async () => {
    open({ blocks: () => [proposedBlock({ state: "live" })] })
    expect(
      await screen.findByRole("link", { name: "Kept in observation" })
    ).toBeVisible()
  })

  it("offers an Admin-only answer to an Admins-only folder", async () => {
    open({ finding: { restricted: true }, adminsOnly: true })
    expect(await screen.findByRole("button", { name: offer })).toBeVisible()
  })

  it.each<[string, World]>([
    ["a person who can only view the observation", { comment: false }],
    ["a run without an answer", { finding: null }],
    [
      "someone else's answer",
      { run: { requested_by: { kind: "user", id: "u9", name: "Mei" } } },
    ],
    ["a run outside the person's chat", { run: { chat_id: null } }],
    ["a shared chat", { chat: { visibility: "shared" } }],
    ["Home's own agent", { run: { scope: null } }],
    ["an agent without an observation", { agent: { observation_id: null } }],
    [
      "an Admin-only answer and an open folder",
      { finding: { restricted: true } },
    ],
    [
      "an answer that the agent wrote into its observation",
      { finding: { observation_id: observationId } },
    ],
  ])("offers nothing for %s", async (_, world) => {
    const { queryClient } = open(world)
    await screen.findByRole("button", { name: "Copy text" })
    await import("./propose-answer")
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    expect(screen.queryByRole("button", { name: offer })).toBeNull()
  })

  it.each([
    [409, "no_answer", "This run has no answer to propose."],
    [
      409,
      "observation_full",
      "The agent's observation is full. Someone who can edit it has to remove a block first.",
    ],
    [
      409,
      "restricted_answer",
      "This answer comes from data only Admins can read, so it can only go to an observation in a folder only Admins can read.",
    ],
    [
      403,
      "forbidden_role",
      "You need Comment access to the agent's observation to propose an answer.",
    ],
    [
      404,
      "not_found",
      "The agent's observation or this answer is no longer available to you.",
    ],
  ])("explains a refusal with %i %s", async (status, code, text) => {
    const { user } = open({
      routes: { [`POST ${proposalPath}`]: () => problem(status, code) },
    })
    await user.click(await screen.findByRole("button", { name: offer }))
    await user.click(await screen.findByRole("button", { name: "Propose" }))
    expect(await screen.findByRole("alert")).toHaveTextContent(text)
    expect(screen.getByRole("dialog", { name: offer })).toBeVisible()
  })
})
