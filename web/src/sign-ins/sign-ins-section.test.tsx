import { screen, within } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, describe, expect, it } from "vitest"

import { problem, renderApp, type Routes } from "@/test/web-app"

type SignIn = { id: string; current: boolean }

const times = {
  created_at: "2026-12-30T10:00:00Z",
  expires_at: "2027-01-06T10:00:00Z",
}

function browser(id: string, current = false) {
  return { id, current, ...times }
}

function commandLine(id: string, label: string | null) {
  return { id, label, access: "read", current: false, ...times }
}

function open(routes: Routes) {
  return renderApp("/preferences", {
    routes: {
      "GET /me/sessions": { sessions: [browser("b1", true)] },
      "GET /me/cli-sessions": { sessions: [] },
      ...routes,
    },
  })
}

async function card(name: string) {
  return within(await screen.findByRole("region", { name }))
}

afterEach(() => {
  toast.dismiss()
})

describe("where you're signed in", () => {
  it("signs out another browser and offers nothing for this one", async () => {
    let browsers: SignIn[] = [browser("b1", true), browser("b2")]
    const { user } = open({
      "GET /me/sessions": () => ({ sessions: browsers }),
      "DELETE /me/sessions/b2": () => {
        browsers = browsers.filter((one) => one.id !== "b2")
        return null
      },
    })
    const shown = await card("Browsers")
    expect(await shown.findByText("This browser")).toBeVisible()
    const buttons = shown.getAllByRole("button")
    expect(buttons).toHaveLength(1)
    await user.click(buttons[0] as HTMLElement)
    expect(await screen.findByText("Signed out")).toBeVisible()
    expect(shown.queryByText("Another browser")).not.toBeInTheDocument()
    expect(shown.getByRole("list")).toHaveFocus()
  })

  it("signs out all other browsers at once", async () => {
    let browsers: SignIn[] = [browser("b1", true), browser("b2"), browser("b3")]
    const { user } = open({
      "GET /me/sessions": () => ({ sessions: browsers }),
      "DELETE /me/sessions": () => {
        browsers = browsers.filter((one) => one.current)
        return { ended: 2 }
      },
    })
    const shown = await card("Browsers")
    await user.click(
      await shown.findByRole("button", { name: "Sign out all others" })
    )
    expect(await screen.findByText("Signed out")).toBeVisible()
    expect(shown.queryByRole("button")).not.toBeInTheDocument()
  })

  it("signs out a computer, also when its sign-in already ended", async () => {
    let computers = [commandLine("c1", "laptop"), commandLine("c2", null)]
    const { user } = open({
      "GET /me/cli-sessions": () => ({ sessions: computers }),
      "DELETE /me/cli-sessions/c1": () => {
        computers = computers.filter((one) => one.id !== "c1")
        return problem(404, "not_found")
      },
    })
    const shown = await card("Command line")
    expect(await shown.findByText("Unnamed computer")).toBeVisible()
    await user.click(
      shown.getByRole("button", { name: /^Sign out laptop, signed in/ })
    )
    expect(await screen.findByText("Signed out")).toBeVisible()
    expect(shown.queryByText("laptop")).not.toBeInTheDocument()
  })

  it("keeps a sign-in that could not be ended and says so", async () => {
    const { user } = open({
      "GET /me/cli-sessions": { sessions: [commandLine("c1", "laptop")] },
      "DELETE /me/cli-sessions/c1": problem(500, "internal", "Store down"),
    })
    const shown = await card("Command line")
    await user.click(await shown.findByRole("button", { name: /laptop/ }))
    expect(await screen.findByText(/Store down|Could not/)).toBeVisible()
    expect(shown.getByText("laptop")).toBeVisible()
  })
})
