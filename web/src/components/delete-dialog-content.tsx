import type { ReactNode, RefObject } from "react"

import { Alert, AlertDescription } from "@/components/ui/alert"
import {
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"

export function DeleteDialogContent({
  name,
  actionLabel,
  problem,
  isDeleting,
  finalFocus,
  onConfirm,
  children,
}: {
  name: string
  actionLabel: string
  problem: string | null
  isDeleting: boolean
  finalFocus: RefObject<HTMLElement | null>
  onConfirm: () => void
  children: ReactNode
}) {
  return (
    <AlertDialogContent finalFocus={finalFocus}>
      <AlertDialogHeader>
        <AlertDialogTitle className="wrap-anywhere">
          Delete {name}?
        </AlertDialogTitle>
        <AlertDialogDescription>{children}</AlertDialogDescription>
      </AlertDialogHeader>
      {problem === null ? null : (
        <Alert variant="destructive">
          <AlertDescription>{problem}</AlertDescription>
        </Alert>
      )}
      <AlertDialogFooter>
        <AlertDialogCancel aria-disabled={isDeleting}>Cancel</AlertDialogCancel>
        <AlertDialogAction
          variant="destructive"
          disabled={isDeleting}
          focusableWhenDisabled
          aria-busy={isDeleting}
          onClick={onConfirm}
        >
          {actionLabel}
        </AlertDialogAction>
      </AlertDialogFooter>
    </AlertDialogContent>
  )
}
