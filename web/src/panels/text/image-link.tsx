import type { ComponentProps } from "react"

import { MarkdownLink } from "./html"

export function ImageAsLink({ src, alt, title }: ComponentProps<"img">) {
  if (typeof src !== "string" || src === "") return <>{alt}</>
  return (
    <MarkdownLink href={src} title={title}>
      {alt !== undefined && alt !== "" ? alt : src}
    </MarkdownLink>
  )
}
