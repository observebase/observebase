import type { ReactNode } from "react"
import { CircleCheckIcon } from "lucide-react"

import { docsPageUrl } from "@/lib/docs"
import { cn } from "@/lib/utils"

type EmptyStateProps = {
  title: string
  children?: ReactNode
  action?: ReactNode
  icon?: ReactNode
  tone?: "default" | "ok"
  docs?: string
  framed?: boolean
}

export function EmptyState({
  title,
  children,
  action,
  icon,
  tone = "default",
  docs,
  framed = false,
}: EmptyStateProps) {
  const shownIcon =
    icon ??
    (tone === "ok" ? (
      <CircleCheckIcon aria-hidden className="size-5 text-status-ok" />
    ) : null)
  return (
    <div
      className={cn(
        "flex flex-col items-center gap-1.5 px-6 py-10 text-center",
        framed && "rounded-card border bg-background"
      )}
    >
      {shownIcon ? (
        <span className="text-muted-foreground [&_svg]:size-5">
          {shownIcon}
        </span>
      ) : null}
      <p className="text-13 font-medium">{title}</p>
      {children ? (
        <div className="max-w-[44ch] text-13 text-muted-foreground">
          {children}
        </div>
      ) : null}
      {action ? <div className="mt-2">{action}</div> : null}
      {docs ? (
        <a
          href={docsPageUrl(docs)}
          target="_blank"
          rel="noreferrer"
          className="text-xs text-muted-foreground underline underline-offset-2 hover:text-foreground"
        >
          Read about this in the docs
          <span className="sr-only"> (opens in a new tab)</span>
        </a>
      ) : null}
    </div>
  )
}
