import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import {
  created,
  editor,
  fakeApi,
  problem,
  renderSignedIn,
} from "@/test/signed-in"

import { Composer, type ComposerSize } from "./composer"
import { ungated, type Place } from "./delivery"
import { useComposer } from "./use-composer"

vi.mock("@/lib/scoped-storage", () => ({
  scopedKey: (base: string) => `${base}:u1`,
}))

afterEach(() => localStorage.clear())

const agentOn = fixture(componentSchemas.AgentInfo, {
  available: true,
  model: "m1",
  models: ["m1"],
  effort: "high",
})

const catalogue = fixture(componentSchemas.ModelCatalogue, {
  default_model: "anthropic/m1",
  models: [
    fixture(componentSchemas.ModelEntry, {
      id: "anthropic/m1",
      provider: "anthropic",
      model: "m1",
      label: "M1",
      efforts: ["low", "high"],
      default_effort: "high",
      priced: true,
    }),
  ],
})

function item(
  id: string,
  kind: "builtin" | "mcp" | "service_account" | "a2a",
  name: string
) {
  return fixture(componentSchemas.AgentListItem, { id, kind, name })
}

const choices = fixture(componentSchemas.AgentsOverview, {
  default_agent_id: "o1",
  agents: [
    item("o1", "builtin", "Observer"),
    item("c1", "mcp", "Claude Code"),
    item("b1", "service_account", "deploy-bot"),
    item("a1", "a2a", "Incident bot"),
  ],
})

const builtinOff = fixture(componentSchemas.Me, {
  ...editor,
  builtin_agent: false,
  studio: false,
  mcp_server: true,
})

function posted(
  delivery: "run" | "waits_for_agent" | "no_run",
  agentName: string
) {
  return fixture(componentSchemas.ChatPosted, {
    chat_id: "c9",
    message_id: "m1",
    delivery,
    run:
      delivery === "waits_for_agent"
        ? { id: "r7", status: "queued", assigned_kind: "mcp" }
        : null,
    agent: { kind: "mcp", id: "c1", name: agentName },
  })
}

function Harness({
  place,
  size = "full",
}: {
  place: Place
  size?: ComposerSize
}) {
  const model = useComposer({
    subject: null,
    place,
    gate: ungated,
    onSent: () => undefined,
  })
  return (
    <Composer
      model={model}
      size={size}
      placeholder="Ask something"
      label="Message"
    />
  )
}

const newChat: Place = { kind: "chat", chatId: null }
const thisChat: Place = { kind: "chat", chatId: "c9" }

function routes(extra: Record<string, unknown> = {}) {
  return {
    "GET /agent": agentOn,
    "GET /models": catalogue,
    "GET /agents": choices,
    ...extra,
  }
}

function field() {
  return screen.getByRole("textbox", { name: "Message" })
}

