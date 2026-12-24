import Markdown, { type Components } from "react-markdown"
import remarkGfm from "remark-gfm"

import {
  commentRehypePlugins,
  components,
  markdownRehypePlugins,
} from "@/panels/text/html"
import { ImageAsLink } from "@/panels/text/image-link"
import { safeUrl } from "@/panels/text/safe-url"

import { readableFigures } from "./readable-figures"

const paragraph: Components["p"] = ({ children, style }) => (
  <p style={style} className="my-2 first:mt-0 last:mb-0">
    {children}
  </p>
)

const userComponents: Components = { ...components, p: paragraph }

const agentComponents: Components = {
  ...components,
  p: paragraph,
  img: ImageAsLink,
}

const agentRehypePlugins = [...commentRehypePlugins, readableFigures]

export function AnswerMarkdown({
  markdown,
  agent,
}: {
  markdown: string
  agent: boolean
}) {
  return (
    <div className="min-w-0 wrap-anywhere">
      <Markdown
        remarkPlugins={[remarkGfm]}
        rehypePlugins={agent ? agentRehypePlugins : markdownRehypePlugins}
        urlTransform={(url) => safeUrl(url)}
        components={agent ? agentComponents : userComponents}
      >
        {markdown}
      </Markdown>
    </div>
  )
}
