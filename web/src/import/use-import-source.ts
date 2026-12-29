import { useEffect, useRef, useState } from "react"

import {
  adminOnlyLinkText,
  fetchGrafanaLink,
  linkFailureText,
  looksLikeLink,
} from "./grafana-link"
import { newSource, type Mapping, type Source } from "./queries"
import {
  MAX_FILE_BYTES,
  MAX_IMPORT_BYTES,
  TOO_LARGE_MESSAGE,
  UNREADABLE_MESSAGE,
  exceedsImportLimit,
  requestBytes,
} from "./read-source"

const noMapping: Mapping = {}

export function useImportSource({
  admin,
  saving,
  onChange,
}: {
  admin: boolean
  saving: boolean
  onChange: () => void
}) {
  const [source, setSource] = useState<Source | null>(null)
  const [fetching, setFetching] = useState(false)
  const [mapping, setMapping] = useState<Mapping>(noMapping)
  const [refusal, setRefusal] = useState<string | null>(null)
  const savingNow = useRef(saving)
  useEffect(() => {
    savingNow.current = saving
  })

  function replaceSource(next: Source | null, problem: string | null) {
    if (savingNow.current) return
    onChange()
    setSource(next)
    setMapping(noMapping)
    setRefusal(problem)
  }

  function refuse(message: string) {
    replaceSource(null, message)
  }

  function accept(name: string, text: string, pasted: boolean) {
    if (exceedsImportLimit(text)) refuse(TOO_LARGE_MESSAGE)
    else replaceSource(newSource(name, text, pasted), null)
  }

  async function acceptFile(file: File) {
    if (file.size > MAX_FILE_BYTES) {
      refuse(TOO_LARGE_MESSAGE)
      return
    }
    let text: string
    try {
      text = await file.text()
    } catch {
      refuse(UNREADABLE_MESSAGE)
      return
    }
    accept(file.name, text, false)
  }

  function acceptJson(text: string) {
    accept("Pasted JSON", text, true)
  }

  async function acceptLink(url: string) {
    if (!admin) {
      refuse(adminOnlyLinkText)
      return
    }
    setFetching(true)
    try {
      const dashboard = await fetchGrafanaLink(url)
      accept(dashboard.title, dashboard.json, true)
    } catch (error) {
      refuse(linkFailureText(error))
    } finally {
      setFetching(false)
    }
  }

  function pickDatasource(key: string, uid: string) {
    if (!source) return
    const next = { ...mapping, [key]: uid }
    if (requestBytes(source.text, next) > MAX_IMPORT_BYTES) {
      setRefusal(TOO_LARGE_MESSAGE)
      return
    }
    setRefusal(null)
    onChange()
    setMapping(next)
  }

  return {
    source,
    fetching,
    mapping,
    refusal,
    acceptFile: (file: File) => void acceptFile(file),
    acceptJson,
    acceptPasted: (text: string) => {
      if (looksLikeLink(text)) void acceptLink(text.trim())
      else acceptJson(text)
    },
    pickDatasource,
    clearMapping: () => setMapping(noMapping),
    startOver: () => replaceSource(null, null),
  }
}