describe("the responder picker", () => {
  it("lists the agents in groups with the default marked", async () => {
    fakeApi(routes())
    const { user } = await renderSignedIn(<Harness place={newChat} />)
    await user.click(
      await screen.findByRole("button", { name: "Who answers: Observer" })
    )
    const menu = await screen.findByRole("menu", {
      name: "Who answers this chat",
    })
    for (const label of [
      "Built in",
      "Your connected agents",
      "Service accounts that take runs",
      "A2A agents",
    ]) {
      expect(within(menu).getByText(label)).toBeVisible()
    }
    expect(
      within(menu).getByRole("menuitemradio", { name: /Observer/ })
    ).toHaveAttribute("aria-checked", "true")
    expect(within(menu).getByText("Default")).toBeVisible()
    expect(
      within(menu).getByRole("menuitemradio", { name: /Claude Code/ })
    ).toHaveAttribute("aria-checked", "false")
  })

  it("asks the agent for the subject and purpose", async () => {
    const api = fakeApi(routes())
    await renderSignedIn(<Harness place={newChat} />)
    await screen.findByRole("button", { name: "Who answers: Observer" })
    const [listed] = api.sent("GET", "/agents")
    expect(listed?.search.get("purpose")).toBe("private_responder")
    expect(listed?.search.get("subject")).toBe("home")
  })

  it("reaches the choices from the keyboard", async () => {
    fakeApi(routes())
    const { user } = await renderSignedIn(<Harness place={newChat} />)
    const trigger = await screen.findByRole("button", {
      name: "Who answers: Observer",
    })
    trigger.focus()
    await user.keyboard("{Enter}")
    expect(await screen.findByRole("menu")).toBeVisible()
    await user.keyboard("{ArrowDown}{Enter}")
    expect(
      await screen.findByRole("button", { name: "Who answers: Claude Code" })
    ).toBeVisible()
  })

  it("sends a pick on a new chat with no model and names the agent in the field", async () => {
    const api = fakeApi(
      routes({
        "POST /runs": {
          request: fixture(componentSchemas.AgentRequest, {
            id: "r9",
            status: "queued",
          }),
          delivery: "waits_for_agent",
          agent: { kind: "mcp", id: "c1", name: "Claude Code" },
        },
      })
    )
    const { user } = await renderSignedIn(<Harness place={newChat} />)
    await user.click(
      await screen.findByRole("button", { name: "Who answers: Observer" })
    )
    await user.click(
      await screen.findByRole("menuitemradio", { name: /Claude Code/ })
    )
    expect(
      await screen.findByPlaceholderText("Message Claude Code")
    ).toBeVisible()
    expect(screen.queryByRole("button", { name: /^Model:/ })).toBeNull()
    await user.type(field(), "Run the checklist{Enter}")
    await waitFor(() => expect(api.sent("POST", "/runs")).toHaveLength(1))
    const body = api.sent("POST", "/runs")[0]?.body
    expect(body).toMatchObject({ agent: { kind: "mcp", id: "c1" } })
    expect(body).not.toHaveProperty("model")
    expect(
      await screen.findByText("Waiting for Claude Code to pick this up.")
    ).toBeVisible()
  })

  it("keeps the box of a chat an outside agent answers when no model is connected", async () => {
    fakeApi(
      routes({
        "GET /agent": fixture(componentSchemas.AgentInfo, { available: false }),
        "GET /chats/c9/responder": fixture(componentSchemas.ChatResponder, {
          chat_id: "c9",
          responder: { kind: "mcp", id: "c1", name: "Claude Code" },
        }),
      })
    )
    await renderSignedIn(
      <Harness size="line" place={{ kind: "chat", chatId: "c9" }} />
    )
    expect(await screen.findByPlaceholderText(/Claude Code/)).toBeVisible()
  })

  it("shows the model picker for Observer", async () => {
    fakeApi(routes())
    await renderSignedIn(<Harness place={newChat} />)
    expect(
      await screen.findByRole("button", { name: "Model: M1, effort High" })
    ).toBeVisible()
  })

  it("sets the chat's responder when picked in a chat", async () => {
    const api = fakeApi(
      routes({
        "GET /chats/c9/responder": fixture(componentSchemas.ChatResponder, {
          chat_id: "c9",
          responder: null,
        }),
        "PUT /chats/c9/responder": fixture(componentSchemas.ChatResponder, {
          chat_id: "c9",
          responder: { kind: "service_account", id: "b1", name: "deploy-bot" },
        }),
      })
    )
    const { user } = await renderSignedIn(<Harness place={thisChat} />)
    await user.click(
      await screen.findByRole("button", { name: "Who answers: Observer" })
    )
    await user.click(
      await screen.findByRole("menuitemradio", { name: /deploy-bot/ })
    )
    await waitFor(() =>
      expect(api.sent("PUT", "/chats/c9/responder")[0]?.body).toEqual({
        responder: { kind: "service_account", id: "b1" },
      })
    )
    expect(
      await screen.findByRole("button", { name: "Who answers: deploy-bot" })
    ).toBeVisible()
  })

  it("reads the chat's responder", async () => {
    fakeApi(
      routes({
        "GET /chats/c9/responder": fixture(componentSchemas.ChatResponder, {
          chat_id: "c9",
          responder: { kind: "mcp", id: "c1", name: "Claude Code" },
        }),
      })
    )
    await renderSignedIn(<Harness place={thisChat} />)
    expect(
      await screen.findByRole("button", { name: "Who answers: Claude Code" })
    ).toBeVisible()
  })
})

