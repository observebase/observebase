import { onlineManager } from "@tanstack/react-query"
import { act, screen, waitFor, within } from "@testing-library/react"
import { useState } from "react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { Toaster } from "@/components/ui/sonner"
import { agentInfoQuery } from "@/observebase/queries"
import { fixture } from "@/test/api-fixtures"
import { pageOf } from "@/test/paged"
import { havePreferences, preferencesRoute } from "@/test/preferences"
import { testQueryClient } from "@/test/render"
import {
  editor,
  failing,
  fakeApi,
  problem,
  renderSignedIn,
} from "@/test/signed-in"

import type { ContextChip } from "@/chat/context-chips"

import { Composer, holdingText, type ComposerSize } from "./composer"
import {
  layoutEditingText,
  threadPlace,
  ungated,
  type GateInput,
  type Place,
} from "./delivery"
import type { Subject } from "./send-plan"
import type { Thing } from "./tokens"
import {
  agentFailedText,
  oneAgentText,
  supersededText,
  useComposer,
  type ComposerInput,
} from "./use-composer"
import type { SentResult } from "./use-deliver"

vi.mock("@/lib/scoped-storage", () => ({
  scopedKey: (base: string) => `${base}:u1`,
}))

afterEach(() => {
  localStorage.clear()
  havePreferences()
  vi.useRealTimers()
  vi.restoreAllMocks()
})

function phoneScreen() {
  const real = window.matchMedia.bind(window)
  vi.spyOn(window, "matchMedia").mockImplementation((query) =>
    Object.defineProperty(real(query), "matches", {
      value: query.includes("max-width: 899px"),
    })
  )
}

const dashboard: Subject = { kind: "dashboard", id: "d1" }
const agentOn = fixture(componentSchemas.AgentInfo, {
  available: true,
  model: "m1",
  models: ["m1", "m2"],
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
      efforts: ["low", "medium", "high"],
      default_effort: "high",
      priced: true,
    }),
    fixture(componentSchemas.ModelEntry, {
      id: "anthropic/m2",
      provider: "anthropic",
      model: "m2",
      label: "M2",
      efforts: ["low", "high"],
      default_effort: "low",
      priced: false,
    }),
  ],
})

function observed(id = "r9") {
  return {
    request: fixture(componentSchemas.AgentRequest, { id, status: "queued" }),
  }
}

function threadSent(
  patch: { to?: "agent" | "everyone"; replayed?: boolean; run?: boolean } = {}
) {
  return fixture(componentSchemas.ThreadSent, {
    thread: fixture(componentSchemas.Thread, { id: "t1" }),
    message: fixture(componentSchemas.Message, {
      id: "m1",
      thread_id: "t1",
      run:
        patch.run === true
          ? { id: "r5", status: "queued", assigned_kind: "mcp" }
          : null,
      run_refusal: null,
    }),
    to: patch.to ?? "everyone",
    replayed: patch.replayed ?? false,
  })
}

type HarnessProps = {
  place: Place
  subject?: Subject | null
  gate?: GateInput
  onSent?: (sent: SentResult) => void | Promise<void>
  size?: ComposerSize
  disabledReason?: string
  input?: Partial<ComposerInput>
  queues?: boolean
  picker?: boolean
  contextChips?: ContextChip[]
  hint?: string
  things?: Thing[]
}

function Harness({
  place,
  subject = null,
  gate = ungated,
  onSent = () => undefined,
  size = "full",
  disabledReason,
  input = {},
  queues,
  picker = false,
  contextChips = [],
  hint,
  things = [],
}: HarnessProps) {
  const model = useComposer({
    subject,
    place,
    gate,
    onSent,
    contextChips,
    ...input,
  })
  return (
    <Composer
      model={model}
      size={size}
      placeholder="Ask something"
      label="Message"
      promptPicker={picker}
      autoFocus={picker}
      contextChips={contextChips}
      things={things}
      {...(disabledReason === undefined ? {} : { disabledReason })}
      {...(hint === undefined ? {} : { hint })}
      {...(queues === undefined ? {} : { queues })}
    />
  )
}

function field() {
  return screen.getByRole("textbox", { name: "Message" })
}

