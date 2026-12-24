import { useEffect, useRef, useState, type ComponentProps } from "react"
import { CheckIcon, CopyIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"

const copiedMs = 2000

type Props = Pick<
  ComponentProps<typeof Button>,
  "variant" | "size" | "ref" | "className" | "aria-describedby"
> & {
  text: string
  label: string
  children?: React.ReactNode
  icon?: boolean
  onCopyFailed?: () => void
  onCopied?: () => void
}

export function CopyButton({
  text,
  label,
  children,
  icon = true,
  variant,
  size,
  ref,
  className,
  "aria-describedby": describedBy,
  onCopyFailed,
  onCopied,
}: Props) {
  const [copied, setCopied] = useState(false)
  const timer = useRef<number | undefined>(undefined)

  useEffect(() => () => window.clearTimeout(timer.current), [])

  async function copy() {
    try {
      await navigator.clipboard.writeText(text)
    } catch {
      onCopyFailed?.()
      toast.error("Could not copy. Select the text and press Ctrl+C or Cmd+C.")
      return
    }
    setCopied(true)
    onCopied?.()
    window.clearTimeout(timer.current)
    timer.current = window.setTimeout(() => setCopied(false), copiedMs)
  }

  return (
    <>
      <Button
        ref={ref}
        type="button"
        variant={variant}
        size={size}
        className={className}
        aria-describedby={describedBy}
        aria-label={children === undefined ? label : undefined}
        onClick={() => void copy()}
      >
        {icon ? (
          copied ? (
            <CheckIcon
              aria-hidden="true"
              className="motion-safe:animate-in motion-safe:ease-out motion-safe:animation-duration-(--duration-fast) motion-safe:fade-in-0 motion-safe:zoom-in-75"
            />
          ) : (
            <CopyIcon aria-hidden="true" />
          )
        ) : null}
        {children === undefined ? null : copied ? "Copied" : children}
      </Button>
      <span role="status" aria-live="polite" className="sr-only">
        {copied ? "Copied" : ""}
      </span>
    </>
  )
}
