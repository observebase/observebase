import { LoaderCircleIcon } from "lucide-react"

export function SaveLabel({
  pending,
  failed,
}: {
  pending: boolean
  failed: boolean
}) {
  if (!pending) return failed ? "Try again" : "Save"
  return (
    <>
      <LoaderCircleIcon
        aria-hidden="true"
        className="size-3.5 motion-safe:animate-spin"
      />
      Saving
    </>
  )
}
