import { Link } from "@tanstack/react-router"

import { buttonVariants } from "@/components/ui/button"
import { useDocumentTitle } from "@/lib/document-title"
import { cn } from "@/lib/utils"

import { cannotOpenChatText, cannotOpenChatTitle } from "./not-openable"

export function CannotOpenChat() {
  useDocumentTitle(cannotOpenChatTitle)
  return (
    <div className="flex min-h-full flex-col items-center justify-center gap-4 text-center">
      <h1 className="text-2xl font-semibold">{cannotOpenChatTitle}</h1>
      <p className="max-w-[44ch] text-sm text-muted-foreground">
        {cannotOpenChatText}
      </p>
      <Link to="/ask" className={cn(buttonVariants({ variant: "outline" }))}>
        Back to Observebase
      </Link>
    </div>
  )
}
