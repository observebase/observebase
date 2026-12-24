import { useId, type ReactNode } from "react"

function useDisabledReason(reason: string | null): {
  props: { "aria-describedby"?: string; title?: string }
  hint: ReactNode
} {
  const id = useId()
  if (reason === null) return { props: {}, hint: null }
  return {
    props: { "aria-describedby": id, title: reason },
    hint: (
      <span id={id} className="text-xs text-muted-foreground">
        {reason}
      </span>
    ),
  }
}

const hoverableWhenDisabled =
  "aria-disabled:pointer-events-auto aria-disabled:cursor-default aria-disabled:hover:bg-transparent"

export { hoverableWhenDisabled, useDisabledReason }
