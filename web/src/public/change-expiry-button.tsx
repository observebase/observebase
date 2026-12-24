import { useId, useRef, useState, type SubmitEvent } from "react"
import { LoaderCircleIcon } from "lucide-react"

import { problemText } from "@/api/errors"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"

import {
  expiryChoices,
  expiryDraft,
  expiryFor,
  expiryProblems,
  type ExpiryChoice,
} from "./public-links"

type Props = {
  prefix: string
  expiresAt: string | null
  pending: boolean
  onSave: (expiresAt: string | null) => Promise<unknown>
}

export function ChangeExpiryButton({
  prefix,
  expiresAt,
  pending,
  onSave,
}: Props) {
  const ids = useId()
  const trigger = useRef<HTMLButtonElement>(null)
  const [open, setOpen] = useState(false)
  const [choice, setChoice] = useState<ExpiryChoice>("none")
  const [date, setDate] = useState("")
  const [problem, setProblem] = useState<string | null>(null)

  function start() {
    const draft = expiryDraft(expiresAt)
    setChoice(draft.choice)
    setDate(draft.date)
    setProblem(null)
    setOpen(true)
  }

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (pending) return
    const chosen = expiryFor(choice, date)
    if (!chosen.ok) {
      setProblem(chosen.problem)
      return
    }
    setProblem(null)
    onSave(chosen.expiresAt).then(
      () => setOpen(false),
      (error: unknown) => setProblem(problemText(error, expiryProblems))
    )
  }

  return (
    <>
      <Button
        ref={trigger}
        variant="outline"
        size="sm"
        className="px-3 font-normal"
        aria-label={`Change when public link ${prefix} expires`}
        onClick={start}
      >
        Expiry
      </Button>
      <Dialog
        open={open}
        onOpenChange={(next) => {
          if (!next && !pending) setOpen(false)
        }}
      >
        <DialogContent finalFocus={trigger}>
          <form noValidate onSubmit={submit} className="grid gap-4">
            <DialogHeader>
              <DialogTitle>Change when this link expires</DialogTitle>
              <DialogDescription>
                <span className="font-mono text-xs">{prefix}</span>
              </DialogDescription>
            </DialogHeader>
            <Select
              items={expiryChoices}
              value={choice}
              onValueChange={(next) => {
                if (next !== null) setChoice(next)
              }}
            >
              <SelectTrigger id={`${ids}-expiry`} aria-label="Expires">
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false} align="start">
                {expiryChoices.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            {choice === "date" ? (
              <div className="flex flex-col gap-1">
                <label htmlFor={`${ids}-date`} className="text-xs">
                  Stops working after
                </label>
                <Input
                  id={`${ids}-date`}
                  type="date"
                  value={date}
                  onChange={(event) => setDate(event.target.value)}
                />
              </div>
            ) : null}
            {problem === null ? null : (
              <Alert variant="destructive">
                <AlertDescription>{problem}</AlertDescription>
              </Alert>
            )}
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={pending}
                onClick={() => setOpen(false)}
              >
                Cancel
              </Button>
              <Button type="submit" aria-busy={pending}>
                {pending ? (
                  <LoaderCircleIcon
                    aria-hidden="true"
                    className="motion-safe:animate-spin"
                  />
                ) : null}
                Save expiry
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  )
}
