import { lazy, Suspense, type ReactNode } from "react"
import type { QueryClient } from "@tanstack/react-query"
import {
  Link,
  Outlet,
  createRootRouteWithContext,
  useRouter,
  type ErrorComponentProps,
} from "@tanstack/react-router"

import { Button, buttonVariants } from "@/components/ui/button"
import { useDockPanelShown } from "@/components/dock/open-panels"
import { LiveToaster, Toaster } from "@/components/ui/sonner"
import { TooltipProvider } from "@/components/ui/tooltip"
import { couldNotLoad } from "@/lib/copy"
import { cn } from "@/lib/utils"
import { useFocusAfterNavigation } from "@/shell/focus-after-navigation"
import { OutsideWorkspace } from "@/shell/outside-workspace-error"

const WorkspaceUnavailablePage = lazy(() =>
  import("@/shell/suspended-workspace").then((screen) => ({
    default: screen.WorkspaceUnavailablePage,
  }))
)

export const Route = createRootRouteWithContext<{
  queryClient: QueryClient
}>()({
  component: RootLayout,
  notFoundComponent: NotFound,
  errorComponent: RootError,
})

function Shell({ children }: { children: ReactNode }) {
  return (
    <div className="flex min-h-svh flex-col bg-background text-foreground">
      {children}
    </div>
  )
}

const dockFooterClearance = 80

function RootLayout() {
  useFocusAfterNavigation()
  const dockShown = useDockPanelShown()
  const bottom = dockShown ? dockFooterClearance : 16
  return (
    <Shell>
      <TooltipProvider>
        <Outlet />
      </TooltipProvider>
      <Toaster
        position="bottom-right"
        offset={{ right: 16, bottom }}
        mobileOffset={{ right: 16, left: 16, bottom }}
        duration={5000}
        closeButton
      />
      <LiveToaster />
    </Shell>
  )
}

function NotFound() {
  return (
    <main className="flex flex-1 flex-col items-center justify-center gap-4 p-6 text-center">
      <h1 className="text-2xl font-semibold">Page not found</h1>
      <p className="text-sm text-muted-foreground">
        There is nothing at this address.
      </p>
      <Link to="/" className={cn(buttonVariants({ variant: "outline" }))}>
        Back to home
      </Link>
    </main>
  )
}

function RootError({ error, reset }: ErrorComponentProps) {
  const router = useRouter()
  if (error instanceof OutsideWorkspace) {
    return (
      <Shell>
        <Suspense>
          <WorkspaceUnavailablePage />
        </Suspense>
      </Shell>
    )
  }
  return (
    <Shell>
      <main className="flex flex-1 flex-col items-center justify-center gap-4 p-6 text-center">
        <h1 className="text-2xl font-semibold">Something went wrong</h1>
        <p className="text-sm text-muted-foreground">
          {couldNotLoad("the page")}.
        </p>
        <Button
          variant="outline"
          onClick={() => {
            reset()
            void router.invalidate()
          }}
        >
          Retry
        </Button>
      </main>
    </Shell>
  )
}
