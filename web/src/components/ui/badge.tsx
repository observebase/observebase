import { cn } from "@/lib/utils"

const base =
  "inline-flex h-6 w-fit shrink-0 items-center justify-center gap-1 overflow-hidden rounded-chip border border-transparent px-1.5 text-xs leading-4 font-medium whitespace-nowrap [&>svg]:pointer-events-none [&>svg]:size-3"

const variantClasses = {
  muted: "bg-muted text-muted-foreground",
  accent: "bg-primary-container text-on-primary-container",
  ok: "bg-status-ok-container text-status-ok",
  warning: "bg-status-warning-container text-status-warning",
  critical: "bg-status-critical-container text-status-critical",
  outline: "border-border text-foreground",
} as const

type BadgeVariant = keyof typeof variantClasses

function Badge({
  className,
  variant = "muted",
  ...props
}: React.ComponentProps<"span"> & { variant?: BadgeVariant | undefined }) {
  return (
    <span className={cn(base, variantClasses[variant], className)} {...props} />
  )
}

export { Badge, type BadgeVariant }
