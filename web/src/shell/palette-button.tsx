import { SearchIcon } from "lucide-react"

import { Button } from "@/components/ui/button"

import { usePaletteStore } from "./palette-store"

export function PaletteButton() {
  const setOpen = usePaletteStore((state) => state.setOpen)
  return (
    <Button
      size="icon-touch"
      aria-label="Search or jump to"
      aria-keyshortcuts="Meta+K Control+K"
      onClick={() => setOpen(true)}
    >
      <SearchIcon aria-hidden="true" className="size-5" strokeWidth={2} />
    </Button>
  )
}
