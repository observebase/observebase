import {
  cannotOpenChatText,
  cannotOpenChatTitle,
} from "@/observebase/not-openable"

export function RequestNotFound({ removed }: { removed: boolean }) {
  const text = removed ? "This chat no longer exists." : cannotOpenChatText
  return (
    <p role="alert" className="text-13 text-muted-foreground">
      {cannotOpenChatTitle}. {text}
    </p>
  )
}
