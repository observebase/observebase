import { useState } from "react"
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, describe, expect, it, vi } from "vitest"

import { ApiError, NetworkError } from "@/api/errors"
import { draftFinished } from "@/drafts/draft-wake"
import { draftJob, drafting, draftJobId } from "@/test/drafts"
import { fakeApi, problem } from "@/test/signed-in"

import { AskField } from "./ask-field"
import { AskAnswer, AskedFrom, AskProblem } from "./ask-result"
import { draftFailure } from "./draft-query"
import {
  initialMode,
  nextMode,
  parseStoredMode,
  useInputMode,
  type InputMode,
} from "./input-mode"
import { InputModeToggle } from "./input-mode-toggle"
import { useAsk } from "./use-ask"
import { useInputModeShortcut } from "./use-input-mode-shortcut"

vi.mock("@/lib/scoped-storage", () => ({
  scopedKey: (base: string) => `${base}:u1`,
}))

afterEach(() => {
  localStorage.clear()
  sessionStorage.clear()
})

describe("input modes", () => {
  it.each([
    ["ask", "ask"],
    ["builder", "builder"],
    ["code", "code"],
    ["query", "code"],
    ["other", null],
    [null, null],
  ])("reads a stored mode %j as %j", (raw, mode) => {
    expect(parseStoredMode(raw)).toBe(mode)
  })

  const base = {
    agentAvailable: true,
    builderCanShow: true,
    stored: null,
    hasQuery: false,
    hasAsk: false,
  }

  it.each([
    [{ hasQuery: true }, "builder"],
    [{ hasQuery: true, builderCanShow: false }, "code"],
    [{ hasAsk: true, stored: "code" as const }, "ask"],
    [{}, "ask"],
    [{ agentAvailable: false }, "code"],
    [{ stored: "ask" as const, agentAvailable: false }, "code"],
    [{ stored: "builder" as const, builderCanShow: false }, "code"],
    [{ stored: "builder" as const }, "builder"],
  ])("opens in the right mode for %j", (patch, mode) => {
    expect(initialMode({ ...base, ...patch })).toBe(mode)
  })

  it.each([
    ["builder", true, true, "code"],
    ["code", true, true, "ask"],
    ["ask", true, true, "builder"],
    ["code", false, true, "builder"],
    ["code", true, false, "ask"],
    ["code", false, false, "code"],
  ] as const)(
    "cycles from %s (agent %s, builder %s) to %s",
    (mode, agent, builder, next) => {
      expect(nextMode(mode, agent, builder)).toBe(next)
    }
  )

  it("remembers a chosen mode for the next page unless told not to", async () => {
    function Modes({ agentAvailable }: { agentAvailable: boolean }) {
      const [mode, setMode] = useInputMode({
        agentAvailable,
        hasQuery: false,
        hasAsk: false,
      })
      return (
        <>
          <output>{mode}</output>
          <button onClick={() => setMode("ask")}>ask</button>
          <button onClick={() => setMode("code", false)}>code</button>
        </>
      )
    }
    localStorage.setItem("observebase-input-mode", "query")
    const { rerender, unmount } = render(<Modes agentAvailable />)
    expect(screen.getByRole("status")).toHaveTextContent("code")

    await userEvent.click(screen.getByRole("button", { name: "ask" }))
    expect(screen.getByRole("status")).toHaveTextContent("ask")
    expect(localStorage.getItem("observebase-input-mode")).toBe("ask")
    rerender(<Modes agentAvailable={false} />)
    expect(screen.getByRole("status")).toHaveTextContent("code")

    await userEvent.click(screen.getByRole("button", { name: "code" }))
    expect(localStorage.getItem("observebase-input-mode")).toBe("ask")
    unmount()
  })
})