describe("the full composer", () => {
  it("sends a chat turn on Enter and recalls it from history", async () => {
    const api = fakeApi({
      "GET /agent": agentOn,
      "GET /models": catalogue,
      "POST /runs": observed(),
    })
    const onSent = vi.fn()
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} onSent={onSent} />
    )
    await screen.findByRole("button", { name: "Model: M1, effort High" })
    await user.type(field(), "How fast is checkout?{Enter}")

    await waitFor(() => expect(onSent).toHaveBeenCalledOnce())
    expect(onSent.mock.calls[0]?.[0]).toMatchObject({
      via: "chat",
      request: { id: "r9" },
    })
    expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
      prompt: "How fast is checkout?",
      kind: "auto",
    })
    expect(field()).toHaveValue("")
    expect(screen.getByText("Sent to the agent")).toBeInTheDocument()

    await user.click(field())
    await user.keyboard("{ArrowUp}")
    expect(field()).toHaveValue("How fast is checkout?")
    await user.keyboard("{ArrowDown}")
    expect(field()).toHaveValue("")
  })

  it("sends the chosen model and effort", async () => {
    const api = fakeApi({
      "PATCH /me/preferences": preferencesRoute(),
      "GET /agent": agentOn,
      "GET /models": catalogue,
      "POST /runs": observed(),
    })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await user.click(
      await screen.findByRole("button", { name: "Model: M1, effort High" })
    )
    await user.click(await screen.findByRole("menuitemradio", { name: /M2/ }))
    const effort = screen.getByRole("slider", { name: "Effort" })
    expect(effort).toHaveAttribute("aria-valuetext", "High")
    expect(screen.queryByRole("menuitemradio", { name: "Low" })).toBeNull()
    effort.focus()
    await user.keyboard("{Home}")
    expect(effort).toHaveAttribute("aria-valuetext", "Default · Low")
    await user.keyboard("{Escape}")
    await user.type(field(), "hi{Enter}")
    await waitFor(() =>
      expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
        model: "anthropic/m2",
        effort: "low",
      })
    )
    expect(
      await screen.findByRole("button", { name: "Model: M2, effort Low" })
    ).toHaveTextContent("M2 · Low")
  })

  it("sends neither model nor effort until one is picked", async () => {
    const api = fakeApi({
      "GET /agent": agentOn,
      "GET /models": catalogue,
      "POST /runs": observed(),
    })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await screen.findByRole("button", { name: "Model: M1, effort High" })
    await user.type(field(), "hi{Enter}")
    await waitFor(() => expect(api.sent("POST", "/runs")).toHaveLength(1))
    const body = api.sent("POST", "/runs")[0]?.body
    expect(body).not.toHaveProperty("model")
    expect(body).not.toHaveProperty("effort")
  })

  it("asks the default model when the stored one is no longer offered", async () => {
    havePreferences({
      time_zone: "Asia/Tokyo",
      model: { model: "anthropic/gone", effort: "low" },
    })
    const api = fakeApi({
      "GET /agent": agentOn,
      "GET /models": catalogue,
      "POST /runs": observed(),
    })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await screen.findByRole("button", { name: "Model: M1, effort High" })
    await user.type(field(), "hi{Enter}")
    await waitFor(() => expect(api.sent("POST", "/runs")).toHaveLength(1))
    const body = api.sent("POST", "/runs")[0]?.body
    expect(body).toMatchObject({ time_zone: "Asia/Tokyo" })
    expect(body).not.toHaveProperty("model")
    expect(body).not.toHaveProperty("effort")
  })

  it("opens the menu and reaches the effort slider from the keyboard", async () => {
    fakeApi({
      "GET /agent": agentOn,
      "GET /models": catalogue,
      "PATCH /me/preferences": preferencesRoute(),
    })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    const trigger = await screen.findByRole("button", {
      name: "Model: M1, effort High",
    })
    trigger.focus()
    await user.keyboard("{Enter}")
    expect(await screen.findByText("Anthropic")).toBeVisible()
    expect(screen.getByText("No price")).toBeVisible()
    await user.keyboard("{Tab}")
    const effort = await screen.findByRole("slider", { name: "Effort" })
    await waitFor(() => expect(effort).toHaveFocus())
    await user.keyboard("{Home}")
    expect(effort).toHaveAttribute("aria-valuetext", "Low")
  })

  it("sends the stored pick while the model list has not loaded", async () => {
    havePreferences({ model: { model: "anthropic/m2", effort: "low" } })
    const api = fakeApi({
      "GET /agent": agentOn,
      "GET /models": problem(500, "internal"),
      "POST /runs": observed(),
    })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await user.type(field(), "hi{Enter}")
    await waitFor(() =>
      expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
        model: "anthropic/m2",
        effort: "low",
      })
    )
  })

  it("offers a Default effort that sends none when the model has no default", async () => {
    const quiet = {
      ...catalogue,
      models: catalogue.models.map((model) => ({
        ...model,
        default_effort: null,
      })),
    }
    const api = fakeApi({
      "GET /agent": agentOn,
      "GET /models": quiet,
      "PATCH /me/preferences": preferencesRoute(),
      "POST /runs": observed(),
    })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    const trigger = await screen.findByRole("button", { name: "Model: M1" })
    await user.click(trigger)
    const effort = await screen.findByRole("slider", { name: "Effort" })
    expect(effort).toHaveAttribute("aria-valuetext", "Default")
    effort.focus()
    await user.keyboard("{End}")
    expect(effort).toHaveAttribute("aria-valuetext", "High")
    await user.click(screen.getByRole("button", { name: "Use default" }))
    expect(effort).toHaveAttribute("aria-valuetext", "Default")
    await user.keyboard("{Escape}")
    await user.type(field(), "hi{Enter}")
    await waitFor(() => expect(api.sent("POST", "/runs")).toHaveLength(1))
    const body = api.sent("POST", "/runs")[0]?.body
    expect(body).toMatchObject({ model: "anthropic/m1" })
    expect(body).not.toHaveProperty("effort")
  })

  it("hides the picker for one model that takes no effort", async () => {
    fakeApi({
      "GET /agent": agentOn,
      "GET /models": {
        ...catalogue,
        models: [
          fixture(componentSchemas.ModelEntry, {
            id: "anthropic/m1",
            provider: "anthropic",
            model: "m1",
            label: "M1",
            efforts: [],
            default_effort: null,
            priced: true,
          }),
        ],
      },
    })
    await renderSignedIn(<Harness place={{ kind: "chat", chatId: null }} />)
    await screen.findByRole("textbox", { name: "Message" })
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: /^Model/ })).toBeNull()
    )
  })

  it("asks for text before sending and limits its length", async () => {
    fakeApi({ "GET /agent": agentOn })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} subject={dashboard} />
    )
    await user.click(screen.getByRole("button", { name: "Send" }))
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Describe the change you want first."
    )
    expect(field()).toHaveAttribute("aria-invalid", "true")

    await act(async () => {
      field().focus()
      await user.paste("x".repeat(4_001))
    })
    await user.keyboard("{Enter}")
    expect(await screen.findByRole("alert")).toHaveTextContent(/Use at most/)
  })

  it("starts an investigation from a typed slash command", async () => {
    const api = fakeApi({ "GET /agent": agentOn, "POST /runs": observed() })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} subject={dashboard} />
    )
    await user.type(field(), "/inv")
    expect(screen.getByText("/investigate")).toBeVisible()
    await user.type(field(), "estigate checkout errors")
    expect(
      screen.getByRole("button", { name: "Remove Investigate" })
    ).toBeVisible()
    expect(field()).toHaveValue("checkout errors")
    await user.keyboard("{Enter}")
    await waitFor(() =>
      expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
        kind: "investigate",
        prompt: "checkout errors",
        dashboard_id: "d1",
      })
    )
  })

  it("leaves the kind of a message about a dashboard to the agent", async () => {
    const api = fakeApi({ "GET /agent": agentOn, "POST /runs": observed() })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} subject={dashboard} />
    )
    expect(screen.queryByRole("combobox")).toBeNull()
    await user.type(field(), "add a p99 panel{Enter}")
    await waitFor(() =>
      expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
        kind: "auto",
        prompt: "add a p99 panel",
        dashboard_id: "d1",
      })
    )
  })

  it("explains that no model is connected", async () => {
    fakeApi({ "GET /agent": { ...agentOn, available: false } })
    await renderSignedIn(<Harness place={{ kind: "chat", chatId: null }} />)
    expect(await screen.findByText(/model/i)).toBeInTheDocument()
    expect(screen.queryByRole("textbox", { name: "Message" })).toBeNull()
  })

  it("holds a message until the agent answers, and can stop holding", async () => {
    let ready: (value: unknown) => void = () => undefined
    const api = fakeApi({
      "GET /agent": () =>
        new Promise((resolve) => {
          ready = resolve
        }),
      "POST /runs": observed(),
    })
    const onSent = vi.fn()
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} onSent={onSent} />
    )
    await user.type(field(), "hi{Enter}")
    expect(await screen.findByText(holdingText)).toBeVisible()
    await user.keyboard("{Escape}")
    expect(screen.queryByText(holdingText)).toBeNull()

    await user.keyboard("{Enter}")
    expect(await screen.findByText(holdingText)).toBeVisible()
    act(() => ready(agentOn))
    await waitFor(() => expect(onSent).toHaveBeenCalledOnce())
    expect(api.sent("POST", "/runs")).toHaveLength(1)
  })

  it("gives up waiting for an agent that never answers", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    fakeApi({ "GET /agent": () => new Promise(() => undefined) })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await user.type(field(), "hi{Enter}")
    expect(await screen.findByText(holdingText)).toBeVisible()
    await act(() => vi.advanceTimersByTimeAsync(15_000))
    expect(await screen.findByRole("alert")).toHaveTextContent(agentFailedText)
  })

  it("sends at once when agent info is already cached", async () => {
    const api = fakeApi({ "POST /runs": observed() })
    const queryClient = testQueryClient()
    queryClient.setQueryData(agentInfoQuery().queryKey, agentOn)
    const onSent = vi.fn()
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} onSent={onSent} />,
      { queryClient }
    )
    await user.type(field(), "hi{Enter}")
    expect(screen.queryByText(holdingText)).toBeNull()
    await waitFor(() => expect(onSent).toHaveBeenCalledOnce())
    expect(api.sent("GET", "/agent")).toHaveLength(0)
  })

  it("holds on the request already on its way for agent info", async () => {
    let ready: (value: unknown) => void = () => undefined
    const api = fakeApi({
      "GET /agent": () =>
        new Promise((resolve) => {
          ready = resolve
        }),
      "POST /runs": observed(),
    })
    const queryClient = testQueryClient()
    void queryClient.query(agentInfoQuery())
    const onSent = vi.fn()
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} onSent={onSent} />,
      { queryClient }
    )
    await user.type(field(), "hi{Enter}")
    expect(await screen.findByText(holdingText)).toBeVisible()
    act(() => ready(agentOn))
    await waitFor(() => expect(onSent).toHaveBeenCalledOnce())
    expect(api.sent("GET", "/agent")).toHaveLength(1)
  })

  it.each([
    [problem(422, "client_id_reused"), supersededText],
    [problem(400, "invalid", "prompt is bad"), "Prompt is bad."],
  ])("explains a refused send %#", async (answer, text) => {
    fakeApi({
      "GET /agent": agentOn,
      "GET /models": catalogue,
      "POST /runs": answer,
    })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await screen.findByRole("button", { name: "Model: M1, effort High" })
    await user.type(field(), "hi{Enter}")
    expect(await screen.findByRole("alert")).toHaveTextContent(text)
    expect(field()).toHaveValue("hi")
  })

  it("queues a follow-up while a run goes, and can stop the run", async () => {
    const api = fakeApi({
      "GET /agent": agentOn,
      "GET /runs/r1": {
        request: fixture(componentSchemas.AgentRequest, {
          id: "r1",
          can_cancel: true,
          state: "running",
          status: "running",
        }),
      },
      "PUT /chats/c1/queued-turn": fixture(componentSchemas.Chat, {
        id: "c1",
        queued_turn: fixture(componentSchemas.QueuedTurn, {
          prompt: "next",
          kind: "auto",
        }),
      }),
    })
    const onSent = vi.fn()
    const { user } = await renderSignedIn(
      <Harness
        place={{ kind: "chat", chatId: "c1" }}
        onSent={onSent}
        input={{ runningRequestId: "r1", queues: true }}
        queues
      />
    )
    expect(
      await screen.findByRole("button", { name: "Stop the run" })
    ).toBeVisible()
    expect(
      screen.queryByRole("button", { name: "Queue a follow-up" })
    ).toBeNull()
    await user.type(field(), "next")
    expect(screen.queryByRole("button", { name: "Stop the run" })).toBeNull()
    await user.click(screen.getByRole("button", { name: "Queue a follow-up" }))
    await waitFor(() => expect(onSent).toHaveBeenCalledOnce())
    expect(api.sent("PUT", "/chats/c1/queued-turn")[0]?.body).toEqual({
      prompt: "next",
      kind: "auto",
    })
    expect(screen.getByText("Follow-up queued")).toBeInTheDocument()
  })

  it("takes the import command as a chip that Backspace removes", async () => {
    fakeApi({ "GET /agent": agentOn })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await user.type(field(), "/import ")
    expect(screen.getByText("Import")).toBeVisible()
    expect(field()).toHaveValue("")
    await user.keyboard("{Backspace}")
    expect(screen.queryByText("Import")).toBeNull()

    await user.type(field(), "/import ")
    await user.click(screen.getByRole("button", { name: /Import/ }))
    expect(screen.queryByText("Import")).toBeNull()
    expect(field()).toHaveFocus()
  })

  it("keeps a half-typed follow-up with its chat when the page moves", async () => {
    fakeApi({ "GET /agent": agentOn })
    const first = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: "c1" }} />
    )
    await first.user.type(field(), "And the cart")
    first.unmount()

    const other = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: "c2" }} />
    )
    expect(field()).toHaveValue("")
    other.unmount()

    const back = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: "c1" }} />
    )
    expect(field()).toHaveValue("And the cart")
    await back.user.clear(field())
    back.unmount()

    await renderSignedIn(<Harness place={{ kind: "chat", chatId: "c1" }} />)
    expect(field()).toHaveValue("")
  })

  it("takes a command picked in the slash menu and sends with it", async () => {
    const { sent } = fakeApi({
      "GET /agent": agentOn,
      "GET /prompts": { prompts: [] },
      "POST /runs": observed(),
    })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} picker />
    )
    await user.type(field(), "/inv{Enter}")
    expect(
      screen.getByRole("button", { name: "Remove Investigate" })
    ).toBeVisible()
    expect(field()).toHaveValue("")
    await user.type(field(), "Why is checkout slow?{Enter}")
    await waitFor(() => expect(sent("POST", "/runs")).toHaveLength(1))
    expect(sent("POST", "/runs")[0]?.body).toMatchObject({
      prompt: "Why is checkout slow?",
      kind: "investigate",
    })
  })

  it("drops a command when the composer moves to another chat", async () => {
    fakeApi({ "GET /agent": agentOn })
    function Panel() {
      const [chatId, setChatId] = useState("c1")
      return (
        <>
          <button type="button" onClick={() => setChatId("c2")}>
            Other chat
          </button>
          <Harness place={{ kind: "chat", chatId }} />
        </>
      )
    }
    const { user } = await renderSignedIn(<Panel />)
    await user.type(field(), "/investigate ")
    expect(
      screen.getByRole("button", { name: "Remove Investigate" })
    ).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Other chat" }))
    expect(
      screen.queryByRole("button", { name: "Remove Investigate" })
    ).toBeNull()
  })

  it("steps one entry per arrow press, whatever the caret, until the user types or clicks", async () => {
    localStorage.setItem(
      "observebase-prompt-history:u1",
      JSON.stringify(["first line\nsecond line", "older", "oldest"])
    )
    fakeApi({ "GET /agent": agentOn })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await user.type(field(), "draft")
    await user.keyboard("{ArrowUp}")
    expect(field()).toHaveValue("draft")
    await user.clear(field())
    await user.keyboard("{ArrowUp}")
    expect(field()).toHaveValue("first line\nsecond line")
    await user.keyboard("{ArrowUp}")
    expect(field()).toHaveValue("older")
    await user.keyboard("{ArrowUp}")
    expect(field()).toHaveValue("oldest")
    await user.keyboard("{ArrowUp}")
    expect(field()).toHaveValue("oldest")
    await user.keyboard("{ArrowDown}")
    expect(field()).toHaveValue("older")
    await user.keyboard("{ArrowDown}")
    expect(field()).toHaveValue("first line\nsecond line")
    await user.keyboard("{ArrowDown}")
    expect(field()).toHaveValue("")

    await user.keyboard("{ArrowUp}{ArrowUp}")
    expect(field()).toHaveValue("older")
    await user.click(field())
    await user.keyboard("{ArrowUp}")
    expect(field()).toHaveValue("older")
    await user.keyboard("{Shift>}{ArrowUp}{/Shift}")
    expect(field()).toHaveValue("older")
  })

  it("lets every mounted composer recall a send from another without remounting", async () => {
    fakeApi({
      "GET /agent": agentOn,
      "GET /models": catalogue,
      "POST /runs": observed(),
    })
    const { user } = await renderSignedIn(
      <>
        <Harness place={{ kind: "chat", chatId: null }} />
        <Harness place={{ kind: "chat", chatId: "c2" }} />
      </>
    )
    const [first, second] = screen.getAllByRole("textbox", { name: "Message" })
    if (first === undefined || second === undefined) throw new Error("boxes")
    await user.type(first, "Where is the latency?{Enter}")
    await waitFor(() => expect(first).toHaveValue(""))
    await user.click(second)
    await user.keyboard("{ArrowUp}")
    expect(second).toHaveValue("Where is the latency?")
  })

  it("recalls a prompt sent with a command as that command", async () => {
    localStorage.setItem(
      "observebase-prompt-history:u1",
      JSON.stringify(["/import https://grafana.example.test/d/x"])
    )
    fakeApi({ "GET /agent": agentOn })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await user.click(field())
    await user.keyboard("{ArrowUp}")
    expect(field()).toHaveValue("https://grafana.example.test/d/x")
    expect(screen.getByText("Import")).toBeVisible()
  })

  it("fills a saved prompt and takes focus on a slash typed elsewhere", async () => {
    fakeApi({
      "GET /agent": agentOn,
      "GET /prompts": {
        prompts: [
          fixture(componentSchemas.SavedPrompt, {
            id: "p1",
            name: "Checkout health",
            body: "How healthy is checkout?",
            owner: { id: editor.id, name: editor.name },
          }),
        ],
      },
    })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} picker />
    )
    expect(field()).toHaveFocus()
    act(() => field().blur())
    await user.keyboard("/")
    expect(field()).toHaveFocus()
    expect(field()).toHaveValue("")

    await user.type(field(), "/check")
    expect(
      await screen.findByRole("option", { name: /Checkout health/ })
    ).toBeVisible()
    await user.keyboard("{ArrowDown}{Enter}")
    expect(field()).toHaveValue("How healthy is checkout?")
  })

  it("says the agent cannot be reached while offline", async () => {
    fakeApi({ "GET /agent": () => new Promise(() => undefined) })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await user.type(field(), "hi")
    onlineManager.setOnline(false)
    try {
      await user.keyboard("{Enter}")
      expect(await screen.findByRole("alert")).toHaveTextContent(
        agentFailedText
      )
    } finally {
      onlineManager.setOnline(true)
    }
  })

  it("explains a follow-up that could not be queued", async () => {
    fakeApi({
      "GET /agent": agentOn,
      "GET /models": catalogue,
      "PUT /chats/c1/queued-turn": problem(409, "no_active_turn"),
      "GET /chats/c1": fixture(componentSchemas.ChatDetail, {
        chat: { id: "c1" },
      }),
    })
    const { user } = await renderSignedIn(
      <Harness
        place={{ kind: "chat", chatId: "c1" }}
        input={{ runningRequestId: "r1", queues: true }}
      />
    )
    await screen.findByRole("button", { name: "Model: M1, effort High" })
    await user.type(field(), "next{Enter}")
    expect(await screen.findByRole("alert")).toHaveTextContent(/already ended/)
  })

  it("reports a failure to open what was sent", async () => {
    fakeApi({
      "GET /agent": agentOn,
      "GET /models": catalogue,
      "POST /runs": observed(),
    })
    const { user } = await renderSignedIn(
      <>
        <Toaster />
        <Harness
          place={{ kind: "chat", chatId: null }}
          onSent={() => Promise.reject(new Error("no"))}
        />
      </>
    )
    await screen.findByRole("button", { name: "Model: M1, effort High" })
    await user.type(field(), "hi{Enter}")
    expect(
      await screen.findByText("Sent, but it could not be opened.")
    ).toBeInTheDocument()
  })
})

