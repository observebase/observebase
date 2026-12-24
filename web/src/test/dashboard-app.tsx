import { QueryClientProvider } from "@tanstack/react-query"
import {
  RouterProvider,
  createMemoryHistory,
  createRouter,
} from "@tanstack/react-router"
import { act, configure, render, screen } from "@testing-library/react"
import { EditorView } from "@codemirror/view"
import userEvent from "@testing-library/user-event"
import { afterEach, vi } from "vitest"

import { parseSearch, stringifySearch } from "@/lib/search"
import { routeTree } from "@/routeTree.gen"

import { testQueryClient } from "./render"

export * from "./fake-server"

configure({ asyncUtilTimeout: 15_000 })
vi.setConfig({ testTimeout: 30_000 })

type VisibleCallback = (entries: { isIntersecting: boolean }[]) => void

class VisibleObserver {
  private readonly callback: VisibleCallback
  constructor(callback: VisibleCallback) {
    this.callback = callback
  }
  observe() {
    queueMicrotask(() => this.callback([{ isIntersecting: true }]))
  }
  unobserve() {}
  disconnect() {}
}

type SizedCallback = (
  entries: { target: Element; contentRect: DOMRectReadOnly }[]
) => void

class SizedObserver {
  private readonly callback: SizedCallback
  constructor(callback: SizedCallback) {
    this.callback = callback
  }
  observe(target: Element) {
    queueMicrotask(() =>
      this.callback([{ target, contentRect: new DOMRect(0, 0, 800, 400) }])
    )
  }
  unobserve() {}
  disconnect() {}
}

const computedStyle = window.getComputedStyle.bind(window)

function paddedStyle(element: Element, pseudo?: string | null) {
  const style = computedStyle(element, pseudo)
  return new Proxy(style, {
    get(target, property) {
      const value: unknown = Reflect.get(target, property)
      if (typeof value === "function") {
        const method = value as (...args: unknown[]) => unknown
        return method.bind(target)
      }
      return typeof property === "string" &&
        property.startsWith("padding") &&
        value === ""
        ? "0px"
        : value
    },
  })
}

const clients: ReturnType<typeof testQueryClient>[] = []

afterEach(async () => {
  for (const client of clients.splice(0)) {
    await client.cancelQueries()
    client.clear()
  }
})

export function renderRoute(url: string) {
  vi.stubGlobal("IntersectionObserver", VisibleObserver)
  vi.stubGlobal("ResizeObserver", SizedObserver)
  vi.stubGlobal("getComputedStyle", paddedStyle)
  for (const property of ["offsetWidth", "clientWidth"]) {
    Object.defineProperty(HTMLElement.prototype, property, {
      configurable: true,
      get: () => 1200,
    })
  }
  const queryClient = testQueryClient()
  clients.push(queryClient)
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: [url] }),
    context: { queryClient },
    parseSearch,
    stringifySearch,
  })
  const user = userEvent.setup()
  const result = render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { ...result, user, queryClient, router }
}

export async function setEditorText(label: string, text: string) {
  await act(() => Promise.resolve())
  const view = EditorView.findFromDOM(
    screen.getByRole("textbox", { name: label })
  )
  if (view === null) throw new Error(`no editor labelled ${label}`)
  view.dispatch({
    changes: { from: 0, to: view.state.doc.length, insert: text },
  })
}
