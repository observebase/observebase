import { Switch as SwitchPrimitive } from "@base-ui/react/switch"

import { focusRing } from "@/components/ui/field-style"
import { cn } from "@/lib/utils"

function Switch({ className, ...props }: SwitchPrimitive.Root.Props) {
  return (
    <SwitchPrimitive.Root
      className={cn(
        "peer relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border border-transparent bg-input after:absolute after:-inset-x-1 after:-inset-y-2 data-checked:bg-primary data-disabled:cursor-not-allowed data-disabled:opacity-50",
        focusRing,
        className
      )}
      {...props}
    >
      <SwitchPrimitive.Thumb className="pointer-events-none block size-4 rounded-full bg-background data-checked:translate-x-4 data-unchecked:translate-x-0.5" />
    </SwitchPrimitive.Root>
  )
}

export { Switch }
