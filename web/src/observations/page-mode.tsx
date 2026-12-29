import { EyeIcon, PencilIcon, PencilLineIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"

export type PageMode = "editing" | "suggesting" | "viewing"

const modes = {
  editing: {
    label: "Editing",
    text: "Change the page itself",
    icon: PencilIcon,
  },
  suggesting: {
    label: "Suggesting",
    text: "Suggest changes for an editor to accept",
    icon: PencilLineIcon,
  },
  viewing: { label: "Viewing", text: "Read the page", icon: EyeIcon },
} as const

export function modesFor(may: {
  write: boolean
  comment: boolean
}): readonly [PageMode, ...PageMode[]] {
  const suggesting: readonly PageMode[] = may.comment ? ["suggesting"] : []
  if (may.write) return ["editing", ...suggesting, "viewing"]
  return may.comment ? ["suggesting", "viewing"] : ["viewing"]
}

export function PageModeMenu({
  mode,
  allowed,
  onChange,
}: {
  mode: PageMode
  allowed: readonly PageMode[]
  onChange: (mode: PageMode) => void
}) {
  if (allowed.length < 2) return null
  const { label, icon: Icon } = modes[mode]
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className="narrow:h-11 narrow:min-w-11"
            aria-label={`Mode: ${label}`}
          />
        }
      >
        <Icon aria-hidden="true" />
        <span className="@max-[40rem]/top:sr-only narrow:hidden">{label}</span>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-72">
        <DropdownMenuRadioGroup
          value={mode}
          onValueChange={(next) => {
            const chosen = allowed.find((each) => each === next)
            if (chosen !== undefined) onChange(chosen)
          }}
        >
          {allowed.map((each) => {
            const { label: name, text, icon: ModeIcon } = modes[each]
            return (
              <DropdownMenuRadioItem key={each} value={each} closeOnClick>
                <ModeIcon aria-hidden="true" />
                <span className="flex min-w-0 flex-col gap-0.5">
                  <span>{name}</span>
                  <span className="text-xs text-muted-foreground">{text}</span>
                </span>
              </DropdownMenuRadioItem>
            )
          })}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
