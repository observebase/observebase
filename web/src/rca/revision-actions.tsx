import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { toast } from "sonner"

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button, buttonVariants } from "@/components/ui/button"
import { useServerOffers } from "@/api/me"
import { type ProblemTexts, sentence, problemText } from "@/api/errors"
import { cn } from "@/lib/utils"

import { rcaLinksQuery, useWithdrawRca, type RcaSummary } from "./queries"

type Props = {
  observationId: string
  rca: RcaSummary
  canPublish: boolean
  onWithdrawn: () => void
}

const withdrawProblems: ProblemTexts = {
  codes: {
    rca_shared: (error) =>
      `${sentence(error.message)} Revoke its public links below, then withdraw it.`,
  },
  fallback: "The revision could not be withdrawn. Try again.",
}

export function RevisionActions({
  observationId,
  rca,
  canPublish,
  onWithdrawn,
}: Props) {
  const offersPublicLinks = useServerOffers().public_links
  const [confirming, setConfirming] = useState(false)
  const withdraw = useWithdrawRca(observationId)
  const { revision } = rca
  const canWithdraw = rca.allowed_actions.includes("withdraw")
  const heldByLinks = !canWithdraw && canPublish && rca.state === "shared"
  const links = useQuery({
    ...rcaLinksQuery(observationId, revision),
    enabled: heldByLinks && offersPublicLinks,
  })
  const activeLinks = links.data?.filter((link) => !link.expired).length

  function confirm() {
    withdraw.mutate(revision, {
      onSuccess: () => {
        toast.success(`Withdrew revision ${revision}`)
        onWithdrawn()
      },
      onError: (error) => toast.error(problemText(error, withdrawProblems)),
    })
  }

  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex flex-wrap gap-2">
        <Link
          to="/o/$observationId/rca/$revision"
          params={{ observationId, revision: String(revision) }}
          className={cn(buttonVariants({ variant: "outline", size: "sm" }))}
        >
          Open revision {revision}
        </Link>
        {canWithdraw || heldByLinks ? (
          <Button
            variant="outline"
            size="sm"
            disabled={heldByLinks || withdraw.isPending}
            onClick={() => setConfirming(true)}
          >
            Withdraw
          </Button>
        ) : null}
        {heldByLinks ? (
          <span className="self-center text-xs text-muted-foreground">
            {activeLinks === undefined
              ? "Held by links"
              : `Held by ${activeLinks} ${activeLinks === 1 ? "link" : "links"}`}
          </span>
        ) : null}
      </div>
      <AlertDialog open={confirming} onOpenChange={setConfirming}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Withdraw revision {revision}?</AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={confirm}>
              Withdraw revision
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
