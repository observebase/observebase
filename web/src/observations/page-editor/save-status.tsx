import { Button } from "@/components/ui/button"

import { usePageScreen } from "./page-screen"
import type { PageView } from "./page-session"

function statusText({ save, problems }: PageView): string {
  if (save.kind === "failed") return "Not saved"
  if (save.kind !== "saved") return "Saving"
  if (problems.size === 0) return "Saved"
  return problems.size === 1
    ? "1 block is not saved"
    : `${problems.size} blocks are not saved`
}

export function SaveStatus() {
  const { page, view } = usePageScreen()
  const { save, problems } = view
  const isBehind = save.kind === "failed" || problems.size > 0
  const [firstProblem] = problems.keys()
  return (
    <span className="flex items-center gap-1.5 text-xs text-muted-foreground">
      <span
        title={save.kind === "failed" ? save.text : undefined}
        className={isBehind ? "text-destructive" : "narrow:sr-only"}
      >
        {statusText(view)}
      </span>
      <span role="status" className="sr-only">
        {save.kind === "failed"
          ? `Your changes are not saved. ${save.text}`
          : ""}
      </span>
      {save.kind === "failed" ? (
        <Button
          variant="outline"
          size="xs"
          onClick={() => void page.session.flush()}
        >
          Try again
        </Button>
      ) : null}
      {save.kind === "saved" && firstProblem !== undefined ? (
        <Button
          variant="outline"
          size="xs"
          onClick={() =>
            document
              .querySelector(`[data-row-problem="${CSS.escape(firstProblem)}"]`)
              ?.scrollIntoView({ block: "center" })
          }
        >
          Show
        </Button>
      ) : null}
    </span>
  )
}
