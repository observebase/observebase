import Markdown, { type Components } from "react-markdown"
import remarkGfm from "remark-gfm"

import { commentRehypePlugins, markdownRehypePlugins } from "@/panels/text/html"
import { literalMarkup } from "@/panels/text/literal-markup"
import { ImageAsLink } from "@/panels/text/image-link"
import { safeUrl } from "@/panels/text/safe-url"

import { messageComponents } from "./message-components"
import { readableFigures } from "./readable-figures"

const paragraph: Components["p"] = ({ children, style }) => (
  <p style={style} className="my-2 first:mt-0 last:mb-0">
    {children}
  </p>
)

const userComponents: Components = { ...messageComponents, p: paragraph }

const agentComponents: Components = {
  ...messageComponents,
  p: paragraph,
  img: ImageAsLink,
}

const agentRemarkPlugins = [remarkGfm, literalMarkup]
const userRemarkPlugins = [remarkGfm]
const agentRehypePlugins = [...commentRehypePlugins, readableFigures]

export function AnswerMarkdown({
  markdown,
  agent,
}: {
  markdown: string
  agent: boolean
}) {
  return (
    <div className="min-w-0 wrap-anywhere [&>:is(p,ul,ol,blockquote,h1,h2,h3,h4,h5,h6)]:max-w-message">
      <Markdown
        remarkPlugins={agent ? agentRemarkPlugins : userRemarkPlugins}
        rehypePlugins={agent ? agentRehypePlugins : markdownRehypePlugins}
        urlTransform={(url) => safeUrl(url)}
        components={agent ? agentComponents : userComponents}
      >
        {markdown}
      </Markdown>
    </div>
  )
}
