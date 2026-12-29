import type { RefObject } from "react"
import {
  BookmarkIcon,
  FolderSearchIcon,
  LinkIcon,
  RadioIcon,
} from "lucide-react"

import { useNarrow } from "@/lib/use-narrow"
import { MoreActions } from "@/components/more-actions"
import { Button } from "@/components/ui/button"
import {
  DropdownMenuItem,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
} from "@/components/ui/dropdown-menu"
import {
  TimeRangeControl,
  type TimeRangeValue,
} from "@/dashboards/time-range-picker"
import { copyLink } from "@/lib/copy-link"
import { cn } from "@/lib/utils"
import { TopRowActions } from "@/shell/top-row-actions"

import type { SavedSearch } from "./queries"
import { SavedSearchItems } from "./saved-search-items"

type Props = {
  kind: SavedSearch["kind"]
  range: TimeRangeValue
  onRangeChange: (next: TimeRangeValue) => void
  tail?: { on: boolean; blocked: string | undefined; toggle: () => void }
  saveBlocked: string | undefined
  describedBy?: string
  saveTrigger: RefObject<HTMLButtonElement | null>
  onSave: () => void
  shareHref?: string
}

export function ExploreActions({
  kind,
  range,
  onRangeChange,
  tail,
  saveBlocked,
  describedBy,
  saveTrigger,
  onSave,
  shareHref = window.location.href,
}: Props) {
  const phone = useNarrow()
  return (
    <TopRowActions>
      <div className="flex min-w-0 flex-wrap items-center justify-end gap-2">
        <span className={cn("contents", phone && "[&_button]:h-11")}>
          <TimeRangeControl value={range} onChange={onRangeChange} />
        </span>
        {tail === undefined ? null : (
          <Button
            type="button"
            variant="outline"
            aria-pressed={tail.on}
            disabled={tail.blocked !== undefined}
            title={tail.blocked}
            aria-describedby={describedBy}
            className={cn(phone && "h-11")}
            onClick={tail.toggle}
          >
            <RadioIcon aria-hidden="true" />
            <span className="@max-[900px]/top:sr-only">
              {tail.on ? "Stop live tail" : "Live tail"}
            </span>
          </Button>
        )}
      </div>
      <div className="order-last flex items-center">
        <MoreActions ref={saveTrigger}>
          <DropdownMenuItem
            disabled={saveBlocked !== undefined}
            title={saveBlocked}
            aria-describedby={describedBy}
            className="narrow:min-h-11"
            onClick={onSave}
          >
            <BookmarkIcon aria-hidden="true" />
            Save search
          </DropdownMenuItem>
          <DropdownMenuSub>
            <DropdownMenuSubTrigger className="narrow:min-h-11">
              <FolderSearchIcon aria-hidden="true" />
              Saved searches
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent className="w-64">
              <SavedSearchItems kind={kind} />
            </DropdownMenuSubContent>
          </DropdownMenuSub>
          <DropdownMenuItem
            className="narrow:min-h-11"
            onClick={() => void copyLink(shareHref)}
          >
            <LinkIcon aria-hidden="true" />
            Copy link
          </DropdownMenuItem>
        </MoreActions>
      </div>
    </TopRowActions>
  )
}
