import { Skeleton } from "@/components/ui/skeleton"

export function PageSkeleton() {
  return (
    <div
      role="status"
      aria-label="Loading the page"
      className="flex w-full flex-col gap-3 p-6 in-[main]:p-0"
    >
      <Skeleton className="h-8 w-64 max-w-full" />
      <Skeleton className="h-64 w-full rounded-card" />
    </div>
  )
}
