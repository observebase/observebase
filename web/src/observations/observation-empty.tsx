import { Link } from "@tanstack/react-router"

import { buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { observationsLink } from "@/lib/links"
import { cn } from "@/lib/utils"

export const columnClass = "mx-auto flex w-full max-w-[720px] flex-col"

export function BlocksSkeleton() {
  return (
    <div aria-busy="true" className="flex flex-col gap-6">
      {[0, 1, 2].map((row) => (
        <Skeleton key={row} className="h-40 rounded-card" />
      ))}
    </div>
  )
}

export function ObservationSkeleton() {
  return (
    <div aria-busy="true" className={cn(columnClass, "gap-8")}>
      <Skeleton className="h-7 w-1/2" />
      <BlocksSkeleton />
    </div>
  )
}

export function ObservationNotFound() {
  return (
    <div className="flex min-h-full flex-col items-center justify-center gap-4 text-center">
      <h1 className="text-2xl font-semibold">Observation not found</h1>
      <p className="text-sm text-muted-foreground">
        This observation does not exist or you cannot see it
      </p>
      <Link
        {...observationsLink()}
        className={cn(buttonVariants({ variant: "outline" }))}
      >
        Back to Observations
      </Link>
    </div>
  )
}
