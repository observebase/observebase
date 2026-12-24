import { cn } from "@/lib/utils"

const sizes = {
  sm: "size-5 rounded-chip text-11",
  md: "size-7 rounded-control text-13",
}

export function WorkspaceMark({
  name,
  size = "sm",
}: {
  name: string
  size?: keyof typeof sizes
}) {
  const letter = Array.from(name.trim())[0] ?? "?"
  return (
    <span
      aria-hidden="true"
      className={cn(
        "grid flex-none place-items-center bg-workspace-mark leading-none font-semibold text-foreground",
        sizes[size]
      )}
    >
      {letter.toLocaleUpperCase()}
    </span>
  )
}
