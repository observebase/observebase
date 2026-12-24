import { useId, useState, type SubmitEvent } from "react"

import { Button } from "@/components/ui/button"
import { FieldError, invalidProps } from "@/components/ui/field-error"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { signInWithLink } from "@/lib/auth"
import { signInMessage } from "@/lib/sign-in-problem"

import type { OneTimeLink } from "./one-time-link"

export function LinkSignIn({
  link,
  onSignedIn,
}: {
  link: OneTimeLink
  onSignedIn: () => void
}) {
  const emailId = useId()
  const nameId = useId()
  const problemId = useId()
  const [email, setEmail] = useState("")
  const [name, setName] = useState("")
  const [pending, setPending] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)
  const setup = link.kind === "setup"
  const emailProblem = problem === "invalid_email" ? problem : null

  async function submit() {
    setPending(true)
    setProblem(null)
    const refused = await signInWithLink(
      setup ? { token: link.token, email, name } : { token: link.token }
    )
    setPending(false)
    if (refused === null) onSignedIn()
    else setProblem(refused)
  }

  function onSubmit(event: SubmitEvent) {
    event.preventDefault()
    if (!pending) void submit()
  }

  return (
    <form
      noValidate
      onSubmit={onSubmit}
      className="flex w-full flex-col gap-4 text-left"
    >
      <p className="text-center text-sm text-balance">
        {setup
          ? "This link creates the first Admin of this server."
          : "This link signs you in once."}
      </p>
      {setup ? (
        <>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={emailId}>Email</Label>
            <Input
              id={emailId}
              type="email"
              autoComplete="email"
              spellCheck={false}
              className="narrow:h-11"
              value={email}
              {...invalidProps(problemId, emailProblem)}
              onChange={(event) => setEmail(event.target.value)}
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={nameId}>Name</Label>
            <Input
              id={nameId}
              autoComplete="name"
              className="narrow:h-11"
              value={name}
              onChange={(event) => setName(event.target.value)}
            />
          </div>
        </>
      ) : null}
      {problem === null ? null : (
        <FieldError id={problemId}>{signInMessage(problem)}</FieldError>
      )}
      <Button type="submit" className="w-full" aria-disabled={pending}>
        {setup ? "Create the first Admin" : "Sign in"}
      </Button>
    </form>
  )
}
