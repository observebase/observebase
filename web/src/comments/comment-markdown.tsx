import { memo, useMemo, type ReactNode } from "react"
import Markdown, { type Components } from "react-markdown"
import remarkGfm from "remark-gfm"
import type { Plugin } from "unified"

import { messageComponents } from "@/answers/message-components"
import { readableFigures } from "@/answers/readable-figures"
import {
  commentRehypePlugins,
  MarkdownLink,
  type HastElement,
  type HastNode,
  type HastRoot,
} from "@/panels/text/html"
import { literalMarkup, type MarkdownNode } from "@/panels/text/literal-markup"
import { safeUrl } from "@/panels/text/safe-url"

export type Chip = { label: string; node: ReactNode }

const open = ""
const close = ""
const markerPattern = /(\d+)/g
const reserved = /[]/g

export function markerFor(index: number): string {
  return `${open}${index}${close}`
}

export function withoutMarkers(text: string): string {
  return text.replace(reserved, "")
}

const commentComponents: Components = {
  ...messageComponents,
  ...(messageComponents.h3 === undefined
    ? {}
    : { h1: messageComponents.h3, h2: messageComponents.h3 }),
  img: ({ alt, src }) => <>{alt || (typeof src === "string" ? src : null)}</>,
  p: ({ children }) => (
    <p className="my-1 whitespace-pre-line first:mt-0 last:mb-0">{children}</p>
  ),
}

type TextNode = Extract<HastNode, { type: "text" }>
type Child = HastElement["children"][number]

function chipElement(index: number): HastElement {
  return {
    type: "element",
    tagName: "span",
    properties: { "data-chip": index },
    children: [],
  }
}

function split(node: TextNode, chips: readonly Chip[], inCode: boolean) {
  const out: Child[] = []
  let from = 0
  for (const match of node.value.matchAll(markerPattern)) {
    const chip = chips[Number(match[1])]
    if (match.index > from) {
      out.push({ type: "text", value: node.value.slice(from, match.index) })
    }
    if (chip !== undefined) {
      out.push(
        inCode
          ? { type: "text", value: chip.label }
          : chipElement(Number(match[1]))
      )
    }
    from = match.index + match[0].length
  }
  if (from < node.value.length) {
    out.push({ type: "text", value: node.value.slice(from) })
  }
  return out
}

function chipsPlugin(chips: readonly Chip[]): Plugin<[], HastRoot> {
  return () => (tree) => {
    const visit = (node: HastRoot | HastElement, inCode: boolean) => {
      const code =
        inCode || (node.type === "element" && node.tagName === "code")
      const children: Child[] = []
      for (const child of node.children) {
        if (child.type === "text") {
          children.push(...split(child, chips, code))
          continue
        }
        if (child.type === "doctype") continue
        if (child.type === "element") visit(child, code)
        children.push(child)
      }
      node.children = children
    }
    visit(tree, false)
  }
}

const plainFields = ["url", "lang", "alt", "title"] as const

function chipsAsWords(chips: readonly Chip[]): Plugin<[], MarkdownNode> {
  const words = (text: string) =>
    text.replace(markerPattern, (_, index) => chips[Number(index)]?.label ?? "")
  return () => (tree) => {
    const visit = (node: MarkdownNode) => {
      for (const field of plainFields) {
        const value = node[field]
        if (typeof value === "string") node[field] = words(value)
      }
      node.children?.forEach(visit)
    }
    visit(tree)
  }
}

const LinkWithAddress: Components["a"] = ({ href, children }) =>
  href === undefined || href === "" || children === href ? (
    <MarkdownLink href={href}>{children}</MarkdownLink>
  ) : (
    <>
      {children} (<MarkdownLink href={href}>{href}</MarkdownLink>)
    </>
  )

export const CommentMarkdown = memo(function CommentMarkdown({
  markdown,
  chips,
  showsAddresses = false,
}: {
  markdown: string
  chips: readonly Chip[]
  showsAddresses?: boolean
}) {
  const options = useMemo(
    () => ({
      remarkPlugins: [remarkGfm, literalMarkup, chipsAsWords(chips)],
      rehypePlugins: [
        ...commentRehypePlugins,
        chipsPlugin(chips),
        readableFigures,
      ],
      components: {
        ...commentComponents,
        ...(showsAddresses ? { a: LinkWithAddress } : {}),
        span: ({ node, children, title }) => {
          const chip = node?.properties["data-chip"]
          return typeof chip === "number" ? (
            chips[chip]?.node
          ) : (
            <span title={title}>{children}</span>
          )
        },
      } satisfies Components,
    }),
    [chips, showsAddresses]
  )
  return (
    <div className="min-w-0 wrap-anywhere">
      <Markdown {...options} urlTransform={(url) => safeUrl(url)}>
        {markdown}
      </Markdown>
    </div>
  )
})
