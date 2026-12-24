export function AgentDeleted({ kept }: { kept: boolean }) {
  return (
    <div className="mx-auto flex w-full max-w-3xl flex-col gap-2 py-4">
      <h1 className="text-lg font-semibold">This agent was deleted</h1>
      <p className="text-13 text-muted-foreground">
        {kept
          ? "Its chat and runs stay here, read only. No one can ask it anything new."
          : "Its runs are listed in its observation and in Audit."}
      </p>
    </div>
  )
}
