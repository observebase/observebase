import { RouterContextProvider } from "@tanstack/react-router"
import { render, screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { must } from "@/test/must"
import { request, routes } from "@/test/thread-fixtures"
import { renderApp } from "@/test/web-app"

import { useOpenRun } from "./use-open-run"

function runWithSteps(patch: Parameters<typeof request>[0] = {}) {
  const base = request()
  return request({
    started_at: "2026-12-09T13:52:00Z",
    finished_at: "2026-12-09T13:54:00Z",
    steps: [
      fixture(componentSchemas.AgentStep, {
        tool: "list_datasources",
        message: "Listed datasources",
        status: "ok",
        duration_ms: 400,
      }),
      fixture(componentSchemas.AgentStep, {
        tool: "query_range",
        source: "Prometheus",
        message: "Queried checkout 5xx rate by route",
        status: "ok",
        duration_ms: 2100,
        query: fixture(componentSchemas.AgentStepQuery, {
          datasource_name: "Prometheus",
          text: "sum(rate(http_requests_total[5m]))",
          points: 31,
          evidence_id: "evidence-1",
        }),
      }),
      fixture(componentSchemas.AgentStep, {
        tool: "query_range",
        message: "Query timed out",
        status: "error",
        duration_ms: 38_000,
      }),
    ],
    finding: {
      ...must(base.finding),
      claims: [
        {
          text: "payment started timing out at 13:42",
          figures: [],
          evidence: ["evidence-1"],
          inferred: false,
        },
      ],
    },
    ...patch,
  })
}

function openRun(run = runWithSteps()) {
  return renderApp("/chats/c1?run=r1", { routes: routes(run) })
}

describe("the Run panel", () => {
  it("shows the run, its summary and every step", async () => {
    openRun()
    expect(await screen.findByRole("heading", { name: /^Run:/ })).toBeVisible()
    expect(
      await screen.findByText("Investigation by Observer, 13:52 to 13:54")
    ).toBeVisible()
    expect(screen.getByRole("tab", { name: /^Trace/ })).toHaveTextContent("3")
    expect(screen.getByRole("tab", { name: /^Evidence/ })).toHaveTextContent(
      "1"
    )
    const summary = screen.getByLabelText("Run summary")
    expect(summary).toHaveTextContent("3 steps")
    const steps = within(screen.getByRole("list", { name: "Steps" }))
    expect(steps.getAllByRole("listitem")).toHaveLength(3)
    expect(steps.getByText("Prometheus · 31 points · evidence 1")).toBeVisible()
    expect(steps.getByText("2.1 s")).toBeVisible()
    expect(steps.getByText("38 s")).toBeVisible()
    expect(
      steps.getByRole("button", { name: /Failed Query timed out/ })
    ).toBeVisible()
  })

  it("expands a step to its tool, source, phase, query and result", async () => {
    const { user } = openRun()
    const row = await screen.findByRole("button", {
      name: /Queried checkout 5xx rate by route/,
    })
    expect(row).toHaveAttribute("aria-expanded", "false")
    await user.click(row)
    expect(row).toHaveAttribute("aria-expanded", "true")
    expect(screen.getByText("sum(rate(http_requests_total[5m]))")).toBeVisible()
    expect(screen.getByRole("button", { name: "Copy query" })).toBeVisible()
    expect(screen.getByText("Returned")).toBeVisible()
    await user.click(row)
    expect(row).toHaveAttribute("aria-expanded", "false")
    expect(screen.queryByText("sum(rate(http_requests_total[5m]))")).toBeNull()
  })

  it("expands a step to its input and output as plain text", async () => {
    const steps = runWithSteps().steps.map((step, index) =>
      index === 1
        ? {
            ...step,
            input: '{"query":"<b>up</b>"}',
            output: '{"series":3}',
            output_truncated: true,
          }
        : step
    )
    const { user } = openRun(runWithSteps({ steps }))
    await user.click(
      await screen.findByRole("button", {
        name: /Queried checkout 5xx rate by route/,
      })
    )
    expect(screen.getByLabelText("Input")).toHaveTextContent(
      '{ "query": "<b>up</b>" }'
    )
    expect(screen.getByLabelText("Input").querySelector("b")).toBeNull()
    expect(screen.getByLabelText("Output")).toHaveTextContent('{"series":3}')
    expect(screen.getByRole("button", { name: "Copy input" })).toBeVisible()
    expect(screen.getByRole("button", { name: "Copy output" })).toBeVisible()
    expect(screen.getAllByText("Cut at 4 KB")).toHaveLength(1)
  })

  it("nests the reads of one program under a Ran code row that expands", async () => {
    const program = "0b5c8a52-3f1e-4c7a-9d2b-6e8f1a2b3c4d"
    const steps = runWithSteps().steps.map((step, index) =>
      index === 0
        ? step
        : {
            ...step,
            code_run: program,
            at: "2026-12-09T13:53:00Z",
            ...(index === 1 ? { input: '{"query":"up"}' } : {}),
          }
    )
    const { user } = openRun(runWithSteps({ steps }))
    const list = await screen.findByRole("list", { name: "Steps" })
    const group = within(list).getByRole("button", { name: /Ran code/ })
    expect(group).toHaveAttribute("aria-expanded", "false")
    expect(group).toHaveTextContent("run_code · 2 reads · 1 failed")
    expect(group).toHaveTextContent("38 s")
    expect(within(group).getByText("Failed")).toBeInTheDocument()
    expect(screen.queryByText("Queried checkout 5xx rate by route")).toBeNull()

    await user.click(group)
    expect(group).toHaveAttribute("aria-expanded", "true")
    const reads = screen.getByRole("list", { name: "Reads this code made" })
    expect(within(reads).getAllByRole("listitem")).toHaveLength(2)
    const read = within(reads).getByRole("button", {
      name: /Queried checkout 5xx rate by route/,
    })
    expect(read).toHaveTextContent("2")
    await user.click(read)
    expect(screen.getByLabelText("Input")).toHaveTextContent(
      '{ "query": "up" }'
    )

    await user.click(group)
    expect(group).toHaveAttribute("aria-expanded", "false")
    expect(
      screen.queryByRole("list", { name: "Reads this code made" })
    ).toBeNull()
    await user.click(group)
    expect(
      screen.getByRole("button", { name: /Queried checkout 5xx rate by route/ })
    ).toHaveAttribute("aria-expanded", "false")
  })

  it("opens the program's group when evidence leads back to one of its reads", async () => {
    const program = "0b5c8a52-3f1e-4c7a-9d2b-6e8f1a2b3c4d"
    const steps = runWithSteps().steps.map((step, index) =>
      index === 0 ? step : { ...step, code_run: program }
    )
    const { user } = openRun(runWithSteps({ steps }))
    await user.click(await screen.findByRole("tab", { name: /^Evidence/ }))
    await user.click(
      await screen.findByRole("button", {
        name: "From step 2: Queried checkout 5xx rate by route",
      })
    )
    expect(
      await screen.findByRole("button", { name: /Ran code/ })
    ).toHaveAttribute("aria-expanded", "true")
    expect(
      screen.getByRole("button", { name: /Queried checkout 5xx rate by route/ })
    ).toHaveAttribute("aria-expanded", "true")
  })

  it("moves from a step to the evidence it produced and back", async () => {
    const { user } = openRun()
    await user.click(
      await screen.findByRole("button", {
        name: /Queried checkout 5xx rate by route/,
      })
    )
    await user.click(
      screen.getByRole("button", { name: "Cited as evidence 1" })
    )
    const item = (await screen.findByText("payment request timeouts")).closest(
      "li"
    )
    expect(item).toHaveAttribute("aria-current", "true")
    const back = screen.getByRole("button", {
      name: "From step 2: Queried checkout 5xx rate by route",
    })
    await user.click(back)
    const row = await screen.findByRole("button", {
      name: /Queried checkout 5xx rate by route/,
    })
    expect(row).toHaveAttribute("aria-expanded", "true")
  })

  it("lists the hypotheses an investigation kept, and no tab without them", async () => {
    const { user } = openRun(
      runWithSteps({
        usage: fixture(componentSchemas.AgentUsage, {
          hypotheses: [
            fixture(componentSchemas.AgentHypothesis, {
              id: "h1",
              text: "The payment deploy slowed checkout",
              status: "supported",
            }),
            fixture(componentSchemas.AgentHypothesis, {
              id: "h2",
              text: "The cart cache went cold",
              status: "ruled_out",
            }),
          ],
        }),
      })
    )
    await user.click(await screen.findByRole("tab", { name: /^Hypotheses/ }))
    const ledger = within(
      await screen.findByRole("list", { name: "Hypothesis ledger" })
    )
    expect(ledger.getByText("The payment deploy slowed checkout")).toBeVisible()
    expect(ledger.getByText("The cart cache went cold")).toHaveClass(
      "line-through"
    )
  })

  it("shows no Hypotheses tab for a run that kept none", async () => {
    openRun()
    await screen.findByRole("tab", { name: /^Trace/ })
    expect(screen.queryByRole("tab", { name: /^Hypotheses/ })).toBeNull()
  })

  it("shows evidence that no recorded step produced", async () => {
    const { user } = openRun(runWithSteps({ steps: [] }))
    await user.click(await screen.findByRole("tab", { name: /^Evidence/ }))
    expect(await screen.findByText("payment request timeouts")).toBeVisible()
    expect(screen.queryByRole("button", { name: /^From step/ })).toBeNull()
  })

  it("shows a Working row with the live text while the run works", async () => {
    openRun(
      runWithSteps({
        state: "running",
        status: "running",
        finished_at: null,
        live_text: "Comparing the deploy window",
      })
    )
    const steps = await screen.findByRole("list", { name: "Steps" })
    const working = await within(steps).findByRole("status")
    expect(working).toHaveTextContent("Working")
    expect(working).toHaveTextContent("Comparing the deploy window")
    expect(screen.getByLabelText("Run summary")).toHaveTextContent("Working")
  })

  it("closes by removing the run from the address", async () => {
    const { user, router } = openRun()
    await user.click(await screen.findByRole("button", { name: "Close" }))
    await waitFor(() => expect(router.state.location.search).toEqual({}))
    expect(screen.queryByRole("heading", { name: /^Run:/ })).toBeNull()
    expect(router.state.location.pathname).toBe("/chats/c1")
  })

  it("hides the thread pane while a run is open", async () => {
    renderApp("/chats/c1/t/m1?run=r1", { routes: routes(runWithSteps()) })
    expect(await screen.findByRole("heading", { name: /^Run:/ })).toBeVisible()
    expect(screen.queryByRole("heading", { name: "Thread" })).toBeNull()
  })

  it("opens from the hook over the thread when only one of them fits", async () => {
    function Opener() {
      const open = useOpenRun()
      return (
        <button type="button" onClick={() => open("r1")}>
          Open the run
        </button>
      )
    }
    const { user, router } = renderApp("/chats/c1/t/m1", {
      routes: routes(runWithSteps()),
    })
    expect(await screen.findByRole("heading", { name: "Thread" })).toBeVisible()
    render(
      <RouterContextProvider router={router}>
        <Opener />
      </RouterContextProvider>
    )
    await user.click(screen.getByRole("button", { name: "Open the run" }))
    expect(await screen.findByRole("heading", { name: /^Run:/ })).toBeVisible()
    expect(router.state.location.pathname).toBe("/chats/c1/t/m1")
    expect(router.state.location.search).toEqual({ run: "r1" })
    expect(screen.queryByRole("heading", { name: "Thread" })).toBeNull()
  })
})
