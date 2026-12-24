import { screen } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { renderAuthed } from "@/test/authed-render"
import { serveApi } from "@/test/api-routes"

import { ThreadLinkCards } from "./thread-link-card"

vi.mock("@/lib/workspace-base", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/workspace-base")>()),
  base: "/w/acme",
}))

const threadId = "0a1b2c3d-0000-4000-8000-0000000000e1"
const elsewhere = "0a1b2c3d-0000-4000-8000-0000000000e3"

describe("thread link cards under a workspace base", () => {
  it("links to the workspace's own address and skips a link into another workspace", async () => {
    const { sent } = serveApi({
      "GET /w/acme/api/v1/objects/thread/card": (request: Request) => ({
        kind: "thread",
        id: new URL(request.url).searchParams.get("id"),
        parent_id: null,
        title: "Latency doubled at 14:10",
        text: "",
        links: [],
        state: { name: "open", allowed_actions: [] },
      }),
    })
    renderAuthed(
      <ThreadLinkCards
        body={`${window.location.origin}/w/acme/dashboards/d1?thread=${threadId} and ${window.location.origin}/w/other/dashboards/d1?thread=${elsewhere}`}
      />
    )
    const card = await screen.findByRole("link", {
      name: /Latency doubled at 14:10/,
    })
    expect(card).toHaveAttribute(
      "href",
      `/w/acme/dashboards/d1?thread=${threadId}`
    )
    expect(screen.getAllByRole("link")).toHaveLength(1)
    expect(
      sent.filter((call) => call.path === "/w/acme/api/v1/objects/thread/card")
    ).toHaveLength(1)
  })
})
