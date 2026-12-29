import { useEffect, useEffectEvent, useState } from "react"
import { SearchIcon } from "lucide-react"

import { Input } from "@/components/ui/input"

const searchDelayMs = 300

type Props = {
  label: string
  value: string | undefined
  onCommit: (q: string | undefined) => void
}

export function SearchField({ label, value, onCommit }: Props) {
  const [text, setText] = useState(value ?? "")
  const [shown, setShown] = useState(value)
  if (value !== shown) {
    setShown(value)
    if ((value ?? "") !== text.trim()) setText(value ?? "")
  }

  const commit = useEffectEvent((typed: string) =>
    onCommit(typed === "" ? undefined : typed)
  )
  useEffect(() => {
    const typed = text.trim()
    if (typed === (value ?? "")) return
    const timer = setTimeout(() => commit(typed), searchDelayMs)
    return () => clearTimeout(timer)
  }, [text, value])

  return (
    <div className="relative min-w-[200px] flex-1">
      <SearchIcon
        aria-hidden="true"
        className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground"
      />
      <Input
        type="search"
        aria-label={label}
        placeholder={label}
        autoComplete="off"
        maxLength={200}
        value={text}
        onChange={(event) => setText(event.target.value)}
        className="pl-8"
      />
    </div>
  )
}