describe("InputModeToggle", () => {
  const labels = { ask: "Ask", builder: "Builder", code: "Code" }

  function Toggle({ agentAvailable = true }: { agentAvailable?: boolean }) {
    const [mode, setMode] = useState<InputMode>("builder")
    useInputModeShortcut(() =>
      setMode((current) => nextMode(current, agentAvailable, true))
    )
    return (
      <InputModeToggle
        mode={mode}
        modes={["builder", "code", "ask"]}
        labels={labels}
        agentAvailable={agentAvailable}
        onChange={setMode}
      />
    )
  }

  it("moves between modes with clicks, arrows and the shortcut", async () => {
    const user = userEvent.setup()
    render(<Toggle />)
    const radio = (name: string) => screen.getByRole("radio", { name })

    expect(radio("Builder")).toBeChecked()
    await user.click(radio("Code"))
    expect(radio("Code")).toBeChecked()
    expect(radio("Code")).toHaveFocus()

    await user.keyboard("{ArrowRight}")
    expect(radio("Ask")).toBeChecked()
    await user.keyboard("{ArrowDown}")
    expect(radio("Builder")).toBeChecked()
    await user.keyboard("{ArrowLeft}")
    expect(radio("Ask")).toBeChecked()
    await user.keyboard("x")
    expect(radio("Ask")).toBeChecked()

    fireEvent.keyDown(window, { key: "i", ctrlKey: true })
    expect(radio("Builder")).toBeChecked()
    fireEvent.keyDown(window, { key: "i", metaKey: true, shiftKey: true })
    expect(radio("Builder")).toBeChecked()
  })

  it("refuses the ask mode without a model and says why", async () => {
    const user = userEvent.setup()
    render(<Toggle agentAvailable={false} />)
    const ask = screen.getByRole("radio", { name: "Ask" })
    expect(ask).toHaveAttribute("aria-disabled", "true")
    expect(ask).toHaveAccessibleDescription(
      "Add a model key to ask in plain language"
    )
    await user.click(ask)
    expect(screen.getByRole("radio", { name: "Builder" })).toBeChecked()
  })
})

describe("InputModeToggle with a blocked mode", () => {
  const labels = { ask: "Ask", builder: "Builder", code: "Code" }

  it("skips the blocked mode, says why and reports a click", async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    const onChosen = vi.fn()
    render(
      <InputModeToggle
        mode="code"
        modes={["builder", "code", "ask"]}
        labels={labels}
        agentAvailable
        blocked={{ builder: "The builder cannot show this query." }}
        onChange={onChange}
        onChosen={onChosen}
      />
    )
    const builder = screen.getByRole("radio", { name: "Builder" })
    expect(builder).toHaveAttribute("aria-disabled", "true")
    expect(builder).toHaveAccessibleDescription(
      "The builder cannot show this query."
    )
    await user.click(builder)
    expect(onChange).not.toHaveBeenCalled()

    await user.click(screen.getByRole("radio", { name: "Ask" }))
    expect(onChange).toHaveBeenLastCalledWith("ask")
    expect(onChosen).toHaveBeenCalledTimes(1)

    screen.getByRole("radio", { name: "Code" }).focus()
    await user.keyboard("{ArrowLeft}")
    expect(onChange).toHaveBeenLastCalledWith("ask")
  })
})

describe("InputModeToggle when the shown mode is not the stored one", () => {
  const labels = { ask: "Ask", builder: "Builder", code: "Code" }

  it("reports a click on the shown mode so the choice can be stored", async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    const onChosen = vi.fn()
    render(
      <InputModeToggle
        mode="code"
        modes={["builder", "code", "ask"]}
        labels={labels}
        agentAvailable
        blocked={{ builder: "The builder cannot show this query." }}
        onChange={onChange}
        onChosen={onChosen}
      />
    )
    await user.click(screen.getByRole("radio", { name: "Code" }))
    expect(onChange).toHaveBeenCalledExactlyOnceWith("code")
    expect(onChosen).toHaveBeenCalledTimes(1)
  })
})

