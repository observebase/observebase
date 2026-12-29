import { inWorkspace } from "@/lib/workspace-base"

import { FigureText } from "./figure-text"
import { pageParts } from "./readable-figures"

export function ClaimText({ text }: { text: string }) {
  return pageParts(text).map((part, at) =>
    part.href === undefined ? (
      <FigureText key={at} text={part.text} />
    ) : (
      <a
        key={at}
        href={inWorkspace(part.href)}
        className="underline underline-offset-2"
      >
        {part.text}
      </a>
    )
  )
}
