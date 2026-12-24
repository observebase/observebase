import { lazy, Suspense } from "react"

import { Skeleton } from "@/components/ui/skeleton"

const AnswerMarkdown = lazy(() =>
  import("./answer-markdown").then((module) => ({
    default: module.AnswerMarkdown,
  }))
)

function AnswerTextSkeleton() {
  return (
    <div aria-busy="true" className="flex flex-col gap-2 py-0.5">
      <Skeleton className="h-4 w-full" />
      <Skeleton className="h-4 w-4/5" />
      <Skeleton className="h-4 w-3/5" />
    </div>
  )
}

export function AgentAnswerText({ markdown }: { markdown: string }) {
  return (
    <Suspense fallback={<AnswerTextSkeleton />}>
      <AnswerMarkdown markdown={markdown} agent />
    </Suspense>
  )
}
