import { useEffect, useState } from "react"
import {
  createFileRoute,
  isRedirect,
  redirect,
  useLocation,
} from "@tanstack/react-router"

import { Wordmark } from "@/components/brand/wordmark"
import { buttonVariants } from "@/components/ui/button"
import { forgetHomeChecked } from "@/home/home-dashboard"
import {
  getSession,
  loginHref,
  sessionEnded,
  ssoHref,
  signInOptions,
  type SignInOptions,
} from "@/lib/auth"
import { signInAction, signInMessage } from "@/lib/sign-in-problem"
import { cn } from "@/lib/utils"
import { leavesBase } from "@/lib/workspace-base"
import { LinkSignIn } from "@/sign-in/link-sign-in"
import { oneTimeLink } from "@/sign-in/one-time-link"

type LoginSearch = {
  return_to?: string | undefined
  error?: string | undefined
}

const maxReturnToLength = 2048

function localPath(path: string | undefined): string {
  if (path === undefined || path.length > maxReturnToLength) return "/"
  if (!path.startsWith("/") || path[1] === "/") return "/"
  for (let i = 0; i < path.length; i++) {
    const code = path.charCodeAt(i)
    if (code <= 0x1f || code === 0x7f || code === 0x5c) return "/"
  }
  return path
}

export const Route = createFileRoute("/login")({
  validateSearch: (search: Record<string, unknown>): LoginSearch => ({
    return_to:
      typeof search.return_to === "string" ? search.return_to : undefined,
    error: typeof search.error === "string" ? search.error : undefined,
  }),
  beforeLoad: async ({ context, search }) => {
    let options: SignInOptions = {}
    try {
      const session = await getSession()
      if (session.authenticated) {
        const target = localPath(search.return_to)
        throw redirect({
          href: target,
          reloadDocument: leavesBase(target),
        })
      }
      forgetHomeChecked()
      context.queryClient.clear()
      options = await signInOptions(session)
    } catch (error) {
      if (isRedirect(error)) throw error
      return { sessionUnavailable: true, sessionEnded: false, options }
    }
    return {
      sessionUnavailable: false,
      sessionEnded: sessionEnded(),
      options,
    }
  },
  component: Login,
})

function SignInNotice({
  code,
  sessionEnded,
}: {
  code: string | undefined
  sessionEnded: boolean
}) {
  if (code) {
    const signInOffOnly = code === "sign_in_off"
    return (
      <p
        role={signInOffOnly ? undefined : "alert"}
        className={cn(
          "text-sm text-balance",
          !signInOffOnly && "text-destructive"
        )}
      >
        {signInMessage(code)}
      </p>
    )
  }
  return sessionEnded ? (
    <p role="status" className="text-sm">
      Your session was ended, so you were signed out. Sign in again to carry on.
    </p>
  ) : null
}

function SignInButtons({
  action,
  ssoLabel,
  ssoOnly,
  returnTo,
}: {
  action: ReturnType<typeof signInAction>
  ssoLabel: string | undefined
  ssoOnly: boolean
  returnTo: string
}) {
  const docs = action.kind === "docs"
  const oneButton = ssoOnly && !docs
  return (
    <>
      {oneButton ? null : (
        <a
          href={docs ? action.href : loginHref(returnTo)}
          className={cn(
            buttonVariants(docs ? { variant: "outline" } : {}),
            "w-full"
          )}
        >
          {action.label}
        </a>
      )}
      {ssoLabel === undefined ? null : (
        <a
          href={ssoHref(returnTo)}
          className={cn(
            buttonVariants(oneButton ? {} : { variant: "outline" }),
            "w-full"
          )}
        >
          Continue with {ssoLabel}
        </a>
      )}
    </>
  )
}

function Login() {
  const { return_to, error } = Route.useSearch()
  const { sessionUnavailable, sessionEnded, options } = Route.useRouteContext()
  const { ssoLabel, ssoOnly, signInOff } = options
  const navigate = Route.useNavigate()
  const hash = useLocation({ select: (location) => location.hash })
  const [link] = useState(() => oneTimeLink(hash))
  const code =
    error ??
    (sessionUnavailable
      ? "session_unavailable"
      : signInOff
        ? "sign_in_off"
        : undefined)
  const signInOffered = !sessionUnavailable && !signInOff

  useEffect(() => {
    if (link === null || hash === "") return
    void navigate({ search: (kept) => kept, hash: "", replace: true })
  }, [hash, link, navigate])

  useEffect(() => {
    const previous = document.title
    document.title = "Sign in - Observebase"
    return () => {
      document.title = previous
    }
  }, [])

  function signedIn() {
    const target = localPath(return_to)
    void navigate({ href: target, reloadDocument: leavesBase(target) })
  }

  return (
    <main className="flex flex-1 flex-col items-center justify-center p-6">
      <div className="flex w-full max-w-xs flex-col items-center gap-6 text-center">
        <h1>
          <Wordmark size={28} />
        </h1>
        <p className="text-sm text-balance text-muted-foreground">
          Where your team and its agents work through questions about your
          systems.
        </p>
        {link === null || signInOffered ? (
          <>
            <SignInNotice code={code} sessionEnded={sessionEnded} />
            <SignInButtons
              action={signInAction(code)}
              ssoLabel={ssoLabel}
              ssoOnly={ssoOnly === true}
              returnTo={localPath(return_to)}
            />
          </>
        ) : (
          <LinkSignIn link={link} onSignedIn={signedIn} />
        )}
      </div>
    </main>
  )
}
