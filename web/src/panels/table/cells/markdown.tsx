import Markdown, { type Components } from "react-markdown"
import remarkGfm from "remark-gfm"
import type { Plugin } from "unified"

import { commentRehypePlugins, components } from "../../text/html"
import { ImageAsLink } from "../../text/image-link"
import { safeUrl } from "../../text/safe-url"
import { wireText } from "../../display-read"

type MarkdownNode = { type: string; children?: MarkdownNode[] }

const showHtmlAsText: Plugin<[], MarkdownNode> = () => (tree) => {
  const visit = (node: MarkdownNode) => {
    if (node.type === "html") node.type = "text"
    node.children?.forEach(visit)
  }
  visit(tree)
}

const cellRemarkPlugins = [remarkGfm, showHtmlAsText]

const cellComponents: Components = { ...components, img: ImageAsLink }

export function MarkdownCell({
  value,
  grows,
}: {
  value: unknown
  grows: boolean
}) {
  if (value === null || value === undefined || value === "") {
    return <span className="text-muted-foreground">-</span>
  }
  return (
    <div
      data-markdown-cell=""
      className={
        grows ? undefined : "max-h-4 overflow-hidden whitespace-nowrap"
      }
    >
      <Markdown
        remarkPlugins={cellRemarkPlugins}
        rehypePlugins={commentRehypePlugins}
        urlTransform={(url) => safeUrl(url)}
        components={cellComponents}
      >
        {wireText(value)}
      </Markdown>
    </div>
  )
}
