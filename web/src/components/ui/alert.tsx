import * as React from "react"
import { cn } from "@/lib/utils"

const base =
  "relative grid w-full gap-0.5 rounded-card border bg-card px-2.5 py-2 text-left text-sm has-data-[slot=alert-action]:pr-18"

const variantClasses = {
  default: "text-card-foreground",
  destructive:
    "text-destructive *:data-[slot=alert-description]:text-destructive/90",
} as const

function Alert({
  className,
  variant = "default",
  ...props
}: React.ComponentProps<"div"> & {
  variant?: keyof typeof variantClasses | undefined
}) {
  return (
    <div
      role="alert"
      className={cn(base, variantClasses[variant], className)}
      {...props}
    />
  )
}

function AlertTitle({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      className={cn(
        "font-medium [&_a]:underline [&_a]:underline-offset-3 [&_a]:hover:text-foreground",
        className
      )}
      {...props}
    />
  )
}

function AlertDescription({
  className,
  ...props
}: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="alert-description"
      className={cn(
        "text-sm text-pretty text-muted-foreground [&_a]:underline [&_a]:underline-offset-3 [&_a]:hover:text-foreground [&_p:not(:last-child)]:mb-4",
        className
      )}
      {...props}
    />
  )
}

function AlertAction({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="alert-action"
      className={cn("absolute top-2 right-2", className)}
      {...props}
    />
  )
}

export { Alert, AlertTitle, AlertDescription, AlertAction }