describe("draft failures", () => {
  it.each([
    [new DOMException("stop", "AbortError"), { kind: "aborted" }],
    [
      new ApiError(422, "cannot_translate", "No metric matches."),
      { kind: "cannot_translate", reason: "No metric matches." },
    ],
    [new ApiError(500, "internal", "boom"), { kind: "error", text: "boom" }],
    [
      new NetworkError("offline"),
      { kind: "error", text: expect.any(String) as string },
    ],
    [
      new Error("other"),
      { kind: "error", text: "The question could not be sent. Try again." },
    ],
  ])("classifies %s", (error, failure) => {
    expect(draftFailure(error)).toEqual(failure)
  })
})

function Asker({ ran = "" }: { ran?: string }) {
  const [query, setQuery] = useState(ran)
  const [resumed, setResumed] = useState(false)
  const [refused, setRefused] = useState(false)
  const ask = useAsk({
    uid: "prom",
    signal: "metrics",
    range: { from: "now-1h", to: "now" },
    ran,
    typed: query,
    initialQuestion: undefined,
    initialFromQuestion: null,
    onResume: () => setResumed(true),
    onAnswer: (answer) => setQuery(answer.query),
    onCannotTranslate: () => setRefused(true),
  })
  return (
    <>
      <AskField
        value={ask.question}
        onChange={ask.setQuestion}
        onAsk={ask.ask}
        pending={ask.asking}
        onCancel={ask.cancel}
      />
      <output aria-label="query">{query}</output>
      {refused ? <p>refused</p> : null}
      {resumed ? <p>resumed</p> : null}
      <button onClick={() => setQuery("mine")}>type a query</button>
      {ask.answer ? <AskAnswer answer={ask.answer} /> : null}
      {ask.problem ? <AskProblem problem={ask.problem} /> : null}
      <AskedFrom
        question={ask.fromQuestion ?? undefined}
        onWriteAgain={ask.fromQuestion === null ? undefined : ask.askAgain}
      />
    </>
  )
}

const draft = {
  query: "rate(http_requests_total[5m])",
  language: "promql",
  trace_filters: null,
  explanation: "Counts requests per second.",
  warnings: ["Uses a 5m window."],
}

