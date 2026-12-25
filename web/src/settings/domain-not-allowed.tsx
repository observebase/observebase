import type { RefObject } from "react"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { Button } from "@/components/ui/button"

import { domainProblems, useAllowDomain } from "./outbound-domains"

export function DomainNotAllowed({
  id,
  host,
  allowRef,
  onAllowed,
}: {
  id: string
  host: string | null
  allowRef: RefObject<HTMLButtonElement | null>
  onAllowed: () => void
}) {
  const allow = useAllowDomain()
  return (
    <div id={id} className="flex flex-col items-start gap-1.5">
      <p role="alert" className="text-xs text-destructive">
        {host ?? "This domain"} is not on the outbound allowlist.
        {allow.isError ? ` ${problemText(allow.error, domainProblems)}` : null}
      </p>
      {host === null ? null : (
        <Button
          ref={allowRef}
          type="button"
          variant="outline"
          size="sm"
          disabled={allow.isPending}
          aria-busy={allow.isPending}
          onClick={() =>
            allow.mutate(host, {
              onSuccess: () => {
                toast.success(`Allowed ${host}`)
                onAllowed()
              },
            })
          }
        >
          {allow.isPending ? (
            <LoaderCircleIcon
              aria-hidden="true"
              className="motion-safe:animate-spin"
            />
          ) : null}
          Allow {host}
        </Button>
      )}
    </div>
  )
}
