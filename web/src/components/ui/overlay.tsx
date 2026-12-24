import { Dialog as DialogPrimitive } from "@base-ui/react/dialog"
import { XIcon } from "lucide-react"
import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"
import { popupClass } from "@/components/ui/popup"

export const backdropClass =
  "fixed inset-0 z-50 bg-black/10 transition-opacity duration-(--duration-fast) ease-out data-ending-style:opacity-0 data-ending-style:duration-100 data-starting-style:opacity-0"

export const dialogPopupClass = cn(
  popupClass,
  "fixed top-1/2 left-1/2 z-50 grid w-full -translate-x-1/2 -translate-y-1/2 gap-4 p-4 text-sm"
)

export const dialogFooterClass =
  "-mx-4 -mb-4 flex flex-col-reverse gap-2 rounded-b-card border-t bg-muted/50 p-4 sm:flex-row sm:justify-end"

export const dialogDescriptionClass = "text-sm text-muted-foreground"

export function CloseButton({ className }: { className: string }) {
  return (
    <DialogPrimitive.Close
      aria-label="Close"
      render={<Button size="icon-sm" className={cn("absolute", className)} />}
    >
      <XIcon />
    </DialogPrimitive.Close>
  )
}