describe("asking for a query", () => {
  it("drafts a query from a question and remembers the question", async () => {
    const api = fakeApi({ ...drafting("/datasources/prom/draft-query", draft) })
    const user = userEvent.setup()
    render(<Asker />)
    const field = screen.getByRole("textbox", { name: "Question" })

    await user.type(field, "  requests per second  {Enter}")
    expect(await screen.findByText("Counts requests per second.")).toBeVisible()
    expect(screen.getByText("Uses a 5m window.")).toBeInTheDocument()
    expect(screen.getByRole("status", { name: "query" })).toHaveTextContent(
      draft.query
    )
    expect(screen.getByText("From: requests per second")).toBeInTheDocument()
    expect(api.requests[0]?.body).toEqual({
      question: "requests per second",
      from: "now-1h",
      to: "now",
      signal: "metrics",
    })
    expect(
      JSON.parse(localStorage.getItem("observebase-prompt-history:u1") ?? "[]")
    ).toEqual(["requests per second"])

    await user.clear(field)
    await user.click(screen.getByRole("button", { name: "Write again" }))
    expect(field).toHaveValue("requests per second")
  })

  it("explains a question that cannot become a query", async () => {
    fakeApi({
      ...drafting(
        "/datasources/prom/draft-query",
        problem(422, "cannot_translate", "Nothing measures that.")
      ),
    })
    const user = userEvent.setup()
    render(<Asker />)
    await user.type(
      screen.getByRole("textbox", { name: "Question" }),
      "why{Enter}"
    )
    expect(
      await screen.findByText("I could not turn that into a query.")
    ).toBeInTheDocument()
    expect(screen.getByText("Nothing measures that.")).toBeInTheDocument()
    expect(screen.getByText("refused")).toBeInTheDocument()
  })

  it("shows other failures as they are", async () => {
    fakeApi({
      ...drafting(
        "/datasources/prom/draft-query",
        problem(500, "internal", "Model down.")
      ),
    })
    const user = userEvent.setup()
    render(<Asker />)
    await user.type(
      screen.getByRole("textbox", { name: "Question" }),
      "why{Enter}"
    )
    expect(await screen.findByText("Model down.")).toBeInTheDocument()
  })

  it("cancels a pending question with Escape, on the server too", async () => {
    const api = fakeApi(
      drafting("/datasources/prom/draft-query", new Promise(() => undefined))
    )
    const user = userEvent.setup()
    render(<Asker />)
    await user.type(
      screen.getByRole("textbox", { name: "Question" }),
      "why{Enter}"
    )
    expect(
      screen.getByRole("button", { name: "Writing query" })
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(api.sent("GET", `/drafts/${draftJobId}`)).toHaveLength(1)
    )

    await user.keyboard("{Escape}")
    expect(screen.getByRole("button", { name: "Write query" })).toBeVisible()
    await waitFor(() =>
      expect(api.sent("DELETE", `/drafts/${draftJobId}`)).toHaveLength(1)
    )
    expect(screen.queryByRole("alert")).not.toBeInTheDocument()
    expect(sessionStorage).toHaveLength(0)
  })

  it("cancels a question whose draft was not queued yet", async () => {
    let queue: (value: Response) => void = () => {}
    const api = fakeApi({
      ...drafting("/datasources/prom/draft-query", draft),
      "POST /datasources/prom/draft-query": () =>
        new Promise<Response>((resolve) => {
          queue = resolve
        }),
    })
    const user = userEvent.setup()
    render(<Asker />)
    await user.type(
      screen.getByRole("textbox", { name: "Question" }),
      "why{Enter}{Escape}"
    )
    await waitFor(() => expect(api.requests).toHaveLength(1))
    expect(api.sent("DELETE", `/drafts/${draftJobId}`)).toHaveLength(0)
    queue(Response.json(draftJob(), { status: 202 }))
    await waitFor(() =>
      expect(api.sent("DELETE", `/drafts/${draftJobId}`)).toHaveLength(1)
    )
    expect(sessionStorage).toHaveLength(0)
  })

  it("ignores an empty question", async () => {
    const api = fakeApi({})
    const user = userEvent.setup()
    render(<Asker />)
    await user.type(
      screen.getByRole("textbox", { name: "Question" }),
      "   {Enter}"
    )
    await user.click(screen.getByRole("button", { name: "Write query" }))
    expect(api.requests).toHaveLength(0)
  })
})

