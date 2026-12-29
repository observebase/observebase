import { useQueries } from "@tanstack/react-query"
import { useCallback, useEffect, useMemo, useState } from "react"

import { assetKeys } from "@/api/keys"

import type { PanelRendererProps } from "../types"
import type { AppTheme } from "./basemaps"
import { buildGazetteer, type Gazetteers } from "./gazetteer/lookup"
import { geoModel, layerNeeds, type GeoModel } from "./geo-model"
import {
  fetchGeojson,
  remoteGeojson,
  retryGeojson,
  type Feature,
  type RemoteGeojson,
} from "./layers/geojson"
import { atlasFeatures, type AtlasName } from "./world"

const geojsonStaleMs = 3_600_000

type Atlases = Partial<Record<AtlasName, Feature[]>>

function useAtlases(names: readonly AtlasName[]): Atlases {
  const [loaded, setLoaded] = useState<Atlases>({})
  useEffect(() => {
    let live = true
    for (const name of names) {
      atlasFeatures(name)
        .then((features) => {
          if (live) setLoaded((current) => ({ ...current, [name]: features }))
        })
        .catch(() => undefined)
    }
    return () => {
      live = false
    }
  }, [names])
  return loaded
}

function useRemoteGeojson(
  urls: readonly string[]
): Record<string, RemoteGeojson> {
  const combine = useCallback(
    (
      results: {
        status: "pending" | "success" | "error"
        data: Feature[] | undefined
        error: unknown
      }[]
    ) =>
      Object.fromEntries(
        urls.flatMap((url, index) => {
          const result = results[index]
          if (result === undefined) return []
          const entry: [string, RemoteGeojson] = [
            url,
            remoteGeojson(result, url),
          ]
          return [entry]
        })
      ),
    [urls]
  )
  return useQueries({
    queries: urls.map((url) => ({
      queryKey: assetKeys.geojson(url),
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        fetchGeojson(url, signal),
      staleTime: geojsonStaleMs,
      retry: retryGeojson,
    })),
    combine,
  })
}

export function useGeoModel(
  {
    frames,
    fields,
    display,
    zone,
    meta,
  }: Pick<
    PanelRendererProps,
    "frames" | "fields" | "display" | "zone" | "meta"
  >,
  theme: AppTheme
): GeoModel {
  const needs = useMemo(() => layerNeeds(display), [display])
  const atlases = useAtlases(needs.atlases)
  const remote = useRemoteGeojson(needs.urls)
  const gazetteers = useMemo(() => {
    const books: Gazetteers = {}
    for (const name of needs.atlases) {
      const features = atlases[name]
      if (features) books[name] = buildGazetteer(name, features)
    }
    return books
  }, [needs, atlases])
  const rangeStart = Date.parse(meta.from)
  const rangeEnd = Date.parse(meta.to)
  return useMemo(
    () =>
      geoModel(frames, fields, display, theme, {
        gazetteers,
        atlases,
        remote,
        time: Number.isNaN(rangeEnd) ? undefined : rangeEnd,
        from: Number.isNaN(rangeStart) ? undefined : rangeStart,
        zone,
      }),
    [
      frames,
      fields,
      display,
      theme,
      gazetteers,
      atlases,
      remote,
      rangeStart,
      rangeEnd,
      zone,
    ]
  )
}
