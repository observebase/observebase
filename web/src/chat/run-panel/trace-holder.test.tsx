import { useContext, useState } from "react"
import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import { OpenLine } from "../run-line"
import { OpenTraceContext } from "./trace-context"
import { useThreadBehindTrace } from "./trace-holder"
import { useTracePanel } from "./use-trace-panel"

const answer = fixture(componentSchemas.Finding, {
  id: "f1",
  evidence: [],
  checked: [],
})

const besideAll = { beside: true, foldsSidebar: false, insteadOfThread: false }
const insteadOfThread = { ...besideAll, insteadOfThread: true }

function Thread({ id }: { id: string }) {
  return <p hidden={useThreadBehindTrace(id)}>Thread {id}</p>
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
          open({ runId: null, answer, summary: null, from: "from discussion" })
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

describe("the trace panel of a page", () => {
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