describe("the one-line composer", () => {
  const thread = threadPlace(null)

  it("comments for everyone and flips to asking the agent", async () => {
    const api = fakeApi({
      "GET /agent": agentOn,
      "GET /agents/connected": pageOf("connected", []),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
      "POST /threads": threadSent(),
    })
    const onSent = vi.fn()
    const { user } = await renderSignedIn(
      <Harness place={thread} subject={dashboard} size="line" onSent={onSent} />
    )
    const form = screen.getByRole("form", { name: "Message" })
    expect(within(form).getByText("To: everyone here")).toBeVisible()
    expect(within(form).queryByText(/Visible to/)).toBeNull()

    await user.type(field(), "Looks slow")
    await user.click(screen.getByRole("button", { name: "Send" }))
    await waitFor(() => expect(onSent).toHaveBeenCalledOnce())
    expect(api.sent("POST", "/threads")[0]?.body).toMatchObject({
      target: "dashboard:d1",
      body: "Looks slow",
    })
    expect(screen.getByText("Comment added")).toBeInTheDocument()

    await user.click(
      screen.getByRole("button", { name: "To: everyone here. Ask the agent" })
    )
    expect(
      screen.getByRole("button", { name: "Send and ask Observer" })
    ).toBeInTheDocument()
  })

  it("records a comment for everyone in the comments and recalls only comments there", async () => {
    localStorage.setItem(
      "observebase-prompt-history:u1",
      JSON.stringify(["a prompt"])
    )
    localStorage.setItem(
      "observebase-comment-history:u1",
      JSON.stringify(["older comment"])
    )
    fakeApi({
      "GET /agent": agentOn,
      "GET /agents/connected": pageOf("connected", []),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
      "POST /threads": threadSent(),
    })
    const onSent = vi.fn()
    const { user } = await renderSignedIn(
      <Harness place={thread} subject={dashboard} size="line" onSent={onSent} />
    )
    await user.type(field(), "Looks slow{Enter}")
    await waitFor(() => expect(onSent).toHaveBeenCalledOnce())
    expect(
      JSON.parse(localStorage.getItem("observebase-comment-history:u1") ?? "")
    ).toEqual(["Looks slow", "older comment"])
    expect(
      JSON.parse(localStorage.getItem("observebase-prompt-history:u1") ?? "")
    ).toEqual(["a prompt"])

    await user.keyboard("{ArrowUp}")
    expect(field()).toHaveValue("Looks slow")
    await user.keyboard("{ArrowUp}")
    expect(field()).toHaveValue("older comment")
    await user.keyboard("{ArrowUp}")
    expect(field()).toHaveValue("older comment")
  })

  it("recalls prompts while the box sends to the agent", async () => {
    localStorage.setItem(
      "observebase-prompt-history:u1",
      JSON.stringify(["a prompt"])
    )
    localStorage.setItem(
      "observebase-comment-history:u1",
      JSON.stringify(["a comment"])
    )
    fakeApi({
      "GET /agent": agentOn,
      "GET /agents/connected": pageOf("connected", []),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
    })
    const { user } = await renderSignedIn(
      <Harness place={thread} subject={dashboard} size="line" />
    )
    await user.click(field())
    await user.keyboard("{ArrowUp}")
    expect(field()).toHaveValue("a comment")
    await user.keyboard("{ArrowDown}")
    await user.click(
      screen.getByRole("button", { name: "To: everyone here. Ask the agent" })
    )
    await user.click(field())
    await user.keyboard("{ArrowUp}")
    expect(field()).toHaveValue("a prompt")
  })

  it("sends an @observer mention to the agent as a reference, and sends none to everyone", async () => {
    const api = fakeApi({
      "GET /agent": agentOn,
      "GET /agents/connected": pageOf("connected", []),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
      "POST /threads": threadSent({ to: "agent", run: true }),
    })
    const { user } = await renderSignedIn(
      <Harness place={thread} subject={dashboard} size="line" />
    )
    await user.type(field(), "@observer why is it slow ")
    await user.click(screen.getByRole("button", { name: /^Send/ }))
    await waitFor(() => expect(api.sent("POST", "/threads")).toHaveLength(1))
    expect(api.sent("POST", "/threads")[0]?.body).toMatchObject({
      context: [{ kind: "agent", id: "observer" }],
    })
  })

  it("shows the agent's run once a reply asks it", async () => {
    const api = fakeApi({
      "GET /agent": agentOn,
      "GET /agents/connected": pageOf("connected", []),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
      "POST /threads/t1/messages": threadSent({ to: "agent", run: true }),
    })
    const { user } = await renderSignedIn(
      <Harness
        place={threadPlace("t1", {
          agent: { kind: "mcp", id: "g1" },
          agent_off: false,
        })}
        subject={dashboard}
        size="line"
        input={{ replyToId: "m0" }}
      />
    )
    await user.type(field(), "Please check{Control>}{Enter}{/Control}")
    expect(await screen.findByText(/was asked/)).toBeInTheDocument()
    expect(api.sent("POST", "/threads/t1/messages")[0]?.body).toMatchObject({
      body: "Please check",
      reply_to_id: "m0",
    })
  })

  it("marks a reply that answers the question of a waiting A2A agent", async () => {
    const api = fakeApi({
      "GET /agent": agentOn,
      "GET /agents/connected": pageOf("connected", []),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
      "POST /threads/t1/messages": threadSent({ to: "agent", run: true }),
    })
    const { user } = await renderSignedIn(
      <Harness
        place={threadPlace("t1", {
          agent: { kind: "a2a", id: "a1", asking: true },
          agent_off: false,
        })}
        subject={dashboard}
        size="line"
      />
    )
    await user.type(field(), "eu-west")
    expect(screen.getByText(/Your reply answers .* question\./)).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Send answer" }))
    await waitFor(() =>
      expect(api.sent("POST", "/threads/t1/messages")[0]?.body).toMatchObject({
        body: "eu-west",
      })
    )
  })

  it("marks no reply as an answer while the agent asks nothing or the reply names another agent", async () => {
    fakeApi({
      "GET /agent": agentOn,
      "GET /agents/connected": pageOf("connected", []),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
    })
    const { user } = await renderSignedIn(
      <Harness
        place={threadPlace("t1", {
          agent: { kind: "a2a", id: "a1", asking: false },
          agent_off: false,
        })}
        subject={dashboard}
        size="line"
      />
    )
    await user.type(field(), "eu-west")
    expect(screen.queryByText(/Your reply answers/)).not.toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Send answer" })
    ).not.toBeInTheDocument()
  })

  it.each([
    [
      problem(422, "unknown_panel"),
      "That panel no longer exists. Pick another target.",
    ],
    [
      problem(500, "internal"),
      "The message could not be sent right now. Try again.",
    ],
    [problem(403, "forbidden", "you cannot comment"), "You cannot comment."],
    [
      failing,
      "The message could not be sent. Check your connection and try again.",
    ],
  ])("explains a message that was not sent %#", async (answer, text) => {
    fakeApi({
      "GET /agent": agentOn,
      "GET /agents/connected": pageOf("connected", []),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
      "POST /threads": answer,
    })
    const { user } = await renderSignedIn(
      <Harness place={thread} subject={dashboard} size="line" />
    )
    await user.type(field(), "hi")
    await user.click(screen.getByRole("button", { name: "Send" }))
    expect(await screen.findByRole("alert")).toHaveTextContent(text)
  })

  it("asks for a second send when a replayed message had other text", async () => {
    fakeApi({
      "GET /agent": agentOn,
      "GET /agents/connected": pageOf("connected", []),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
      "POST /threads": (request: { body: unknown }) =>
        JSON.stringify(request.body).includes("there")
          ? threadSent({ replayed: true })
          : problem(500, "internal"),
    })
    const { user } = await renderSignedIn(
      <Harness place={thread} subject={dashboard} size="line" />
    )
    await user.type(field(), "hi")
    await user.click(screen.getByRole("button", { name: "Send" }))
    expect(await screen.findByRole("alert")).toHaveTextContent(/right now/)
    await user.type(field(), " there")
    await user.click(screen.getByRole("button", { name: "Send" }))
    await waitFor(() =>
      expect(screen.getByRole("alert")).toHaveTextContent(supersededText)
    )
  })

  it("blocks sending to the agent while the layout is edited", async () => {
    fakeApi({
      "GET /agent": agentOn,
      "GET /agents/connected": pageOf("connected", []),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
    })
    const { user } = await renderSignedIn(
      <Harness
        place={threadPlace("t1", {
          agent: { kind: "builtin", id: null },
          agent_off: false,
        })}
        subject={dashboard}
        size="line"
        gate={{ ...ungated, layoutEditing: true }}
      />
    )
    await user.type(field(), "hi")
    expect(screen.getByText(layoutEditingText)).toBeVisible()
    expect(
      screen.getByRole("button", { name: "Send and ask Observer" })
    ).toHaveAttribute("aria-disabled", "true")
  })

  it("refuses a message naming two agents", async () => {
    fakeApi({
      "GET /agent": agentOn,
      "GET /agents/connected": pageOf("connected", []),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
    })
    await renderSignedIn(
      <Harness
        place={thread}
        subject={dashboard}
        size="line"
        input={{
          initialText:
            "@[A](mcp:0b0e5c9e-1111-4a6b-8c7d-9e0f1a2b3c4d) @[B](mcp:0b0e5c9e-2222-4a6b-8c7d-9e0f1a2b3c4d) hi",
        }}
      />
    )
    expect(screen.getByText(oneAgentText)).toBeVisible()
  })

  it("sends nothing from the canvas when no model is connected", async () => {
    fakeApi({ "GET /agent": { ...agentOn, available: false } })
    const { user } = await renderSignedIn(
      <Harness
        place={{ kind: "canvas", tool: "ask", chatId: null }}
        subject={dashboard}
        size="line"
      />
    )
    await user.type(field(), "hi")
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: /^Model/ })).toBeNull()
    )
    await user.keyboard("{Enter}")
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Nothing was sent."
    )
  })

  it("explains why it cannot be used", async () => {
    fakeApi({
      "GET /agent": agentOn,
      "GET /agents/connected": pageOf("connected", []),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
    })
    await renderSignedIn(
      <Harness
        place={thread}
        subject={dashboard}
        size="line"
        disabledReason="Only editors comment here."
      />
    )
    expect(screen.getByText("Only editors comment here.")).toBeVisible()
    expect(field()).toBeDisabled()
  })
})

