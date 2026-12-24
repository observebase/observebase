import { describe, expect, it } from "vitest"

import { titleCutCrumb } from "./crumb-title"

function sized(element: HTMLElement, scrollWidth: number, clientWidth: number) {
  Object.defineProperty(element, "scrollWidth", { value: scrollWidth })
  Object.defineProperty(element, "clientWidth", { value: clientWidth })
  return element
}

function nav() {
  const root = document.createElement("nav")
  const link = document.createElement("a")
  const inner = document.createElement("b")
  inner.textContent = "ClickHouse demo"
  link.append(inner)
  root.append(link)
  return { root, link, inner }
}

describe("titleCutCrumb", () => {
  it("titles a crumb whose text is cut, from the crumb or a child of it", () => {
    const { root, link, inner } = nav()
    sized(link, 120, 60)
    titleCutCrumb(inner, root)
    expect(link.title).toBe("ClickHouse demo")
  })

  it("leaves a crumb that fits without a title", () => {
    const { root, link } = nav()
    sized(link, 60, 60)
    titleCutCrumb(link, root)
    expect(link.hasAttribute("title")).toBe(false)
  })

  it("keeps a title the crumb already has", () => {
    const { root, link } = nav()
    sized(link, 120, 60)
    link.title = "Open ClickHouse"
    titleCutCrumb(link, root)
    expect(link.title).toBe("Open ClickHouse")
  })

  it("never titles the nav itself", () => {
    const { root } = nav()
    sized(root, 300, 100)
    titleCutCrumb(root, root)
    expect(root.hasAttribute("title")).toBe(false)
  })
})
