import { render } from "@testing-library/react"
import type { JSONContent } from "@tiptap/core"
import { describe, expect, it } from "vitest"

import { AnswerMarkdown } from "@/answers/answer-markdown"

import { splitText, writeNodes } from "./source"

const typed = (text: string): JSONContent => ({ type: "text", text })

const paragraph = (...content: JSONContent[]): JSONContent => ({
  type: "paragraph",
  content,
})

function onPage(markdown: string): HTMLElement {
  const { container } = render(
    <AnswerMarkdown markdown={markdown} agent={false} />
  )
  return container
}

function textIn(node: JSONContent): string {
  return node.text ?? (node.content ?? []).map(textIn).join("")
}

function inEditor(markdown: string): string[] {
  return splitText(markdown).pieces.map(({ node }) =>
    node === null ? "locked" : `${node.type}: ${textIn(node)}`
  )
}

const addresses = [
  "https://example.com/a_b",
  "https://example.com/_private_/x",
  "https://example.com/?a=1&b=2",
  "https://example.com/?a=1&copy=2",
  "https://en.wikipedia.org/wiki/Latency_(engineering)",
  "https://example.com/api?ids[0]=a_b&match[]=up",
  "https://example.com/*/logs/*all*",
  "https://example.com/~ops/a~b~c",
  "www.example.com/a_b",
  "on_call@example.com",
]

const words = [
  "1) first",
  "1. first",
  "2026. A year",
  "# not a heading",
  "#",
  "- not a list",
  "-",
  "+ not a list",
  "---",
  "- - -",
  "===",
  "***",
  "> not a quote",
  ">5 errors",
  "- [ ] not a task",
  "a_b_c and _d_ and __e__",
  "2 * 3 * 4 and *f*",
  "~5 of ~6 and ~~g~~",
  "[text](https://example.com) and [x]",
  "[x]: y",
  "`rate(x[5m])`",
  "C:\\Users\\me \\* \\",
  "R&D, a & b, &amp; and &copy;",
  "a < b > c, <b>bold</b> and <!-- x -->",
  "<https://example.com/a_b>",
  "| a | b |",
  "Section #",
]

const aroundAddresses = addresses.flatMap((address) => [
  address,
  `See ${address}, then *this*`,
  `(${address})`,
])

describe("text that a person typed", () => {
  it.each([...words, ...aroundAddresses])(
    "reads back as the same text: %s",
    (text) => {
      const markdown = writeNodes([paragraph(typed(text))])
      const page = onPage(markdown)
      expect(page).toHaveTextContent(text, { normalizeWhitespace: false })
      expect(page.querySelector("p")?.textContent).toBe(text)
      expect(page.querySelectorAll("em, strong, del, code")).toHaveLength(0)
      expect(inEditor(markdown)).toEqual([`paragraph: ${text}`])
    }
  )

  it.each(aroundAddresses)("leaves an address as it is: %s", (text) => {
    const markdown = writeNodes([paragraph(typed(text))])
    expect(markdown.replaceAll("\\*", "*")).toBe(text)
  })

  it.each(words)("stays the same in a heading: %s", (text) => {
    const markdown = writeNodes([
      { type: "heading", attrs: { level: 2 }, content: [typed(text)] },
    ])
    expect(onPage(markdown).querySelector("h2")?.textContent).toBe(text)
  })

  it.each(words)(
    "stays the same in a list and after a line break: %s",
    (text) => {
      const item = paragraph(typed("one"), { type: "hardBreak" }, typed(text))
      const markdown = writeNodes([
        {
          type: "bulletList",
          content: [{ type: "listItem", content: [item] }],
        },
      ])
      const page = onPage(markdown)
      expect(page.querySelectorAll("li, hr, blockquote, h1, h2")).toHaveLength(
        1
      )
      expect(page.querySelector("li")?.textContent).toBe(`one\n${text}`)
    }
  )

  it.each([...words, ...addresses])("stays the same in a table: %s", (text) => {
    const cell = (type: string, content: string) => ({
      type,
      content: [paragraph(typed(content))],
    })
    const markdown = writeNodes([
      {
        type: "table",
        content: [
          { type: "tableRow", content: [cell("tableHeader", "Name")] },
          { type: "tableRow", content: [cell("tableCell", text)] },
        ],
      },
    ])
    expect(onPage(markdown).querySelector("td")?.textContent).toBe(text)
  })

  it("does not turn an indented line into code", () => {
    const markdown = writeNodes([paragraph(typed("    indented"))])
    expect(onPage(markdown).querySelector("p")).toHaveTextContent("indented")
  })
})

describe("an address with an underscore in its host", () => {
  const item = (type: string, text: string) => ({
    type,
    content: [paragraph(typed(text))],
  })
  const places: [string, (text: string) => JSONContent][] = [
    ["a sentence", (text) => paragraph(typed(text))],
    [
      "a list item",
      (text) => ({ type: "bulletList", content: [item("listItem", text)] }),
    ],
    [
      "a table cell",
      (text) => ({
        type: "table",
        content: [
          { type: "tableRow", content: [item("tableHeader", "")] },
          { type: "tableRow", content: [item("tableCell", text)] },
        ],
      }),
    ],
  ]
  const hosts = [
    "http://node_exporter:9100",
    "https://my_host/path",
    "postgres_db:5432",
  ]

  it.each(
    places.flatMap(([place, make]) =>
      hosts.map((host) => ({ place, make, host }))
    )
  )("stays editable text without a link in $place: $host", ({ make, host }) => {
    const text = `Read ${host} first, then ${host}`
    const node = make(text)
    const markdown = writeNodes([node])
    const page = onPage(markdown)
    expect(markdown).toContain(text)
    expect(markdown).not.toContain("\\")
    expect(page.textContent.trim()).toBe(text)
    expect(page.querySelector("a")).toBeNull()
    expect(inEditor(markdown)).toEqual([`${node.type}: ${text}`])
    const [piece] = splitText(markdown).pieces
    expect(JSON.stringify(piece?.node)).not.toContain('"link"')
    expect(writeNodes([piece?.node ?? {}])).toBe(markdown)
  })
})

describe("a link", () => {
  const link = (text: string, href: string): JSONContent => ({
    ...typed(text),
    marks: [{ type: "link", attrs: { href } }],
  })
  const address = "https://example.com/a_b"

  it("is written as a bare address when it was one", () => {
    const [piece] = splitText(`See ${address}, then go.`).pieces
    expect(writeNodes([piece?.node ?? {}])).toBe(`See ${address}, then go.`)
  })

  it.each([
    ["other words", [link("here", address)], `[here](${address})`],
    [
      "letters right after it",
      [link(address, address), typed("x")],
      `[${address}](${address})x`,
    ],
  ])("keeps its brackets with %s", (_name, content, expected) => {
    const markdown = writeNodes([paragraph(...content)])
    expect(markdown).toBe(expected)
    expect(onPage(markdown).querySelector("a")).toHaveAttribute("href", address)
  })
})
