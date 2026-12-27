import { useEffect, useRef } from "react"
import { Columns2Icon, SquareIcon } from "lucide-react"

import { keepFocusThroughPaneSwitch } from "@/components/dock/dock-focus"
import { Button } from "@/components/ui/button"

import { useThreadLayout } from "./thread-layout"

let switching = false

export function LayoutSwitch({ split }: { split: boolean }) {
  const setLayout = useThreadLayout((state) => state.setLayout)
  const button = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (!switching) return
    switching = false
    button.current?.focus()
  }, [split])
  const label = split ? "Open in same pane" : "Open in split pane"
  return (
    <Button
      ref={button}
      type="button"
      variant="ghost"
      size="icon-sm"
      aria-label={label}
      title={label}
      onClick={() => {
        switching = true
        keepFocusThroughPaneSwitch()
        setLayout(split ? "same" : "split")
      }}
    >
      {split ? (
        <SquareIcon aria-hidden="true" />
      ) : (
        <Columns2Icon aria-hidden="true" />
      )}
    </Button>
  )
}