describe("the responder of a chat", () => {
  it("waits for the stored responder before it names one or sends", async () => {
    let answer: (value: unknown) => void = () => undefined
    const stored = new Promise((resolve) => {
      answer = resolve
    })
    fakeApi(routes({ "GET /chats/c9/responder": () => stored }))
    const { user } = await renderSignedIn(<Harness place={thisChat} />)
    await user.type(field(), "hi")
    expect(screen.getByRole("button", { name: "Send" })).toHaveAttribute(
      "aria-disabled",
      "true"
    )
    expect(screen.queryByRole("button", { name: /^Who answers/ })).toBeNull()
    expect(screen.queryByText("Observer")).toBeNull()
    answer(
      fixture(componentSchemas.ChatResponder, {
        chat_id: "c9",
        responder: { kind: "mcp", id: "c1", name: "Claude Code" },
      })
    )
    expect(
      await screen.findByRole("button", { name: "Who answers: Claude Code" })
    ).toBeVisible()
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Send" })).not.toHaveAttribute(
        "aria-disabled",
        "true"
      )
    )
  })

  it("says it could not load who answers and sends nothing until a retry works", async () => {
    let healthy = false
    const api = fakeApi(
      routes({
        "GET /chats/c9/responder": () =>
          healthy
            ? fixture(componentSchemas.ChatResponder, {
                chat_id: "c9",
                responder: { kind: "mcp", id: "c1", name: "Claude Code" },
              })
            : problem(500, "internal"),
        "POST /chats/c9/messages": posted("waits_for_agent", "Claude Code"),
      })
    )
    const { user } = await renderSignedIn(<Harness place={thisChat} />)
    expect(await screen.findByText("Could not load who answers")).toBeVisible()
    expect(screen.queryByText("Observer")).toBeNull()
    await user.type(field(), "go{Enter}")
    expect(api.sent("POST", "/chats/c9/messages")).toHaveLength(0)
    healthy = true
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(
      await screen.findByRole("button", { name: "Who answers: Claude Code" })
    ).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Send" }))
    await waitFor(() =>
      expect(api.sent("POST", "/chats/c9/messages")).toHaveLength(1)
    )
  })

  it("shows a read-only chat's responder without a menu", async () => {
    fakeApi(
      routes({
        "GET /chats/c9/responder": fixture(componentSchemas.ChatResponder, {
          chat_id: "c9",
          read_only: true,
          responder: { kind: "mcp", id: "c1", name: "Claude Code" },
        }),
      })
    )
    await renderSignedIn(<Harness place={thisChat} />)
    expect(await screen.findByText("Claude Code")).toBeVisible()
    expect(screen.queryByRole("button", { name: /^Who answers/ })).toBeNull()
  })

  it("lists the custom agents the server offers", async () => {
    fakeApi(
      routes({
        "GET /agents": fixture(componentSchemas.AgentsOverview, {
          default_agent_id: "o1",
          agents: [
            item("o1", "builtin", "Observer"),
            fixture(componentSchemas.AgentListItem, {
              id: "s1",
              kind: "custom",
              name: "Checkout watcher",
            }),
          ],
        }),
      })
    )
    const { user } = await renderSignedIn(<Harness place={newChat} />)
    await user.click(
      await screen.findByRole("button", { name: "Who answers: Observer" })
    )
    expect(await screen.findByText("Custom agents")).toBeVisible()
    expect(
      screen.getByRole("menuitemradio", { name: /Checkout watcher/ })
    ).toBeVisible()
  })

  it("sends a new chat's pick once and clears it", async () => {
    const api = fakeApi(
      routes({
        "POST /runs": {
          request: fixture(componentSchemas.AgentRequest, {
            id: "r9",
            status: "queued",
          }),
          delivery: "run",
          agent: null,
        },
      })
    )
    const { user } = await renderSignedIn(<Harness place={newChat} />)
    await user.click(
      await screen.findByRole("button", { name: "Who answers: Observer" })
    )
    await user.click(
      await screen.findByRole("menuitemradio", { name: /Claude Code/ })
    )
    await user.type(field(), "first{Enter}")
    await waitFor(() => expect(api.sent("POST", "/runs")).toHaveLength(1))
    await screen.findByRole("button", { name: "Who answers: Observer" })
    await user.type(field(), "second{Enter}")
    await waitFor(() => expect(api.sent("POST", "/runs")).toHaveLength(2))
    expect(api.sent("POST", "/runs")[0]?.body).toHaveProperty("agent")
    expect(api.sent("POST", "/runs")[1]?.body).not.toHaveProperty("agent")
  })

  it("says in a few words why an agent was refused", async () => {
    fakeApi({
      "GET /agent": agentOn,
      "GET /models": catalogue,
      "GET /agents": choices,
      "GET /chats/c9/responder": fixture(componentSchemas.ChatResponder, {
        chat_id: "c9",
        responder: { kind: "mcp", id: "c1", name: "Claude Code" },
      }),
      "POST /chats/c9/messages": problem(422, "responder_not_allowed"),
    })
    const { user } = await renderSignedIn(<Harness place={thisChat} />)
    await screen.findByPlaceholderText("Message Claude Code")
    await user.type(field(), "go{Enter}")
    expect(
      await screen.findByText("You cannot choose that agent here.")
    ).toBeVisible()
  })
})

