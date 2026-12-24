import type { ReactNode } from "react"
import { AtSignIcon, MessageSquarePlusIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  hoverableWhenDisabled,
  useDisabledReason,
} from "@/components/ui/disabled-reason"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip"
import { cn } from "@/lib/utils"
import { shortcutText } from "@/shortcuts/chords"
import { panelTitle, type LayoutPanel } from "@/spec"

import {
  askAboutThisPanel,
  commentOnThisPanel,
  useConversationActions,
} from "./panel-actions"
import { layoutPendingReason } from "./edit/details"
import { useSetDashboardSearch } from "./search"

const hoverFadeClass = cn(
  "[@media(hover:hover)_and_(pointer:fine)]:opacity-0",
  "motion-safe:transition-opacity",
  "motion-safe:duration-100",
  "motion-safe:ease-[var(--ease-out)]",
  "[@media(hover:hover)_and_(pointer:fine)]:group-hover/panel:opacity-100",
  "[@media(hover:hover)_and_(pointer:fine)]:group-focus-within/panel:opacity-100"
)

const overlayOnFinePointer = cn(
  "[@media(hover:hover)_and_(pointer:fine)]:absolute",
  "[@media(hover:hover)_and_(pointer:fine)]:inset-y-0",
  "[@media(hover:hover)_and_(pointer:fine)]:right-full",
  "[@media(hover:hover)_and_(pointer:fine)]:mr-0.5",
  "[@media(hover:hover)_and_(pointer:fine)]:bg-card",
  "[@media(hover:hover)_and_(pointer:fine)]:pointer-events-none",
  "[@media(hover:hover)_and_(pointer:fine)]:group-hover/panel:pointer-events-auto",
  "[@media(hover:hover)_and_(pointer:fine)]:group-focus-within/panel:pointer-events-auto",
  "[@media(hover:hover)_and_(pointer:fine)]:before:absolute",
  "[@media(hover:hover)_and_(pointer:fine)]:before:inset-y-0",
  "[@media(hover:hover)_and_(pointer:fine)]:before:right-full",
  "[@media(hover:hover)_and_(pointer:fine)]:before:w-3",
  "[@media(hover:hover)_and_(pointer:fine)]:before:bg-linear-to-r",
  "[@media(hover:hover)_and_(pointer:fine)]:before:from-transparent",
  "[@media(hover:hover)_and_(pointer:fine)]:before:to-card"
)

const hiddenWhileToolbarShown = "group-data-[selected]/panel:hidden"

export const hiddenUnderHoverActions = cn(
  "[@media(hover:hover)_and_(pointer:fine)]:@max-[22rem]/panel:group-hover/panel:invisible",
  "[@media(hover:hover)_and_(pointer:fine)]:@max-[22rem]/panel:group-focus-within/panel:invisible"
)

type Props = {
  panel: LayoutPanel
  ownerId?: string
  canComment: boolean
  idle: boolean
  viewing?: boolean | undefined
  onCanvas: boolean
}

function HoverAction({
  label,
  tooltip,
  disabledReason,
  onClick,
  children,
}: {
  label: string
  tooltip: string
  disabledReason: string | null
  onClick: () => void
  children: ReactNode
}) {
  const reason = useDisabledReason(disabledReason)
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            size="icon-xs"
            className={cn("text-muted-foreground", hoverableWhenDisabled)}
            aria-label={label}
            disabled={disabledReason !== null}
            focusableWhenDisabled
            aria-describedby={reason.props["aria-describedby"]}
            onClick={onClick}
          />
        }
      >
        {children}
      </TooltipTrigger>
      <TooltipContent>{disabledReason ?? tooltip}</TooltipContent>
      <span className="sr-only">{reason.hint}</span>
    </Tooltip>
  )
}

export function PanelHoverActions({
  panel,
  ownerId = panel.id,
  canComment,
  idle,
  viewing = false,
  onCanvas,
}: Props) {
  const setSearch = useSetDashboardSearch()
  const actions = useConversationActions(panel, canComment)
  const title = panelTitle(panel)
  if (!actions.comment) return null
  const blocked = idle ? null : layoutPendingReason
  return (
    <div
      data-panel-hover-actions=""
      className={cn(
        "flex items-center gap-0.5 @max-[15rem]/panel:hidden",
        hoverFadeClass,
        overlayOnFinePointer,
        !viewing && hiddenWhileToolbarShown
      )}
    >
      {actions.ask ? (
        <HoverAction
          label={`Ask about ${title}`}
          tooltip={`Ask (${shortcutText("ask")})`}
          disabledReason={blocked}
          onClick={() => askAboutThisPanel(setSearch, ownerId, onCanvas)}
        >
          <AtSignIcon aria-hidden="true" />
        </HoverAction>
      ) : null}
      <HoverAction
        label={`Comment on ${title}`}
        tooltip={`Comment (${shortcutText("comment")})`}
        disabledReason={blocked}
        onClick={() => commentOnThisPanel(setSearch, ownerId, onCanvas)}
      >
        <MessageSquarePlusIcon aria-hidden="true" />
      </HoverAction>
    </div>
  )
}
