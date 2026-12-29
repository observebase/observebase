import type { ReactNode, Ref } from "react"
import { ArrowLeftIcon, XIcon } from "lucide-react"

import { Button } from "@/components/ui/button"

type Props = {
  headingId: string
  headingRef: Ref<HTMLHeadingElement>
  title: string
  description?: string | undefined
  back?: (() => void) | undefined
  controls?: ReactNode
  onClose?: (() => void) | undefined
  closeLabel: string
  closeDisabled?: boolean
}

export function DockHeader({
  headingId,
  headingRef,
  title,
  description,
  back,
  controls,
  onClose,
  closeLabel,
  closeDisabled = false,
}: Props) {
  return (
    <div
      data-slot="dock-header"
      className="visible flex h-header flex-none items-center gap-2 pr-3 pl-4 group-data-[peek]/dock:h-auto group-data-[peek]/dock:pb-2 narrow:h-header-phone"
    >
      {back ? (
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label="Back to activity"
          title="Back to activity"
          className="-ml-1 flex-none group-data-[peek]/dock:hidden"
          onClick={back}
        >
          <ArrowLeftIcon aria-hidden="true" />
        </Button>
      ) : null}
      <div className="flex min-w-0 flex-1 flex-col">
        <h2
          id={headingId}
          ref={headingRef}
          tabIndex={-1}
          title={title}
          className="truncate text-sm leading-[18px] font-semibold outline-none"
        >
          {title}
        </h2>
        {description ? (
          <p
            title={description}
            className="truncate text-xs leading-4 text-muted-foreground group-data-[peek]/dock:hidden"
          >
            {description}
          </p>
        ) : null}
      </div>
      {controls ? (
        <div className="flex flex-none items-center gap-1.5 group-data-[peek]/dock:hidden">
          {controls}
        </div>
      ) : null}
      {onClose ? (
        <Button
          size="icon-sm"
          aria-label={closeLabel}
          disabled={closeDisabled}
          onClick={onClose}
          className="flex-none"
        >
          <XIcon aria-hidden="true" className="size-[15px]" />
        </Button>
      ) : null}
    </div>
  )
}
