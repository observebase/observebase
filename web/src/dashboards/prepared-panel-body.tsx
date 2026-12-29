import type { ComponentProps } from "react"

import { PanelBody, StaticPanelBody } from "@/panels/panel-body"
import { isRenderable, isStaticPanel } from "@/panels"

import type { usePreparedPanel } from "./use-prepared-panel"

type BodyProps = ComponentProps<typeof PanelBody>

type Props = Omit<
  BodyProps,
  "panel" | "data" | "reusedFilter" | "from" | "to"
> & {
  from: string
  to: string
  prepared: ReturnType<typeof usePreparedPanel>
  data: BodyProps["data"] | undefined
}

export function PreparedPanelBody({
  prepared: { panel, dataPanel, reusedFilter },
  data,
  ...drawn
}: Props) {
  return (
    <>
      {dataPanel && data ? (
        <PanelBody
          {...drawn}
          panel={dataPanel}
          data={data}
          {...(reusedFilter === undefined ? {} : { reusedFilter })}
        />
      ) : null}
      {isStaticPanel(panel) && isRenderable(panel.type) ? (
        <StaticPanelBody
          panel={panel}
          width={drawn.width}
          height={drawn.height}
          vars={drawn.vars}
          from={drawn.from}
          to={drawn.to}
        />
      ) : null}
    </>
  )
}
