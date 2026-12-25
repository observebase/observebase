import { AnswerMarkdown } from "@/answers/answer-markdown"
import { lineDiff, type DiffLine } from "@/panel-editor/line-diff"
import { cn } from "@/lib/utils"

const linePrefixes: Record<DiffLine["kind"], string> = {
  same: " ",
  add: "+",
  del: "-",
}

const lineStyles: Record<DiffLine["kind"], string> = {
  same: "",
  add: "bg-diff-add text-diff-add-foreground",
  del: "bg-diff-del text-diff-del-foreground",
}

export function KnowledgeText({ body }: { body: string }) {
  return (
    <div className="max-w-[80ch] text-sm">
      <AnswerMarkdown markdown={body} agent />
    </div>
  )
}

export function TextDiff({ from, to }: { from: string; to: string }) {
  return (
    <div className="overflow-hidden rounded-control border font-mono text-xs">
      {lineDiff(from, to).map((line, index) => (
        <div
          key={index}
          className={cn(
            "px-2 py-px wrap-anywhere whitespace-pre-wrap",
            lineStyles[line.kind]
          )}
        >
          {linePrefixes[line.kind]} {line.text}
        </div>
      ))}
    </div>
  )
}
