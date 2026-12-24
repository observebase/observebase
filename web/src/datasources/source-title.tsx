import { TopRowTitle, topRowTitleClass } from "@/shell/top-row-title"

import type { DatasourceStatus } from "./queries"
import { usePublishSourceLanguage } from "./source-language-store"
import { sourceLanguage, type ExploreKind } from "./sources"

export function SourceTitle({
  kind,
  source,
  language = sourceLanguage(kind, source),
}: {
  kind: ExploreKind
  source: DatasourceStatus
  language?: string | undefined
}) {
  usePublishSourceLanguage(source.uid, language)
  return (
    <TopRowTitle>
      <span aria-current="page" className={topRowTitleClass}>
        {source.name}
      </span>
    </TopRowTitle>
  )
}
