import * as React from "react"
import { Input as InputPrimitive } from "@base-ui/react/input"

import { fieldControl } from "@/components/ui/field-style"
import { cn } from "@/lib/utils"

function Input({ className, ...props }: React.ComponentProps<"input">) {
  return (
    <InputPrimitive
      className={cn(
        fieldControl,
        "h-8 min-w-0 py-1 disabled:pointer-events-none",
        className
      )}
      {...props}
    />
  )
}

export { Input }