describe("finding a question again after a reload", () => {
  const read = `GET /drafts/${draftJobId}`

  async function askedThenLeft(ran = "") {
    let write: (value: unknown) => void = () => {}
    const written = new Promise<unknown>((resolve) => {
      write = resolve
    })
    const api = fakeApi(drafting("/datasources/prom/draft-query", written))
    const user = userEvent.setup()
    const page = render(<Asker ran={ran} />)
    await user.type(
      screen.getByRole("textbox", { name: "Question" }),
      "requests{Enter}"
    )
    await waitFor(() =>
      expect(api.sent("GET", `/drafts/${draftJobId}`)).toHaveLength(1)
    )
    page.unmount()
    expect(api.sent("DELETE", `/drafts/${draftJobId}`)).toHaveLength(0)
    return { user, finish: () => write(draft) }
  }

  it("shows the question as still being written and then its answer, once", async () => {
    const { finish } = await askedThenLeft()
    let state = draftJob({ request: "requests", state: "running" })
    fakeApi({ [read]: () => Response.json(state) })
    const page = render(<Asker />)
    expect(await screen.findByText("resumed")).toBeInTheDocument()
    expect(screen.getByRole("textbox", { name: "Question" })).toHaveValue(
      "requests"
    )
    expect(screen.getByRole("button", { name: "Writing query" })).toBeVisible()

    finish()
    state = draftJob({
      request: "requests",
      state: "succeeded",
      finished_at: "2026-12-04T10:00:09Z",
      query: draft,
    })
    act(() => draftFinished(draftJobId))
    expect(await screen.findByText("From: requests")).toBeInTheDocument()
    expect(screen.getByRole("status", { name: "query" })).toHaveTextContent(
      draft.query
    )
    expect(sessionStorage).toHaveLength(0)

    page.unmount()
    render(<Asker />)
    expect(screen.getByRole("button", { name: "Write query" })).toBeVisible()
  })

  it("leaves a query the person typed since alone", async () => {
    const { user } = await askedThenLeft()
    let state = draftJob({ request: "requests", state: "running" })
    fakeApi({ [read]: () => Response.json(state) })
    render(<Asker />)
    await screen.findByText("resumed")
    await user.click(screen.getByRole("button", { name: "type a query" }))
    state = draftJob({ state: "succeeded", query: draft })
    act(() => draftFinished(null))
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Write query" })).toBeVisible()
    )
    expect(screen.getByRole("status", { name: "query" })).toHaveTextContent(
      "mine"
    )
  })

  it("does not resume on a page that shows another query", async () => {
    await askedThenLeft("up")
    const api = fakeApi({})
    render(<Asker ran="down" />)
    expect(screen.getByRole("button", { name: "Write query" })).toBeVisible()
    expect(api.requests).toHaveLength(0)
    expect(sessionStorage).toHaveLength(0)
  })

  it("says nothing about a draft that is gone", async () => {
    await askedThenLeft()
    fakeApi({})
    render(<Asker />)
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Write query" })).toBeVisible()
    )
    expect(screen.queryByRole("alert")).not.toBeInTheDocument()
    await waitFor(() => expect(sessionStorage).toHaveLength(0))
  })
})

describe("AskField history", () => {
  function Field() {
    const [value, setValue] = useState("")
    return (
      <AskField
        value={value}
        onChange={setValue}
        onAsk={() => setValue("")}
        pending={false}
        onCancel={() => undefined}
      />
    )
  }

  it("offers recent prompts while empty and steps through them with the arrows", async () => {
    localStorage.setItem(
      "observebase-prompt-history:u1",
      JSON.stringify(["newest", "older"])
    )
    const user = userEvent.setup()
    render(<Field />)
    const field = screen.getByRole<HTMLTextAreaElement>("textbox", {
      name: "Question",
    })

    await user.click(field)
    const recent = screen.getByRole("group", { name: "Recent" })
    expect(recent).toHaveTextContent("newestolder")
    await user.click(screen.getByRole("button", { name: "older" }))
    expect(field).toHaveValue("older")
    expect(
      screen.queryByRole("group", { name: "Recent" })
    ).not.toBeInTheDocument()
    await user.keyboard("{ArrowUp}")
    expect(field).toHaveValue("older")

    await user.clear(field)
    await user.keyboard("{ArrowUp}")
    expect(field).toHaveValue("newest")
    await user.keyboard("{ArrowUp}")
    expect(field).toHaveValue("older")
    await user.keyboard("{ArrowUp}")
    expect(field).toHaveValue("older")
    await user.keyboard("{ArrowDown}")
    expect(field).toHaveValue("newest")
    await user.keyboard("{ArrowDown}")
    expect(field).toHaveValue("")

    await user.type(field, "fresh{Enter}")
    expect(
      JSON.parse(localStorage.getItem("observebase-prompt-history:u1") ?? "")
    ).toEqual(["fresh", "newest", "older"])

    act(() => field.blur())
    expect(
      screen.queryByRole("group", { name: "Recent" })
    ).not.toBeInTheDocument()
  })
})
