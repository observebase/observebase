import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  vi,
  type Mock,
} from "vitest"

import { completing, fixture } from "@/test/api-fixtures"

import {
  api,
  apiFor,
  setRoleRefusedHandler,
  setUnauthorizedHandler,
} from "./client"
import { ApiError, NetworkError, unwrap } from "./errors"
import { instanceQuery } from "./instance"
import { componentSchemas } from "./schema.zod.gen"
import { withApiSchemas } from "./schemas"

const instance = fixture(componentSchemas.Instance, {
  public_url: "https://observebase.example.com",
  version: "1.2.3",
})

let respond: (request: Request) => Response | Promise<Response>
let onUnauthorized: Mock<() => void>
let onRoleRefused: Mock<() => void>

beforeEach(() => {
  respond = () => Response.json(instance)
  vi.stubGlobal(
    "fetch",
    completing((request: Request) => respond(request))
  )
  onUnauthorized = vi.fn<() => void>()
  onRoleRefused = vi.fn<() => void>()
  setUnauthorizedHandler(onUnauthorized)
  setRoleRefusedHandler(onRoleRefused)
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

async function getInstance() {
  return unwrap(await api.GET("/instance"))
}

describe("api client", () => {
  it("returns a body that matches the API document", async () => {
    await expect(getInstance()).resolves.toEqual(instance)
  })

  it("sends same-origin JSON requests under /api/v1", async () => {
    let seen: Request | undefined
    respond = (request) => {
      seen = request
      return Response.json(instance)
    }
    await getInstance()
    expect(new URL(seen?.url ?? "").pathname).toBe("/api/v1/instance")
    expect(seen?.headers.get("accept")).toBe("application/json")
    expect(seen?.credentials).toBe("same-origin")
  })

  it("sends a workspace's requests under its base", async () => {
    let seen: Request | undefined
    respond = (request) => {
      seen = request
      return Response.json(instance)
    }
    unwrap(await apiFor("/w/payments").GET("/instance"))
    expect(new URL(seen?.url ?? "").pathname).toBe(
      "/w/payments/api/v1/instance"
    )
  })

  it("turns an error body into an ApiError with its code and message", async () => {
    respond = () =>
      Response.json(
        { error: "folder not found", code: "not_found" },
        { status: 404 }
      )
    const error = await getInstance().catch((caught: unknown) => caught)
    expect(error).toBeInstanceOf(ApiError)
    expect(error).toMatchObject({
      status: 404,
      code: "not_found",
      message: "folder not found",
    })
  })

  it("ends the session on a 401 the server challenges", async () => {
    respond = () =>
      Response.json(
        { error: "sign in", code: "unauthorized" },
        {
          status: 401,
          headers: { "WWW-Authenticate": 'Bearer realm="observebase"' },
        }
      )
    await expect(getInstance()).rejects.toMatchObject({
      status: 401,
      code: "unauthorized",
    })
    expect(onUnauthorized).toHaveBeenCalledOnce()
    expect(onRoleRefused).not.toHaveBeenCalled()
  })

  it("reports a role refusal with the role it needs", async () => {
    respond = () =>
      Response.json(
        {
          error: "You cannot do this",
          code: "forbidden_role",
          needed_role: "editor",
        },
        { status: 403 }
      )
    await expect(getInstance()).rejects.toMatchObject({
      status: 403,
      code: "forbidden_role",
      message: "You cannot do this; it needs the Editor role",
    })
    expect(onRoleRefused).toHaveBeenCalledOnce()
    expect(onUnauthorized).not.toHaveBeenCalled()
  })

  it("does not treat another 403 as a role refusal", async () => {
    respond = () =>
      Response.json({ error: "no access", code: "forbidden" }, { status: 403 })
    await expect(getInstance()).rejects.toMatchObject({ code: "forbidden" })
    respond = () => new Response("denied", { status: 403 })
    await expect(getInstance()).rejects.toMatchObject({
      code: "unknown",
      message: "Request failed (403)",
    })
    expect(onRoleRefused).not.toHaveBeenCalled()
  })

  it("throws a NetworkError when the server cannot be reached", async () => {
    respond = () => {
      throw new TypeError("Failed to fetch")
    }
    const error = await getInstance().catch((caught: unknown) => caught)
    expect(error).toBeInstanceOf(NetworkError)
  })

  it("passes on any other fetch failure", async () => {
    respond = () => {
      throw new RangeError("odd")
    }
    await expect(getInstance()).rejects.toBeInstanceOf(RangeError)
  })

  it("refuses a success body that does not match the document, naming the route and not the data", async () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {})
    respond = () => Response.json({ ...instance, version: 42 })
    const error = await getInstance().catch((caught: unknown) => caught)
    expect(error).toMatchObject({
      code: "unexpected_response",
      message: "Unexpected response from GET /instance",
    })
    expect(JSON.stringify(warn.mock.calls)).not.toContain(
      "observebase.example.com"
    )
  })

  it.each([
    ["a body that is not JSON", () => new Response("<html>", { status: 200 })],
    ["an empty body", () => new Response("", { status: 200 })],
    ["an undocumented status", () => Response.json(instance, { status: 202 })],
  ])("refuses %s", async (_, response) => {
    vi.spyOn(console, "warn").mockImplementation(() => {})
    respond = response
    await expect(getInstance()).rejects.toMatchObject({
      code: "unexpected_response",
    })
  })

  it("passes through members the document does not declare and reports them in development", async () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {})
    respond = () => Response.json({ ...instance, added_later: true })
    await expect(getInstance()).resolves.toMatchObject({ added_later: true })
    expect(warn).toHaveBeenCalledWith(
      "Unexpected response from GET /instance (200)",
      ["(body): unrecognized_keys added_later"]
    )
  })

  it("reports an error body of the wrong shape but still throws its ApiError", async () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {})
    respond = () =>
      Response.json(
        { error: "boom", code: "internal", extra: 1 },
        { status: 500 }
      )
    await expect(getInstance()).rejects.toMatchObject({
      status: 500,
      code: "internal",
    })
    expect(warn).toHaveBeenCalledOnce()
  })

  it("accepts a bodiless 204", async () => {
    respond = () => new Response(null, { status: 204 })
    const result = await api.DELETE("/folders/{id}", {
      params: { path: { id: "f1" } },
    })
    expect(result.response.status).toBe(204)
  })

  it("builds the instance query", async () => {
    const options = instanceQuery()
    expect(options.queryKey).toEqual(["instance"])
    const fn = options.queryFn
    if (typeof fn !== "function") throw new Error("expected a query function")
    await expect(
      fn({ signal: new AbortController().signal } as never)
    ).resolves.toEqual(instance)
  })

  it("hands loaded schemas to a reader", () => {
    const read = vi.fn()
    withApiSchemas(read)
    expect(read).toHaveBeenCalledOnce()
  })
})
