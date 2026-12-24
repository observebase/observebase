import * as React from "react"

import { cn } from "@/lib/utils"

function FieldError({
  id,
  className,
  children,
  ...props
}: Omit<React.ComponentProps<"p">, "id"> & { id: string }) {
  return (
    <p
      id={id}
      role="alert"
      className={cn("text-xs text-destructive", className)}
      {...props}
    >
      {children}
    </p>
  )
}

function invalidProps(
  id: string,
  message: string | null
): { "aria-invalid"?: true; "aria-describedby"?: string } {
  return message === null
    ? {}
    : { "aria-invalid": true, "aria-describedby": id }
}

function focusFirstInvalid(root: ParentNode | null) {
  requestAnimationFrame(() => {
    root?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
  })
}

export { FieldError, focusFirstInvalid, invalidProps }
