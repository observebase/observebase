import { act, screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { FakeEventSource } from "@/test/fake-event-source"
import { must } from "@/test/must"
import { ada, asRole, problem, renderApp, type Routes } from "@/test/web-app"

import type { ActionRequest } from "./queries"

const id = "0a1b2c3d-0000-4000-8000-0000000000a1"
const path = `/action-requests/${id}`
const callArguments = '{\n  "deployment": "cart",\n  "replicas": 3\n}'

const requestedBy = {
  kind: "user" as const,
  id: "0a1b2c3d-0000-4000-8000-0000000000d1",
  name: "Grace Hopper",
  origin: "web" as const,
  client: null,
  run_id: "0a1b2c3d-0000-4000-8000-0000000000e1",
  label: "Observer",
  acting_for: {
    kind: "user" as const,
    id: "0a1b2c3d-0000-4000-8000-0000000000d1",
    name: "Grace Hopper",
  },
  agent: { kind: "builtin" as const, name: "Observer" },
}

function request(patch: Partial<ActionRequest> = {}) {
  return fixture(componentSchemas.ActionRequest, {
    id,
    state: "waiting",
    source: { uid: "ops", name: "Cluster tools", host: "ops.example.com" },
    tool: "scale_deployment",
    destructive: false,
    arguments: callArguments,
    digest: "d1",
    reason: "Carts time out <b>now</b>",
    requested_by: requestedBy,
    created_at: "2026-12-10T10:00:00Z",
    expires_at: "2026-12-10T11:00:00Z",
    approvals: [],
    approval_rules: [],
    decided_by: null,
    decided_at: null,
    finished_at: null,
    failure: null,
    result: null,
    allowed_actions: ["approve", "reject"],
    ...patch,
  })
}

const decided = {
  decided_by: { id: ada.id, name: ada.name },
  decided_at: "2026-12-10T10:01:00Z",
  allowed_actions: [],
}

function open(shown: unknown, routes: Routes = {}, role = asRole("editor")) {
  return renderApp(path, {
    principal: role,
    routes: { [`GET ${path}`]: shown, ...routes },
  })
}

describe("Action request page", () => {
  it("shows who approved and what is still missing", async () => {
    const { user, calls } = open(
      request({
        approvals: [
          { id: ada.id, name: "Ada", approved_at: "2026-12-10T10:01:00Z" },
        ],
        approval_rules: [
          {
            approvers: 2,
            approved: 1,
            user_groups: ["SRE"],
            not_requester: true,
          },
        ],
      }),
      { [`POST ${path}/approve`]: request() }
    )
    expect(
      await screen.findByText(
        "1 of 2 approvals from the user group SRE, not from the user who asked"
      )
    ).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Approve" }))
    await waitFor(() =>
      expect(calls("POST", `${path}/approve`)).toHaveLength(1)
    )
  })

  it("says when the server marks the tool as destructive", async () => {
    open(request({ destructive: true }))
    expect(
      await screen.findByText(/marks this tool as destructive/)
    ).toBeVisible()
  })

  it("shows the exact arguments, the tool, the server and the agent's reason as text", async () => {
    open(request())
    const shown = await screen.findByRole("region", { name: "Arguments" })
    expect(shown.textContent).toBe(callArguments)
    expect(within(shown).getByText(/"deployment"/)).toHaveAttribute(
      "dir",
      "ltr"
    )
    expect(
      screen.getByRole("heading", { name: "scale_deployment" })
    ).toBeInTheDocument()
    expect(
      screen.getByText("On Cluster tools, ops.example.com")
    ).toBeInTheDocument()
    expect(screen.getByText("Carts time out <b>now</b>")).toBeInTheDocument()
    expect(screen.getByText("Waiting for approval")).toBeInTheDocument()
  })

  it("approves the call it shows by its digest, then shows the answer as text", async () => {
    let current = request()
    const { user, calls } = open(() => current, {
      [`POST ${path}/approve`]: () => {
        current = request({
          ...decided,
          state: "succeeded",
          result: "<img src=x> scaled",
          result_truncated: true,
        })
        return current
      },
    })
    await user.click(
      await screen.findByRole("button", { name: "Approve and run" })
    )
    const answer = await screen.findByRole("region", {
      name: "Answer of the server",
    })
    expect(answer.textContent).toBe("<img src=x> scaled")
    expect(answer.querySelector("img")).toBeNull()
    expect(screen.getByText(/Only its start is kept/)).toBeInTheDocument()
    expect(screen.getByText(/Approved by Ada Lovelace/)).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Approve and run" })).toBeNull()
    expect(calls("POST", `${path}/approve`).map((call) => call.body)).toEqual([
      { digest: "d1" },
    ])
  })

  it("rejects the call without running it", async () => {
    let current = request()
    const { user, calls } = open(() => current, {
      [`POST ${path}/reject`]: () => {
        current = request({ ...decided, state: "rejected" })
        return current
      },
    })
    await user.click(await screen.findByRole("button", { name: "Reject" }))
    expect(
      await screen.findByText(/Rejected by Ada Lovelace/)
    ).toBeInTheDocument()
    expect(
      screen.getByText("Nothing was sent to the server.")
    ).toBeInTheDocument()
    expect(calls("POST", `${path}/approve`)).toHaveLength(0)
  })

  it.each([
    ["action_changed", /not the one you were shown/],
    ["action_stale", /The source or the tool changed/],
  ])("says why an approval was refused with %s", async (code, text) => {
    const { user } = open(request(), {
      [`POST ${path}/approve`]: () => problem(409, code),
    })
    await user.click(
      await screen.findByRole("button", { name: "Approve and run" })
    )
    expect(await screen.findByText(text)).toBeInTheDocument()
  })

  it("lets a user who may only reject do just that", async () => {
    open(request({ allowed_actions: ["reject"] }), {}, asRole("viewer"))
    expect(
      await screen.findByRole("button", { name: "Reject" })
    ).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Approve and run" })).toBeNull()
    expect(screen.getByText(/can approve it/)).toBeInTheDocument()
  })

  it.each([
    [{ state: "unknown" as const, failure: "timeout" }, /may have run/],
    [
      { state: "failed" as const, failure: "tool_error" },
      "The server answered that the call failed.",
    ],
    [
      { state: "failed" as const, failure: "unauthorized" },
      "The server refused the secret.",
    ],
    [{ state: "failed" as const, failure: null }, "The call failed."],
    [{ state: "running" as const }, /being sent once/],
    [{ state: "expired" as const }, "Nothing was sent to the server."],
  ])("explains %o", async (patch, text) => {
    open(request({ ...decided, ...patch }))
    expect(await screen.findByText(text)).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Reject" })).toBeNull()
  })

  it("answers a request the user cannot see like one that does not exist", async () => {
    open(() => problem(404, "not_found"))
    expect(
      await screen.findByText("Action request not found")
    ).toBeInTheDocument()
  })
})

describe("Action requests page", () => {
  const list = (requests: unknown[], total = requests.length) =>
    fixture(componentSchemas.ActionRequestList, {
      action_requests: requests as ActionRequest[],
      next_cursor: null,
      total_count: total,
    })

  it("lists what waits, then every request, a page at a time", async () => {
    const { user, router } = renderApp("/action-requests", {
      principal: asRole("editor"),
      routes: {
        "GET /action-requests": (sent: { search: URLSearchParams }) =>
          sent.search.get("state") === "waiting"
            ? list([request()])
            : sent.search.get("offset") === "0"
              ? list([request({ tool: "restart_pod" })], 51)
              : list(
                  [
                    request({
                      id: "0a1b2c3d-0000-4000-8000-0000000000a2",
                      tool: "drain_node",
                      state: "failed",
                    }),
                  ],
                  51
                ),
      },
    })
    expect(
      await screen.findByRole("link", { name: "scale_deployment" })
    ).toHaveAttribute("href", path)
    await user.click(screen.getByRole("tab", { name: "All" }))
    expect(
      await screen.findByRole("link", { name: "restart_pod" })
    ).toBeInTheDocument()
    expect(screen.getByText("1-50 of 51 requests")).toBeInTheDocument()
    await user.click(screen.getByRole("link", { name: "Next page" }))
    expect(
      await screen.findByRole("link", { name: "drain_node" })
    ).toBeInTheDocument()
    expect(router.state.location.searchStr).toBe("?state=all&page=2")
    expect(screen.queryByRole("link", { name: "restart_pod" })).toBeNull()
  })

  it("says so when nothing waits", async () => {
    renderApp("/action-requests", {
      routes: { "GET /action-requests": list([]) },
    })
    expect(
      await screen.findByText("Nothing waits for approval")
    ).toBeInTheDocument()
  })

  it("reads the list again when a request changes", async () => {
    const { calls } = renderApp("/action-requests", {
      routes: { "GET /action-requests": list([request()]) },
    })
    await screen.findByRole("link", { name: "scale_deployment" })
    const before = calls("GET", "/action-requests").length
    const stream = must(
      FakeEventSource.open().find((source) => source.url.endsWith("/stream"))
    )
    act(() => {
      stream.emit("ready")
      stream.emit(
        "activity",
        fixture(componentSchemas.ActivityEvent, {
          seq: 3,
          type: "action_request.expired",
          target: { kind: "action_request", id },
          actor: requestedBy,
        })
      )
    })
    await waitFor(() =>
      expect(calls("GET", "/action-requests").length).toBeGreaterThan(before)
    )
  })
})
