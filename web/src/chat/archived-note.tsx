import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { Button } from "@/components/ui/button"

import { useUnarchiveChat } from "./chats-queries"

export function ArchivedNote({ chatId }: { chatId: string }) {
  const unarchive = useUnarchiveChat(chatId)
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2 rounded-card border px-3.5 py-3">
      <p className="min-w-0 text-13">
        This chat is archived. Unarchive it to write in it.
      </p>
      <Button
        type="button"
        variant="outline"
        size="sm"
        disabled={unarchive.isPending}
        onClick={() =>
          unarchive.mutate(undefined, {
            onError: (error) =>
              toast.error(
                problemText(error, {
                  fallback: "The chat could not be unarchived. Try again.",
                })
              ),
          })
        }
      >
        Unarchive
      </Button>
    </div>
  )
}