describe("both sizes", () => {
  const running = {
    request: fixture(componentSchemas.AgentRequest, {
      id: "r1",
      can_cancel: true,
      state: "running",
      status: "running",
    }),
  }

  it.each<[ComposerSize, Place]>([
    ["full", { kind: "chat", chatId: null }],
    ["line", threadPlace(null)],
  ])("lays out the %s size", async (size, place) => {
    fakeApi({
      "GET /agent": agentOn,
      "GET /agents/connected": pageOf("connected", []),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
    })
    await renderSignedIn(
      <Harness place={place} subject={dashboard} size={size} />
    )
    const form = screen.getByRole("form", { name: "Message" })
    expect(form).toHaveAttribute("data-size", size)
    expect(field()).toHaveAttribute("rows", size === "full" ? "2" : "1")
    expect(
      within(form).queryByRole("combobox", { name: "Search or ask" })
    ).toBeNull()
    expect(within(form).queryByText("To: everyone here") !== null).toBe(
      size === "line"
    )
  })

  it("turns the send button teal once there is text", async () => {
    fakeApi({
      "GET /agents/connected": pageOf("connected", []),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
    })
    const { user } = await renderSignedIn(
      <Harness place={threadPlace(null)} subject={dashboard} size="line" />
    )
    const send = screen.getByRole("button", { name: "Send" })
    expect(send).toHaveAttribute("aria-disabled", "true")
    expect(send).not.toHaveClass("bg-primary")
    expect(send).toHaveClass("rounded-full", "size-8")
    await user.type(field(), "hi")
    expect(send).toHaveAttribute("aria-disabled", "false")
    expect(send).toHaveClass("bg-primary")
  })

  it("adds a line on Shift+Enter without sending", async () => {
    const api = fakeApi({ "GET /agent": agentOn, "POST /runs": observed() })
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await user.type(field(), "one{Shift>}{Enter}{/Shift}two")
    expect(field()).toHaveValue("one\ntwo")
    expect(api.sent("POST", "/runs")).toHaveLength(0)
  })

  it.each<ComposerSize>(["full", "line"])(
    "shows Stop until something is written, then Send, in the %s size",
    async (size) => {
      fakeApi({
        "GET /agent": agentOn,
        "GET /agents/connected": pageOf("connected", []),
        "GET /agents/service-accounts": pageOf("service_accounts", []),
        "GET /runs/r1": running,
      })
      const { user } = await renderSignedIn(
        <Harness
          place={
            size === "full"
              ? { kind: "chat", chatId: "c1" }
              : { kind: "canvas", tool: "ask", chatId: "c1" }
          }
          subject={dashboard}
          size={size}
          input={{ runningRequestId: "r1" }}
        />
      )
      const stop = await screen.findByRole("button", { name: "Stop the run" })
      expect(stop).toHaveClass("rounded-full")
      expect(screen.queryByRole("button", { name: /^Send/ })).toBeNull()
      await user.type(field(), "next")
      expect(screen.queryByRole("button", { name: "Stop the run" })).toBeNull()
      expect(screen.getByRole("button", { name: /^Send/ })).toHaveAttribute(
        "aria-disabled",
        "false"
      )
      await user.clear(field())
      expect(screen.getByRole("button", { name: "Stop the run" })).toBeVisible()
    }
  )

  it.each<ComposerSize>(["full", "line"])(
    "offers Send in the %s size while a run that cannot be stopped goes",
    async (size) => {
      fakeApi({
        "GET /agent": agentOn,
        "GET /agents/connected": pageOf("connected", []),
        "GET /agents/service-accounts": pageOf("service_accounts", []),
        "GET /runs/r1": {
          request: { ...running.request, can_cancel: false },
        },
      })
      await renderSignedIn(
        <Harness
          place={
            size === "full"
              ? { kind: "chat", chatId: "c1" }
              : { kind: "canvas", tool: "ask", chatId: "c1" }
          }
          subject={dashboard}
          size={size}
          input={{ runningRequestId: "r1" }}
        />
      )
      expect(screen.getByRole("button", { name: /^Send/ })).toBeVisible()
      await waitFor(() =>
        expect(
          screen.queryByRole("button", { name: "Stop the run" })
        ).toBeNull()
      )
      expect(screen.getByRole("button", { name: /^Send/ })).toBeVisible()
    }
  )

  it("explains why a full box cannot be used", async () => {
    fakeApi({ "GET /agent": agentOn })
    await renderSignedIn(
      <Harness
        place={{ kind: "chat", chatId: null }}
        disabledReason="Only editors ask here."
        hint="Asks about Errors"
      />
    )
    expect(screen.getByText("Only editors ask here.")).toBeVisible()
    expect(screen.queryByText("Asks about Errors")).toBeNull()
    expect(field()).toBeDisabled()
  })

  it("shows the hint under a full box", async () => {
    fakeApi({ "GET /agent": agentOn })
    await renderSignedIn(
      <Harness
        place={{ kind: "chat", chatId: null }}
        hint="Asks about Errors"
      />
    )
    expect(screen.getByText("Asks about Errors")).toBeVisible()
  })

  it("shows context as chips and drops the removable ones", async () => {
    fakeApi({ "GET /agent": agentOn })
    const onRemove = vi.fn()
    const { user } = await renderSignedIn(
      <Harness
        place={{ kind: "chat", chatId: null }}
        contextChips={[
          { id: "dashboard", label: "Dashboard: Checkout" },
          {
            id: "panel",
            label: "Errors",
            onRemove,
            removeLabel: "Stop asking about Errors",
          },
          { id: "replying", label: "Replying in Errors", onRemove },
        ]}
      />
    )
    const chips = screen.getByRole("list", { name: "Context" })
    expect(within(chips).getAllByRole("listitem")).toHaveLength(3)
    expect(within(chips).queryByRole("button", { name: /Checkout/ })).toBeNull()
    await user.click(
      within(chips).getByRole("button", { name: "Stop asking about Errors" })
    )
    await user.click(
      within(chips).getByRole("button", { name: "Remove Replying in Errors" })
    )
    expect(onRemove).toHaveBeenCalledTimes(2)
  })

  it("puts the model picker beside a 44 pixel send button on a phone", async () => {
    phoneScreen()
    fakeApi({ "GET /agent": agentOn, "GET /models": catalogue })
    await renderSignedIn(<Harness place={{ kind: "chat", chatId: null }} />)
    const form = screen.getByRole("form", { name: "Message" })
    expect(
      await within(form).findByRole("button", {
        name: "Model: M1, effort High",
      })
    ).toBeVisible()
    expect(field()).toHaveAttribute("rows", "1")
    expect(within(form).getByRole("button", { name: "Send" })).toHaveClass(
      "narrow:size-11"
    )
    expect(screen.queryByText("Only you")).toBeNull()
  })

  it("names the model in the row of a one-line box that asks the agent", async () => {
    fakeApi({ "GET /agent": agentOn, "GET /models": catalogue })
    await renderSignedIn(
      <Harness
        place={{ kind: "canvas", tool: "ask", chatId: null }}
        subject={dashboard}
        size="line"
      />
    )
    const form = screen.getByRole("form", { name: "Message" })
    const picker = await screen.findByRole("button", {
      name: "Model: M1, effort High",
    })
    expect(form).toContainElement(picker)
    expect(within(form).queryByText("Observer")).toBeNull()
  })
})

