import * as React from "react"

import { fieldControl } from "@/components/ui/field-style"
import { cn } from "@/lib/utils"

function Textarea({ className, ...props }: React.ComponentProps<"textarea">) {
  return (
    <textarea
      className={cn(
        fieldControl,
        "flex field-sizing-content min-h-16 py-2 disabled:cursor-not-allowed",
        className
      )}
      {...props}
    />
  )
}

export { Textarea }
