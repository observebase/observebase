import { ResultCard } from "./result-card"
import type { ExplorerOrigin, RunResult } from "./result-model"

export function ResultCards({
  cards,
  origin,
}: {
  cards: readonly RunResult[] | undefined
  origin: ExplorerOrigin | null
}) {
  if (cards === undefined || cards.length === 0) return null
  return (
    <div className="flex flex-col gap-2">
      {cards.map((card) => (
        <ResultCard
          key={[
            card.datasource_uid,
            card.language,
            card.query,
            card.from,
            card.to,
          ].join("\u0000")}
          result={card}
          origin={origin}
        />
      ))}
    </div>
  )
}
