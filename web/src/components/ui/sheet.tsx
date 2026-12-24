import type { ComponentProps } from "react"
import { Dialog as SheetPrimitive } from "@base-ui/react/dialog"
import { cn } from "@/lib/utils"
import { backdropClass, CloseButton } from "@/components/ui/overlay"

const Sheet = SheetPrimitive.Root

const SheetTrigger = SheetPrimitive.Trigger

const SheetClose = SheetPrimitive.Close

const sideClasses = {
  bottom:
    "inset-x-0 bottom-0 border-t motion-safe:data-ending-style:translate-y-10 motion-safe:data-starting-style:translate-y-10",
  left: "inset-y-0 left-0 w-3/4 border-r sm:max-w-sm motion-safe:data-ending-style:-translate-x-10 motion-safe:data-starting-style:-translate-x-10",
  right:
    "inset-y-0 right-0 w-3/4 border-l sm:max-w-sm motion-safe:data-ending-style:translate-x-10 motion-safe:data-starting-style:translate-x-10",
} as const

function SheetContent({
  className,
  children,
  side = "right",
  ...props
}: SheetPrimitive.Popup.Props & { side?: keyof typeof sideClasses }) {
  return (
    <SheetPrimitive.Portal>
      <SheetPrimitive.Backdrop className={backdropClass} />
      <SheetPrimitive.Popup
        data-side={side}
        className={cn(
          "fixed z-50 flex flex-col gap-4 border-border bg-popover text-sm text-popover-foreground transition-[opacity,translate] duration-(--duration-panel) ease-panel outline-none data-ending-style:opacity-0 data-ending-style:duration-150 data-starting-style:opacity-0",
          sideClasses[side],
          className
        )}
        {...props}
      >
        {children}
        <CloseButton className="top-3.5 right-3.5" />
      </SheetPrimitive.Popup>
    </SheetPrimitive.Portal>
  )
}

function SheetHeader({ className, ...props }: ComponentProps<"div">) {
  return (
    <div className={cn("flex flex-col gap-0.5 p-4", className)} {...props} />
  )
}

function SheetTitle({ className, ...props }: SheetPrimitive.Title.Props) {
  return (
    <SheetPrimitive.Title
      className={cn("font-heading text-base font-medium", className)}
      {...props}
    />
  )
}

function SheetDescription({
  className,
  ...props
}: SheetPrimitive.Description.Props) {
  return (
    <SheetPrimitive.Description
      className={cn("text-sm text-muted-foreground", className)}
      {...props}
    />
  )
}

export {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
}
