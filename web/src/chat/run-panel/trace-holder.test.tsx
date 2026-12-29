import { useContext } from "react"
import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import { OpenTraceContext } from "./trace-context"
import { useTracePanel } from "./use-trace-panel"

const answer = fixture(componentSchemas.Finding, {
  id: "f1",
  evidence: [],
  checked: [],
})

function Page({ hidden = false }: { hidden?: boolean }) {
  const open = useContext(OpenTraceContext)
  const chat = useTracePanel({ beside: true, foldsSidebar: false }, "c1", {
    hidden,
  })
  return (
    <>
      <button onClick={() => chat.openTrace("r1")}>From the chat</button>
      <button onClick={() => open({ runId: null, answer, summary: null })}>
        From a comment
      </button>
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
    await waitFor(() => expect(panels()).toEqual(["Answer"]))
    await user.click(screen.getByText("From the chat"))
    await waitFor(() => expect(panels()).toEqual(["Run"]))
    await user.click(screen.getByText("From a comment"))
    await waitFor(() => expect(panels()).toEqual(["Answer"]))
  })

  it("stays closed when the person comes back to the page", async () => {
    const { user, router } = await show()
    await user.click(screen.getByText("From a comment"))
    await waitFor(() => expect(panels()).toEqual(["Answer"]))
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
})
