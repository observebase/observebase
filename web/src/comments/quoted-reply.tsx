import { quotedText } from "@/discussion/discussion-model"

export function QuotedReply({ excerpt }: { excerpt: string }) {
  return (
    <p className="border-l-2 pl-2 text-13 wrap-anywhere text-muted-foreground">
      {quotedText(excerpt)}
    </p>
  )
}