describe("tokens", () => {
  const tempo = fixture(componentSchemas.DatasourceStatus, {
    uid: "tempo",
    name: "Tempo",
    type: "tempo",
    trace_search: true,
  })
  const workspace = {
    "GET /agent": agentOn,
    "POST /runs": observed(),
    "GET /datasources": fixture(componentSchemas.DatasourceList, {
      datasources: [tempo],
    }),
    "GET /datasources/tempo/services": {
      datasource: "tempo",
      signal: "traces",
      field: "service.name",
      window_seconds: 3600,
      services: ["checkout", "cart"],
      truncated: false,
    },
    "GET /search": fixture(componentSchemas.SearchResultList, {
      results: [
        fixture(componentSchemas.SearchResult, {
          kind: "dashboard",
          id: "d7",
          title: "Checkout overview",
        }),
      ],
    }),
  }

  it("inserts a thing named after a hash and removes it whole", async () => {
    const api = fakeApi(workspace)
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await user.type(field(), "look at #chec")
    expect(field()).toHaveAttribute("aria-autocomplete", "list")
    const listbox = await screen.findByRole("listbox", {
      name: "Insert a token",
    })
    await within(listbox).findByRole("option", { name: /Checkout overview/ })
    const options = within(listbox).getAllByRole("option")
    expect(options.map((option) => option.textContent)).toEqual([
      "checkoutService in Tempo",
      "Checkout overviewDashboard",
    ])
    expect(options[0]).toHaveAttribute("aria-selected", "true")
    await user.keyboard("{Enter}")
    expect(field()).toHaveValue("look at checkout ")
    expect(screen.queryByRole("listbox")).toBeNull()
    expect(screen.getByTestId("token-mirror")).toHaveTextContent(
      "look at checkout"
    )

    await user.keyboard("{Backspace}{Backspace}")
    expect(field()).toHaveValue("look at ")
    expect(screen.queryByTestId("token-mirror")).toBeNull()

    await user.type(field(), "#cart")
    await within(
      await screen.findByRole("listbox", { name: "Insert a token" })
    ).findByRole("option", { name: /cart/ })
    await user.keyboard("{Tab}latency{Enter}")
    await waitFor(() =>
      expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
        prompt: "look at cart latency",
      })
    )
  })

  it("sends the page's chips and the named things as typed references, merged", async () => {
    const api = fakeApi(workspace)
    const { user } = await renderSignedIn(
      <Harness
        place={{ kind: "chat", chatId: null }}
        subject={{ kind: "dashboard", id: "d7" }}
        contextChips={[
          {
            id: "dashboard",
            label: "Dashboard: Checkout overview",
            covers: { kind: "dashboard", id: "d7" },
          },
          {
            id: "panel",
            label: "Latency",
            covers: { kind: "panel", id: "p1" },
          },
        ]}
      />
    )
    await user.type(field(), "why is #cart")
    await within(
      await screen.findByRole("listbox", { name: "Insert a token" })
    ).findByRole("option", { name: /cart/ })
    await user.keyboard("{Enter}")
    await user.type(field(), "slow in the last 6 hours?{Enter}")
    await waitFor(() => expect(api.sent("POST", "/runs")).toHaveLength(1))
    expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
      dashboard_id: "d7",
      from: "now-6h",
      to: "now",
      context: [
        { kind: "dashboard", id: "d7" },
        { kind: "panel", id: "p1", parent_id: "d7" },
        { kind: "service", id: "cart", parent_id: "tempo" },
        { kind: "time_range", from: "now-6h", to: "now" },
      ],
    })
  })

  it("sends no context with a comment to the team", async () => {
    const api = fakeApi({
      "GET /agent": agentOn,
      "GET /agents/connected": pageOf("connected", []),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
      "POST /threads": threadSent(),
    })
    const { user } = await renderSignedIn(
      <Harness
        place={threadPlace(null)}
        subject={dashboard}
        size="line"
        contextChips={[
          {
            id: "dashboard",
            label: "Dashboard: Checkout",
            covers: { kind: "dashboard", id: "d1" },
          },
        ]}
      />
    )
    await user.type(field(), "Looks slow")
    await user.click(screen.getByRole("button", { name: "Send" }))
    await waitFor(() => expect(api.sent("POST", "/threads")).toHaveLength(1))
    expect(api.sent("POST", "/threads")[0]?.body).not.toHaveProperty("context")
  })

  it("notes how many references the server left out", async () => {
    fakeApi({
      ...workspace,
      "POST /runs": {
        request: fixture(componentSchemas.AgentRequest, {
          id: "r9",
          status: "queued",
          context_dropped: 1,
        }),
      },
    })
    const { user } = await renderSignedIn(
      <Harness
        place={{ kind: "chat", chatId: null }}
        subject={{ kind: "dashboard", id: "d7" }}
        contextChips={[
          {
            id: "dashboard",
            label: "Dashboard: Checkout overview",
            covers: { kind: "dashboard", id: "d7" },
          },
        ]}
      />
    )
    await user.type(field(), "why is it slow{Enter}")
    expect(
      await screen.findByText(
        "1 reference left out: you can't read it or it no longer exists"
      )
    ).toBeVisible()
  })

  it("sends no context when nothing is attached", async () => {
    const api = fakeApi(workspace)
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await user.type(field(), "hello{Enter}")
    await waitFor(() => expect(api.sent("POST", "/runs")).toHaveLength(1))
    expect(api.sent("POST", "/runs")[0]?.body).not.toHaveProperty("context")
  })

  it("scrolls the tokens with the box when they first show", async () => {
    fakeApi(workspace)
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await user.type(field(), "look at #car")
    await screen.findByRole("option", { name: /cart/ })
    field().scrollTop = 40
    await user.keyboard("{Enter}")
    expect(screen.getByTestId("token-mirror").scrollTop).toBe(40)
    expect(screen.getByTestId("token-mirror")).toHaveClass(
      "[scrollbar-gutter:stable]"
    )
    expect(field()).toHaveClass("[scrollbar-gutter:stable]")
  })

  it("keeps an unknown hash word as text", async () => {
    fakeApi(workspace)
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await user.type(field(), "see #nowhere")
    expect(await screen.findByText("Nothing matches.")).toBeVisible()
    await user.keyboard("{Escape}")
    expect(screen.queryByRole("listbox")).toBeNull()
    expect(field()).toHaveValue("see #nowhere")
    expect(screen.queryByTestId("token-mirror")).toBeNull()
  })

  it("never inserts a result the latest letters no longer match", async () => {
    const api = fakeApi(workspace)
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await user.type(field(), "see #cart")
    await screen.findByRole("option", { name: /cart/ })
    await user.type(field(), "x{Enter}")
    await waitFor(() =>
      expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
        prompt: "see #cartx",
      })
    )
  })

  it("opens no list after a hash followed by a number", async () => {
    const api = fakeApi(workspace)
    const { user } = await renderSignedIn(
      <Harness place={{ kind: "chat", chatId: null }} />
    )
    await user.type(field(), "is PR #123")
    expect(screen.queryByRole("listbox")).toBeNull()
    await user.keyboard("{Enter}")
    await waitFor(() =>
      expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
        prompt: "is PR #123",
      })
    )
  })

  it("offers the things on the page", async () => {
    fakeApi(workspace)
    const { user } = await renderSignedIn(
      <Harness
        place={{ kind: "chat", chatId: null }}
        things={[
          { kind: "panel", id: "p1", name: "Error rate", detail: "Panel" },
        ]}
      />
    )
    await user.type(field(), "#err")
    await user.click(await screen.findByRole("option", { name: /Error rate/ }))
    expect(field()).toHaveValue("Error rate ")
  })

  it("turns a time phrase into a chip that changes or undoes it", async () => {
    fakeApi(workspace)
    const { user } = await renderSignedIn(
      <Harness
        place={{ kind: "chat", chatId: null }}
        contextChips={[{ id: "range", label: "Last 6 hours", time: true }]}
      />
    )
    await user.type(field(), "errors in the last hour")
    const context = screen.getByRole("list", { name: "Context" })
    expect(within(context).queryByText("Last 6 hours")).toBeNull()
    expect(within(context).getByText("Last 1 hour")).toBeVisible()

    await user.click(
      screen.getByRole("button", {
        name: "Time from your words: Last 1 hour. Change it",
      })
    )
    await user.click(
      await screen.findByRole("menuitem", { name: "Last 15 minutes" })
    )
    expect(field()).toHaveValue("errors in the last 15 minutes")

    await user.click(
      screen.getByRole("button", {
        name: 'Keep "Last 15 minutes" as plain text',
      })
    )
    expect(field()).toHaveValue("errors in the last 15 minutes")
    expect(
      within(screen.getByRole("list", { name: "Context" })).getByText(
        "Last 6 hours"
      )
    ).toBeVisible()
  })

  it("sends the window of a time phrase in place of the page's", async () => {
    const api = fakeApi(workspace)
    const { user } = await renderSignedIn(
      <Harness
        place={{ kind: "chat", chatId: null }}
        subject={dashboard}
        input={{
          target: {
            panelId: "p1",
            anchor: {
              kind: "series",
              pos: { x: 0.5, y: 0.5 },
              series: { service: "api" },
              window: {
                from: "2026-12-04T10:00:00Z",
                to: "2026-12-04T11:00:00Z",
              },
            },
          },
        }}
      />
    )
    await user.type(field(), "How slow was it in the last hour?{Enter}")
    await waitFor(() => expect(api.sent("POST", "/runs")).toHaveLength(1))
    const body = api.sent("POST", "/runs")[0]?.body
    expect(body).toMatchObject({
      from: "now-1h",
      to: "now",
      anchor: { kind: "series", series: { service: "api" } },
    })
    expect(body).not.toHaveProperty("anchor.window")
  })

  it("holds back a thing the user cannot read and asks for access", async () => {
    const api = fakeApi({
      ...workspace,
      "POST /datasources/gone/access-requests": () =>
        Response.json(fixture(componentSchemas.DatasourceAccessRequest, {}), {
          status: 201,
        }),
    })
    const { user } = await renderSignedIn(
      <Harness
        place={{ kind: "chat", chatId: null }}
        things={[
          { kind: "datasource", id: "gone", name: "Old Loki", detail: "loki" },
        ]}
      />
    )
    await user.type(field(), "check #old")
    await user.click(await screen.findByRole("option", { name: /Old Loki/ }))
    expect(await screen.findByText("You can't read Old Loki.")).toBeVisible()
    expect(screen.getByRole("button", { name: "Send" })).toHaveAttribute(
      "aria-disabled",
      "true"
    )
    expect(
      screen
        .getByTestId("token-mirror")
        .querySelector('[data-mark="unreadable"]')
    ).toHaveTextContent("Old Loki")

    await user.click(screen.getByRole("button", { name: "Ask for access" }))
    expect(await screen.findByText("Request sent to Admins")).toBeVisible()
    expect(api.sent("POST", "/datasources/gone/access-requests")).toHaveLength(
      1
    )

    await user.click(screen.getByRole("button", { name: "Remove it" }))
    expect(field()).toHaveValue("check ")
    expect(screen.queryByText("You can't read Old Loki.")).toBeNull()
  })
})
