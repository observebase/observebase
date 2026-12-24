import { PlusIcon } from "lucide-react"

import { DropdownMenuItem } from "@/components/ui/dropdown-menu"

import { useAnnotationActions } from "./actions"

export function AddAnnotationItem() {
  const actions = useAnnotationActions()
  if (!actions?.canAdd) return null
  return (
    <DropdownMenuItem onClick={() => actions.add({ fromMs: Date.now() })}>
      <PlusIcon aria-hidden="true" />
      Add annotation
    </DropdownMenuItem>
  )
}
