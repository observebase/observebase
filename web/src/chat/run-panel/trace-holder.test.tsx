import { useContext, useId, useState } from "react"
import { render, screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { DockPanel } from "@/components/dock/dock-panel"
import { fixture } from "@/test/api-fixtures"
import { screenWidth } from "@/test/screen-width"
import { fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import { OpenLine } from "../run-line"
import { OpenTraceContext } from "./trace-context"
import {
  useIsTraceOpen,
  useReportThread,
  useReportTrace,
  useThreadBehindTrace,
} from "./trace-holder"
import { useTracePanel } from "./use-trace-panel"

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

const answer = fixture(componentSchemas.Finding, {
  id: "f1",
  evidence: [],
  checked: [],
})

const besideAll = { beside: true, foldsSidebar: false, insteadOfThread: false }
const insteadOfThread = { ...besideAll, insteadOfThread: true }

function Thread({ id }: { id: string }) {
  useReportThread(id)
  return <p hidden={useThreadBehindTrace()}>Thread {id}</p>
}

function Page({
  hidden = false,
  place = besideAll,
}: {
  hidden?: boolean
  place?: typeof besideAll
}) {
  const [thread, setThread] = useState<string>()
  const open = useContext(OpenTraceContext)
  const chat = useTracePanel(place, "c1", {
    hidden,
  })
  return (
    <>
      <button onClick={() => chat.openTrace("r1")}>From the chat</button>
      <button
        onClick={() =>
          open(
            { runId: null, answer, summary: null, from: "from discussion" },
            null
          )
        }
      >
        From a comment
      </button>
      <OpenLine traceId="r1" text="Answered in 2 s" onOpen={() => undefined} />
      <button onClick={() => setThread("t1")}>Open thread 1</button>
      <button onClick={() => setThread("t2")}>Open thread 2</button>
      <button onClick={() => setThread(undefined)}>Close the thread</button>
      {thread === undefined ? null : <Thread id={thread} />}
      {chat.tracePanel}
    </>
  )
}

async function show(ui = <Page />) {
  fakeApi({ "GET /runs/r1": problem(404, "not_found") })
  return renderSignedIn(ui, { url: "/one" })
}

const panels = () =>
  screen.queryAllByRole("complementary").map((panel) => {
    const id = panel.getAttribute("aria-labelledby") ?? ""
    return document.getElementById(id)?.textContent
  })

function Reported({ id }: { id: string }) {
  useReportTrace(id, null, besideAll)
  return null
}

function Lit({ id }: { id: string }) {
  return <p>{useIsTraceOpen(id, null) ? `${id} is lit` : `${id} is not lit`}</p>
}

function ThreadPanel() {
  const headingId = useId()
  return (
    <DockPanel
      panelKey="thread"
      labelledBy={headingId}
      size={{ kind: "thread", name: "the thread", initial: 400 }}
      stacked="beside"
      hidden={useThreadBehindTrace()}
    >
      <h2 id={headingId}>Thread</h2>
    </DockPanel>
  )
}

function DiscussionPage() {
  const open = useContext(OpenTraceContext)
  const traceOf = (id: string) => () =>
    open(
      { runId: null, answer: { ...answer, id }, summary: null, from: id },
      null
    )
  return (
    <>
      <button onClick={traceOf("first")}>Trace 1</button>
      <button onClick={traceOf("second")}>Trace 2</button>
      <ThreadPanel />
    </>
  )
}

describe("the trace panel of a page", () => {
  it("opens a second trace while the first one covers the thread", async () => {
    vi.stubGlobal("innerWidth", 1220)
    screenWidth(1220)
    const { user } = await show(<DiscussionPage />)
    await user.click(screen.getByText("Trace 1"))
    await waitFor(() => expect(panels()).toEqual(["Answer: first"]))
    await user.click(screen.getByText("Trace 2"))
    await waitFor(() => expect(panels()).toEqual(["Answer: second"]))
  })

  it("keeps the line of a new trace lit when the old panel leaves after it opened", () => {
    const panel = (ids: string[]) => (
      <>
        {ids.map((id) => (
          <Reported key={id} id={id} />
        ))}
        <Lit id="new" />
      </>
    )
    const { rerender } = render(panel(["old"]))
    rerender(panel(["old", "new"]))
    rerender(panel(["new"]))
    expect(screen.getByText("new is lit")).toBeInTheDocument()
  })

  it("closes the one that is open when another opens", async () => {
    const { user } = await show()
    await user.click(screen.getByText("From a comment"))
    await waitFor(() => expect(panels()).toEqual(["Answer: from discussion"]))
    await user.click(screen.getByText("From the chat"))
    await waitFor(() => expect(panels()).toEqual(["Run: from chat"]))
    await user.click(screen.getByText("From a comment"))
    await waitFor(() => expect(panels()).toEqual(["Answer: from discussion"]))
  })

  it("stays closed when the person comes back to the page", async () => {
    const { user, router } = await show()
    await user.click(screen.getByText("From a comment"))
    await waitFor(() => expect(panels()).toEqual(["Answer: from discussion"]))
    await router.navigate({ to: "/two" as never })
    await waitFor(() => expect(panels()).toEqual([]))
    await router.navigate({ to: "/one" as never })
    await waitFor(() => expect(router.state.location.pathname).toBe("/one"))
    expect(panels()).toEqual([])
  })

  it("is not shown while its chat is hidden", async () => {
    const { user } = await show(<Page hidden />)
    await user.click(screen.getByText("From the chat"))
    expect(panels()).toEqual([])
  })

  it("lights the line of the open trace and goes back to it from the title", async () => {
    const { user } = await show()
    const line = screen.getByRole("button", { name: "Answered in 2 s" })
    expect(line).not.toHaveAttribute("aria-current")
    await user.click(screen.getByText("From the chat"))
    expect(line).toHaveAttribute("aria-current", "true")
    await user.click(await screen.findByRole("button", { name: "from chat" }))
    await waitFor(() => expect(line).toHaveFocus())
    await user.click(screen.getByRole("button", { name: "Close" }))
    expect(line).not.toHaveAttribute("aria-current")
  })

  it("keeps the trace and the thread when both fit", async () => {
    const { user } = await show()
    await user.click(screen.getByText("From the chat"))
    await user.click(screen.getByText("Open thread 1"))
    expect(panels()).toEqual(["Run: from chat"])
    expect(screen.getByText("Thread t1")).toBeVisible()
  })

  it("shows whichever opened last when only one fits", async () => {
    const { user } = await show(<Page place={insteadOfThread} />)
    await user.click(screen.getByText("Open thread 1"))
    await user.click(screen.getByText("From the chat"))
    expect(panels()).toEqual(["Run: from chat"])
    expect(screen.getByText("Thread t1")).not.toBeVisible()
    await user.click(screen.getByText("Open thread 2"))
    expect(panels()).toEqual([])
    expect(screen.getByText("Thread t2")).toBeVisible()
  })
})
