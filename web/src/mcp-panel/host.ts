import * as z from "zod/mini"

import { toolResultSchema, type ToolResult } from "./payload"

export const protocolVersion = "2026-01-26"

const hostContextSchema = z.object({
  theme: z.exactOptional(z.enum(["light", "dark"])),
  locale: z.exactOptional(z.string()),
  timeZone: z.exactOptional(z.string()),
  containerDimensions: z.exactOptional(
    z.object({
      width: z.exactOptional(z.number()),
      maxWidth: z.exactOptional(z.number()),
      height: z.exactOptional(z.number()),
      maxHeight: z.exactOptional(z.number()),
    })
  ),
})

export type HostContext = z.output<typeof hostContextSchema>

export type HostHandlers = {
  onToolResult: (result: ToolResult) => void
  onToolCancelled: () => void
  onContext: (context: HostContext) => void
}

export type Host = {
  context: () => HostContext
  openLink: (url: string) => Promise<void>
  reportSize: (width: number, height: number) => void
  disconnect: () => void
}

const messageSchema = z.object({
  jsonrpc: z.literal("2.0"),
  id: z.exactOptional(z.union([z.number(), z.string()])),
  method: z.exactOptional(z.string()),
  params: z.exactOptional(z.unknown()),
  result: z.exactOptional(z.unknown()),
  error: z.exactOptional(
    z.object({
      code: z.exactOptional(z.number()),
      message: z.exactOptional(z.string()),
    })
  ),
})

type Message = Omit<z.output<typeof messageSchema>, "jsonrpc">

const methodNotFound = -32601

function parsed<T, F>(schema: z.ZodMiniType<T>, value: unknown, fallback: F) {
  const result = z.safeParse(schema, value)
  return result.success ? result.data : fallback
}

export function connect(
  target: Window,
  self: Window,
  handlers: HostHandlers
): Promise<Host> {
  let next = 1
  let context: HostContext = {}
  const pending = new Map<
    number | string,
    { resolve: (value: unknown) => void; reject: (error: Error) => void }
  >()

  const post = (message: Message) =>
    target.postMessage({ jsonrpc: "2.0", ...message }, "*")

  const request = (method: string, params: unknown) =>
    new Promise<unknown>((resolve, reject) => {
      const id = next++
      pending.set(id, { resolve, reject })
      post({ id, method, params })
    })

  const notify = (method: string, params: unknown) => post({ method, params })

  const listener = (event: MessageEvent) => {
    if (event.source !== target) return
    const message = parsed(messageSchema, event.data, null)
    if (message === null) return
    if (message.method === undefined) {
      if (message.id === undefined) return
      const waiting = pending.get(message.id)
      pending.delete(message.id)
      if (message.error) {
        waiting?.reject(new Error(message.error.message ?? "request failed"))
      } else waiting?.resolve(message.result)
      return
    }
    switch (message.method) {
      case "ui/notifications/tool-result":
        handlers.onToolResult(
          parsed(toolResultSchema, message.params ?? {}, {})
        )
        return
      case "ui/notifications/tool-cancelled":
        handlers.onToolCancelled()
        return
      case "ui/notifications/host-context-changed":
        context = {
          ...context,
          ...parsed(hostContextSchema, message.params, {}),
        }
        handlers.onContext(context)
        return
    }
    if (message.id === undefined) return
    if (
      message.method === "ping" ||
      message.method === "ui/resource-teardown"
    ) {
      post({ id: message.id, result: {} })
      return
    }
    post({
      id: message.id,
      error: { code: methodNotFound, message: "method not found" },
    })
  }
  self.addEventListener("message", listener)

  return request("ui/initialize", {
    appInfo: { name: "observebase-panel", version: "1.0.0" },
    appCapabilities: { availableDisplayModes: ["inline"] },
    protocolVersion,
  }).then((result) => {
    context = parsed(z.object({ hostContext: hostContextSchema }), result, {
      hostContext: {},
    }).hostContext
    notify("ui/notifications/initialized", {})
    handlers.onContext(context)
    return {
      context: () => context,
      openLink: (url) => request("ui/open-link", { url }).then(() => undefined),
      reportSize: (width, height) =>
        notify("ui/notifications/size-changed", { width, height }),
      disconnect: () => {
        self.removeEventListener("message", listener)
        const waiting = [...pending.values()]
        pending.clear()
        for (const { reject } of waiting) reject(new Error("disconnected"))
      },
    }
  })
}
