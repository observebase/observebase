import { AnswerMarkdown } from "@/answers/answer-markdown"

export function KnowledgeText({ body }: { body: string }) {
  return (
    <div className="max-w-[80ch] text-sm">
      <AnswerMarkdown markdown={body} agent />
    </div>
  )
}
