import type { ComponentType, Ref } from "react"
import { MessageSquareIcon, type LucideProps } from "lucide-react"

import { Count } from "@/components/ui/count"
import { useDisabledReason } from "@/components/ui/disabled-reason"
import { closeInboxIfOpen, useInboxPanelOpen } from "@/inbox/inbox-panel-store"

type Props = {
  id?: string
  label: string
  count: number
  pressed: boolean
  icon?: ComponentType<LucideProps>
  disabled?: boolean
  disabledReason?: string | null
  onToggle: () => void
  ref?: Ref<HTMLButtonElement>
}

export function DockToggle({
  id,
  label,
  count,
  pressed,
  icon: Icon = MessageSquareIcon,
  disabled,
  disabledReason = null,
  onToggle,
  ref,
}: Props) {
  const reason = useDisabledReason(disabled ? disabledReason : null)
  const inboxOpen = useInboxPanelOpen()
  const yielded = pressed && inboxOpen
  return (
    <button
      ref={ref}
      id={id}
      type="button"
      aria-pressed={pressed && !yielded}
      aria-label={label}
      disabled={disabled}
      {...reason.props}
      onClick={() => {
        if (yielded && closeInboxIfOpen()) return
        onToggle()
      }}
      className="flex h-8 items-center justify-center gap-1.5 rounded-control px-2 text-13 outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50 aria-pressed:bg-muted narrow:h-11 narrow:min-w-11"
    >
      <Icon aria-hidden="true" className="size-4" />
      {count > 0 ? (
        <Count value={count} place="corner" selected={pressed && !yielded} />
      ) : null}
      <span className="sr-only">{reason.hint}</span>
    </button>
  )
}
