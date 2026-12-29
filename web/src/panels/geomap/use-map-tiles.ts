import { useQuery } from "@tanstack/react-query"
import { useMatch } from "@tanstack/react-router"
import { useEffect, useMemo, useState } from "react"

import { roleAtLeast } from "@/lib/roles"
import { outboundDomainsQuery } from "@/settings/outbound-domains"

import {
  outlineAttribution,
  tileAccess,
  type Basemap,
  type TileAccess,
  type TileSource,
} from "./basemaps"
import type { DrawnLayer } from "./geo-model"
import { worldOutline } from "./world"

function unique(values: readonly string[]): string[] {
  return [...new Set(values)]
}

function useOutline(enabled: boolean): string {
  const [outline, setOutline] = useState("")
  useEffect(() => {
    if (!enabled) return
    let live = true
    worldOutline()
      .then((path) => {
        if (live) setOutline(path)
      })
      .catch(() => undefined)
    return () => {
      live = false
    }
  }, [enabled])
  return outline
}

export function useMapTiles(basemap: Basemap, layers: readonly DrawnLayer[]) {
  const tileSources = [
    ...(basemap.kind === "tiles" ? [basemap.source] : []),
    ...layers.flatMap((layer) =>
      layer.kind === "tiles" ? [layer.source] : []
    ),
  ]
  const role = useMatch({ from: "/_authed", shouldThrow: false })?.context
    .principal.role
  const mayListDomains = role !== undefined && roleAtLeast(role, "editor")
  const domains = useQuery({
    ...outboundDomainsQuery(),
    enabled: tileSources.length > 0 && mayListDomains,
    staleTime: 60_000,
  })
  const patterns = useMemo(
    () => domains.data?.domains.map((entry) => entry.domain),
    [domains.data]
  )
  const accessOf = (source: TileSource): TileAccess =>
    mayListDomains ? tileAccess(source, patterns) : { state: "allowed" }
  const blocked = tileSources
    .map(accessOf)
    .find((access) => access.state === "blocked")
  const basemapTiles =
    basemap.kind === "tiles" && accessOf(basemap.source).state === "allowed"
      ? basemap.source
      : null
  const drawOutline =
    basemap.kind === "outline" ||
    basemap.kind === "unusable" ||
    (basemap.kind === "tiles" && basemapTiles === null)
  const outline = useOutline(drawOutline)
  const allowedLayers = layers.filter(
    (layer) =>
      layer.kind !== "tiles" || accessOf(layer.source).state === "allowed"
  )
  const attributions = unique([
    ...(drawOutline ? [outlineAttribution] : []),
    ...(basemapTiles ? [basemapTiles.attribution] : []),
    ...allowedLayers.flatMap((layer) =>
      layer.kind === "tiles" ? [layer.source.attribution] : []
    ),
  ])
  return {
    basemapTiles,
    outline: drawOutline ? outline : null,
    allowedLayers,
    blockedHost: blocked?.state === "blocked" ? blocked.host : null,
    attributions,
  }
}
