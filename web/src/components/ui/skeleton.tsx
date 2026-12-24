import { cn } from "@/lib/utils"

function Skeleton({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="skeleton"
      className={cn(
        "rounded-control bg-foreground/8 motion-safe:animate-pulse dark:bg-muted",
        className
      )}
      {...props}
    />
  )
}

export { Skeleton }
