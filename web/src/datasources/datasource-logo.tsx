import { cn } from "@/lib/utils"

import clickhouse from "./logos/clickhouse.svg"
import elasticsearch from "./logos/elasticsearch.svg"
import jaeger from "./logos/jaeger.svg"
import loki from "./logos/loki.svg"
import opensearchDark from "./logos/opensearch-mark-dark.svg"
import opensearch from "./logos/opensearch-mark.svg"
import prometheus from "./logos/prometheus.svg"
import tempo from "./logos/tempo.svg"

type Logo = { light: string; dark?: string }

const logos = new Map<string, Logo>([
  ["prometheus", { light: prometheus }],
  ["clickhouse", { light: clickhouse }],
  ["loki", { light: loki }],
  ["tempo", { light: tempo }],
  ["jaeger", { light: jaeger }],
  ["elasticsearch", { light: elasticsearch }],
  ["opensearch", { light: opensearch, dark: opensearchDark }],
])

const logoClass = "size-3.5 shrink-0 object-contain"

export function DatasourceLogo({ type }: { type: string }) {
  const logo = logos.get(type)
  if (logo === undefined) return null
  if (logo.dark === undefined) {
    return (
      <img src={logo.light} alt="" aria-hidden="true" className={logoClass} />
    )
  }
  return (
    <>
      <img
        src={logo.light}
        alt=""
        aria-hidden="true"
        className={cn(logoClass, "dark:hidden")}
      />
      <img
        src={logo.dark}
        alt=""
        aria-hidden="true"
        className={cn(logoClass, "hidden dark:block")}
      />
    </>
  )
}