describe("where the message lands", () => {
  it.each([
    ["a new chat", newChat],
    ["a chat", thisChat],
  ])(
    "leaves where it lands and who reads it unsaid in %s",
    async (_, place) => {
      fakeApi(routes())
      await renderSignedIn(<Harness place={place} />)
      expect(
        await screen.findByRole("button", { name: "Who answers: Observer" })
      ).toBeVisible()
      expect(screen.queryByText(/^In (a new|this) chat$/)).toBeNull()
      expect(screen.queryByText("Only you")).toBeNull()
    }
  )

  it.each([
    ["with a default agent", {}, "Who answers: Observer"],
    [
      "with no default agent",
      {
        "GET /me": builtinOff,
        "GET /agents": fixture(componentSchemas.AgentsOverview, {
          default_agent_id: null,
          agents: [item("c1", "mcp", "Claude Code")],
        }),
      },
      "Choose who answers",
    ],
  ])(
    "closes on a choice and types into the message box, %s",
    async (_, overrides, name) => {
      fakeApi(routes(overrides))
      const { user } = await renderSignedIn(<Harness place={newChat} />)
      await user.click(await screen.findByRole("button", { name }))
      await user.click(
        await screen.findByRole("menuitemradio", { name: /Claude Code/ })
      )
      await waitFor(() => expect(screen.queryByRole("menu")).toBeNull())
      await waitFor(() => expect(field()).toHaveFocus())
      await user.keyboard("hello")
      expect(field()).toHaveValue("hello")
    }
  )

  it("returns to the picker when the menu closes without a choice", async () => {
    fakeApi(routes())
    const { user } = await renderSignedIn(<Harness place={newChat} />)
    const picker = await screen.findByRole("button", {
      name: "Who answers: Observer",
    })
    await user.click(picker)
    await screen.findByRole("menu")
    await user.keyboard("{Escape}")
    await waitFor(() => expect(picker).toHaveFocus())
  })

  it("shows the same picker in a one-line composer's row", async () => {
    fakeApi(routes())
    const { user } = await renderSignedIn(
      <Harness place={thisChat} size="line" />
    )
    const chip = await screen.findByRole("button", {
      name: "Who answers: Observer",
    })
    await user.click(chip)
    expect(
      await screen.findByRole("menuitemradio", { name: /Claude Code/ })
    ).toBeVisible()
  })
})

