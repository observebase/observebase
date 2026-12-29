import {
  useCallback,
  useId,
  useMemo,
  useRef,
  useState,
  type Dispatch,
} from "react"
import { SearchIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Label } from "@/components/ui/label"
import type { CodeEditorHandle } from "@/query-editor/code-editor"
import {
  findPanel,
  isDataPanel,
  isPanelQuery,
  panelTitle,
  reusesPanel,
  type Dashboard,
  type DatasourceVariable,
} from "@/spec"

import { DatasourceSelect } from "./datasource-select"
import { activeQueryIndex } from "./draft"
import { MetricsBrowser } from "./metrics-browser"
import type { ResolveDatasource } from "./query-row"
import { QueryRows } from "./query-rows"
import { rejectedQueryLines } from "./save-problem"

import type { EditorDraft, DraftAction } from "./draft"

export function useMetricsBrowser() {
  const [open, setOpen] = useState(false)
  const [activeRef, setActiveRef] = useState("")
  return {
    open,
    toggle: () => setOpen((current) => !current),
    activeRef,
    setActiveRef,
  }
}

export function QueriesColumn({
  spec,
  draft,
  dispatch,
  locked,
  resolveDatasource,
  issuesByQuery,
  onQueryRemoved,
  onInlineErrorChange,
  focusFirst,
  browser,
}: {
  spec: Dashboard
  draft: EditorDraft
  dispatch: Dispatch<DraftAction>
  locked: boolean
  resolveDatasource: ResolveDatasource
  issuesByQuery: ReturnType<typeof rejectedQueryLines>
  onQueryRemoved: (ref: string) => void
  onInlineErrorChange: (ref: string, shown: boolean) => void
  focusFirst: boolean
  browser: ReturnType<typeof useMetricsBrowser>
}) {
  const datasourceId = useId()
  const editorRefs = useRef<(CodeEditorHandle | null)[]>([])
  const datasourceVariables = useMemo(
    () =>
      (spec.variables ?? []).filter(
        (variable): variable is DatasourceVariable =>
          variable.type === "datasource"
      ),
    [spec.variables]
  )
  const sourceTitle = useCallback(
    (panelId: string) => {
      const found = findPanel(spec, panelId)
      return found ? panelTitle(found.panel) : panelId
    },
    [spec]
  )
  const data = isDataPanel(draft.panel) ? draft.panel : null
  const activeQuery = data
    ? activeQueryIndex(data.queries, browser.activeRef)
    : 0
  const active = data?.queries[activeQuery]
  const activeDatasource = resolveDatasource(
    (active && isPanelQuery(active) ? active.datasource : undefined) ??
      data?.datasource ??
      ""
  )

  return (
    <div className="flex min-w-0 flex-col gap-3">
      {data && !reusesPanel(data) ? (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Label htmlFor={datasourceId} className="text-13">
              Datasource
            </Label>
            <DatasourceSelect
              id={datasourceId}
              value={data.datasource ?? ""}
              variables={datasourceVariables}
              disabled={locked}
              onChange={(uid) => dispatch({ type: "setPanelDatasource", uid })}
            />
          </div>
          <Button
            variant="outline"
            aria-expanded={browser.open}
            onClick={browser.toggle}
          >
            <SearchIcon aria-hidden="true" className="size-[13px]" />
            Metrics and labels
          </Button>
        </div>
      ) : null}
      <QueryRows
        draft={draft.panel}
        base={draft.base}
        dispatch={dispatch}
        readOnly={locked}
        datasourceVariables={datasourceVariables}
        resolveDatasource={resolveDatasource}
        issuesByQuery={issuesByQuery}
        sourceTitle={sourceTitle}
        onActiveChange={browser.setActiveRef}
        onRemoved={onQueryRemoved}
        onInlineErrorChange={onInlineErrorChange}
        focusFirst={focusFirst}
        editorRefs={editorRefs}
        beforeAdd={
          browser.open && data ? (
            <MetricsBrowser
              datasourceUid={activeDatasource.uid}
              datasourceType={activeDatasource.type}
              onInsert={(plan) => {
                if (!locked) {
                  editorRefs.current[activeQuery]?.editAtCursor(plan)
                }
              }}
            />
          ) : null
        }
      />
    </div>
  )
}
