import * as React from "react"
import { Input as InputPrimitive } from "@base-ui/react/input"

import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"

function InputGroup({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="input-group"
      className={cn(
        "group/input-group flex h-8 w-full min-w-0 items-center rounded-control border border-input has-disabled:bg-input/50 has-disabled:opacity-50 has-[input:focus-visible]:ring-2 has-[input:focus-visible]:ring-ring has-[input[aria-invalid=true]]:border-destructive has-[input[aria-invalid=true]]:ring-2 has-[input[aria-invalid=true]]:ring-destructive/20 has-[input[aria-invalid=true]:focus-visible]:ring-destructive dark:has-disabled:bg-input/80 has-[>[data-align=inline-end]]:[&>input]:pr-1.5 has-[>[data-align=inline-start]]:[&>input]:pl-1.5",
        className
      )}
      {...props}
    />
  )
}

const addonAlignment = {
  "inline-start": "order-first pl-2 has-[>button]:ml-[-0.3rem]",
  "inline-end": "order-last pr-2 has-[>button]:mr-[-0.3rem]",
}

function InputGroupAddon({
  className,
  align = "inline-start",
  ...props
}: React.ComponentProps<"div"> & { align?: keyof typeof addonAlignment }) {
  return (
    <div
      data-slot="input-group-addon"
      data-align={align}
      className={cn(
        "flex cursor-text items-center justify-center gap-2 text-sm font-medium text-muted-foreground select-none [&>svg:not([class*='size-'])]:size-4",
        addonAlignment[align],
        className
      )}
      onClick={(e) => {
        if (e.target instanceof Element && e.target.closest("button")) {
          return
        }
        e.currentTarget.parentElement?.querySelector("input")?.focus()
      }}
      {...props}
    />
  )
}

function InputGroupButton({
  className,
  type = "button",
  ...props
}: Omit<React.ComponentProps<typeof Button>, "variant" | "size" | "type"> & {
  type?: "button" | "submit" | "reset"
}) {
  return (
    <Button
      type={type}
      size="icon-xs"
      className={cn("rounded-[calc(var(--radius-control)-3px)]", className)}
      {...props}
    />
  )
}

function InputGroupText({ className, ...props }: React.ComponentProps<"span">) {
  return (
    <span
      className={cn(
        "flex items-center gap-2 text-sm text-muted-foreground [&_svg]:pointer-events-none [&_svg:not([class*='size-'])]:size-4",
        className
      )}
      {...props}
    />
  )
}

function InputGroupInput({
  className,
  ...props
}: React.ComponentProps<"input">) {
  return (
    <InputPrimitive
      className={cn(
        "h-full min-w-0 flex-1 bg-transparent px-2.5 text-13 outline-none placeholder:text-muted-foreground disabled:pointer-events-none narrow:text-base",
        className
      )}
      {...props}
    />
  )
}

export {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupText,
  InputGroupInput,
}