describe("what became of a message", () => {
  const waiting = routes({
    "GET /chats/c9/responder": fixture(componentSchemas.ChatResponder, {
      chat_id: "c9",
      responder: { kind: "mcp", id: "c1", name: "Claude Code" },
    }),
  })

  it("waits for the agent to pick it up and cancels the run", async () => {
    const api = fakeApi({
      ...waiting,
      "POST /chats/c9/messages": posted("waits_for_agent", "Claude Code"),
      "POST /runs/r7/cancel": {
        request: fixture(componentSchemas.AgentRequest, {
          id: "r7",
          status: "failed",
        }),
      },
    })
    const { user } = await renderSignedIn(<Harness place={thisChat} />)
    await screen.findByPlaceholderText("Message Claude Code")
    await user.type(field(), "Run the checklist{Enter}")
    expect(
      await screen.findByText("Waiting for Claude Code to pick this up.")
    ).toBeVisible()
    expect(api.sent("POST", "/chats/c9/messages")[0]?.body).toMatchObject({
      body: "Run the checklist",
      kind: "auto",
    })
    expect(api.sent("POST", "/runs")).toHaveLength(0)
    await user.click(screen.getByRole("button", { name: "Cancel" }))
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r7/cancel")).toHaveLength(1)
    )
    await waitFor(() =>
      expect(
        screen.queryByText("Waiting for Claude Code to pick this up.")
      ).toBeNull()
    )
  })

  it("says a message was saved without a run", async () => {
    fakeApi({
      "GET /me": builtinOff,
      "GET /agents": fixture(componentSchemas.AgentsOverview, {
        default_agent_id: null,
        agents: [],
      }),
      "POST /chats/c9/messages": posted("no_run", "Observer"),
    })
    const { user } = await renderSignedIn(<Harness place={thisChat} />)
    const connect = await screen.findByRole("link", {
      name: "Connect an agent",
    })
    expect(connect).toHaveAttribute("href", "/agents?connect=1")
    expect(screen.queryByRole("button", { name: /^Model:/ })).toBeNull()
    await user.type(field(), "How fast is checkout?{Enter}")
    expect(await screen.findByText("Saved without a run")).toBeVisible()
  })

  it("opens a chat and stores the first message when no agent can answer", async () => {
    const api = fakeApi({
      "GET /me": builtinOff,
      "GET /agents": fixture(componentSchemas.AgentsOverview, {
        default_agent_id: null,
        agents: [],
      }),
      "POST /chats": created(fixture(componentSchemas.Chat, { id: "c10" })),
      "POST /chats/c10/messages": posted("no_run", "Observer"),
    })
    const { user } = await renderSignedIn(<Harness place={newChat} />)
    await screen.findByRole("link", { name: "Connect an agent" })
    await user.type(field(), "How fast is checkout?{Enter}")
    expect(await screen.findByText("Saved without a run")).toBeVisible()
    expect(api.sent("POST", "/chats")[0]?.body).toEqual({
      subject: { kind: "home" },
    })
    expect(api.sent("POST", "/chats/c10/messages")[0]?.body).toMatchObject({
      body: "How fast is checkout?",
      kind: "auto",
    })
    expect(api.sent("POST", "/runs")).toHaveLength(0)
  })

  it("lets a user with a connected agent choose it while the built-in agent is off", async () => {
    fakeApi({
      "GET /me": builtinOff,
      "GET /agents": fixture(componentSchemas.AgentsOverview, {
        default_agent_id: null,
        agents: [item("c1", "mcp", "Claude Code")],
      }),
    })
    await renderSignedIn(<Harness place={newChat} />)
    expect(
      await screen.findByRole("button", { name: "Choose who answers" })
    ).toBeVisible()
    expect(field()).toBeEnabled()
  })
})
