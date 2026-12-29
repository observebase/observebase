import { toast } from "sonner"

export async function copyLink(href: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(href)
    toast.success("Link copied")
  } catch {
    toast.error("Could not copy. Select the text and press Ctrl+C or Cmd+C.")
  }
}
