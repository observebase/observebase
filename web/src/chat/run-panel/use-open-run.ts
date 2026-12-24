import { useNavigate } from "@tanstack/react-router"

export function useOpenRun(): (runId: string) => void {
  const navigate = useNavigate({ from: "/chats/$chatId" })
  return (runId) =>
    void navigate({ search: (previous) => ({ ...previous, run: runId }) })
}

export function useCloseRun(): () => void {
  const navigate = useNavigate({ from: "/chats/$chatId" })
  return () =>
    void navigate({
      search: (previous) => ({
        ...previous,
        run: undefined,
        runView: undefined,
      }),
    })
}

export function useRunPageView(): (page: boolean) => void {
  const navigate = useNavigate({ from: "/chats/$chatId" })
  return (page) =>
    void navigate({
      search: (previous) => ({
        ...previous,
        runView: page ? ("page" as const) : undefined,
      }),
    })
}
