import { CheckIcon, CopyIcon, LinkIcon } from "lucide-react"
import { useEffect, useState } from "react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { writeClipboard } from "@/lib/clipboard"
import { appUrl } from "@/lib/workspace-base"

import { messageActionClass } from "./message-action-class"

const copiedMs = 1500

export function CopyButton({
  text,
  label,
  icon,
}: {
  text: string
  label: string
  icon: "text" | "link"
}) {
  const [copied, setCopied] = useState(false)
  useEffect(() => {
    if (!copied) return
    const timer = window.setTimeout(() => setCopied(false), copiedMs)
    return () => window.clearTimeout(timer)
  }, [copied])

  async function copy() {
    try {
      await writeClipboard(navigator.clipboard, text)
      setCopied(true)
    } catch {
      toast.error("Could not copy. Select the text and press Ctrl+C or Cmd+C.")
    }
  }

  const shown = copied ? "Copied" : label
  const Icon = copied ? CheckIcon : icon === "link" ? LinkIcon : CopyIcon
  return (
    <Button
      type="button"
      size="icon-sm"
      aria-label={shown}
      title={shown}
      className={messageActionClass}
      onClick={() => void copy()}
    >
      <Icon aria-hidden="true" />
    </Button>
  )
}

export function CopyMessage({ body }: { body: string }) {
  return <CopyButton text={body} label="Copy text" icon="text" />
}

export function CopyMessageLink({ link }: { link: string }) {
  return <CopyButton text={appUrl(link)} label="Copy link" icon="link" />
}
