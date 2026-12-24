import { ChevronDownIcon, XIcon } from "lucide-react"

import type { components } from "@/api/schema.gen"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import type { Thing } from "@/conversation/tokens"

type ChipMenu = {
  label: string
  open: boolean
  onOpenChange: (open: boolean) => void
  items: { label: string; onSelect: () => void }[]
}

export type ContextChip = {
  id: string
  label: string
  title?: string
  onRemove?: () => void
  removeLabel?: string
  time?: boolean
  covers?: Pick<Thing, "kind" | "id">
  ref?: components["schemas"]["ContextRefInput"]
  menu?: ChipMenu
}

function ChipLabel({ chip }: { chip: ContextChip }) {
  const { menu } = chip
  if (menu === undefined) {
    return <span className="truncate">{chip.label}</span>
  }
  return (
    <DropdownMenu open={menu.open} onOpenChange={menu.onOpenChange}>
      <DropdownMenuTrigger
        aria-label={menu.label}
        className="-ml-1 inline-flex min-w-0 items-center gap-0.5 rounded-chip px-1 outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
      >
        <span className="truncate">{chip.label}</span>
        <ChevronDownIcon aria-hidden="true" className="size-3 flex-none" />
      </DropdownMenuTrigger>
      <DropdownMenuContent className="w-auto">
        {menu.items.map((item) => (
          <DropdownMenuItem key={item.label} onClick={item.onSelect}>
            {item.label}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function ContextChips({ chips }: { chips: ContextChip[] }) {
  if (chips.length === 0) return null
  return (
    <ul aria-label="Context" className="flex min-w-0 flex-wrap gap-1.5">
      {chips.map((chip) => (
        <li
          key={chip.id}
          title={chip.title ?? chip.label}
          className="inline-flex h-6 max-w-full min-w-0 items-center gap-1 rounded-chip bg-muted px-2 text-xs"
        >
          <ChipLabel chip={chip} />
          {chip.onRemove !== undefined ? (
            <Button
              type="button"
              size="icon-xs"
              className="-mr-1.5 size-5 rounded-chip text-muted-foreground hover:text-foreground"
              aria-label={chip.removeLabel ?? `Remove ${chip.label}`}
              onClick={chip.onRemove}
            >
              <XIcon />
            </Button>
          ) : null}
        </li>
      ))}
    </ul>
  )
}
