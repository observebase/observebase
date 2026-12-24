import { useId, type ComponentProps, type ReactNode } from "react"
import { useRouteContext } from "@tanstack/react-router"
import { LockIcon } from "lucide-react"

import { CopyButton } from "@/components/copy-button"
import { LoadProblem } from "@/components/load-problem"
import { Badge } from "@/components/ui/badge"
import { roleAtLeast } from "@/lib/roles"
import { cn } from "@/lib/utils"

export function SettingsCard({
  title,
  hint,
  action,
  className,
  children,
}: {
  title: string
  hint?: string
  action?: ReactNode
  className?: string
  children?: ReactNode
}) {
  const headingId = useId()
  return (
    <section
      aria-labelledby={headingId}
      className={cn(
        "shrink-0 overflow-hidden rounded-card border bg-card [&>:nth-child(2)]:border-t",
        className
      )}
    >
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-3.5">
        <div>
          <h3 id={headingId} className="text-sm font-semibold">
            {title}
          </h3>
          {hint === undefined ? null : (
            <p className="mt-0.5 text-xs text-muted-foreground">{hint}</p>
          )}
        </div>
        {action}
      </div>
      {children}
    </section>
  )
}

export function EnvChip({
  name,
  lead = "Set by",
}: {
  name: string
  lead?: string
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  if (!roleAtLeast(principal.role, "admin")) return null
  return (
    <Badge className="h-auto min-h-6 max-w-full">
      <LockIcon aria-hidden="true" className="flex-none" />
      {lead} <span className="font-mono break-all">{name}</span>
    </Badge>
  )
}

export function SettingsRow({
  label,
  children,
  copy,
  mono,
  note,
  block,
}: {
  label: string
  children: ReactNode
  copy?: string | null
  mono?: boolean
  note?: ReactNode
  block?: boolean
}) {
  return (
    <div
      data-slot="settings-row"
      className={cn(
        "flex min-h-11 flex-wrap gap-x-4 gap-y-1 border-t px-4 py-2",
        block ? "items-start" : "items-center"
      )}
    >
      <span className="w-[200px] flex-none text-13 text-muted-foreground narrow:w-full">
        {label}
      </span>
      <span
        className={cn(
          "min-w-[180px] flex-1 text-13 wrap-anywhere",
          mono && "font-mono"
        )}
      >
        {children}
      </span>
      {note === undefined ? null : (
        <div className="flex narrow:order-last narrow:basis-full">{note}</div>
      )}
      {copy === undefined ? null : copy === null ? (
        <span aria-hidden="true" className="ml-auto size-7 flex-none" />
      ) : (
        <CopyButton
          text={copy}
          label={`Copy ${label}`}
          size="icon-sm"
          className="ml-auto size-7 narrow:size-11"
        />
      )}
    </div>
  )
}

export function SettingsProblem(props: ComponentProps<typeof LoadProblem>) {
  return (
    <div className="p-4">
      <LoadProblem {...props} />
    </div>
  )
}
