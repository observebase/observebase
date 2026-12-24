import { AuthorMark } from "@/components/author-mark"
import { BylineName } from "@/components/byline-name"
import { actingLine, markOf } from "@/lib/author"
import type { Block } from "@/observations/queries"

export function BlockByline({ block }: { block: Block }) {
  return (
    <span className="flex min-w-0 items-center gap-2 text-xs text-muted-foreground">
      <AuthorMark mark={markOf(block.created_by)} size={20} />
      <BylineName
        name={block.created_by.label}
        acting={actingLine(block.created_by)}
        className="truncate"
      />
    </span>
  )
}
