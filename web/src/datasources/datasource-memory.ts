import * as z from "zod/mini"
import { create } from "zustand"

import { parseJson, validItems } from "@/lib/parse"
import { workspaceKey } from "@/lib/workspace-base"

import type { ExploreKind } from "./sources"

const storageKey = workspaceKey("observebase-explore-datasource")
const rememberedCap = 20

type Memory = Record<ExploreKind, string[]>

const uidList = z.catch(
  z.pipe(
    validItems(z.string()),
    z.transform((uids) => uids.slice(0, rememberedCap))
  ),
  []
)

const storedMemory = z.object({
  logs: uidList,
  traces: uidList,
  metrics: uidList,
})

function emptyMemory(): Memory {
  return { logs: [], traces: [], metrics: [] }
}

export function parseMemory(raw: string | null): Memory {
  return parseJson(storedMemory, raw, emptyMemory())
}

export function rememberIn(list: readonly string[], uid: string): string[] {
  return [uid, ...list.filter((other) => other !== uid)].slice(0, rememberedCap)
}

function read(): string | null {
  try {
    return localStorage.getItem(storageKey)
  } catch {
    return null
  }
}

function write(memory: Memory) {
  try {
    localStorage.setItem(storageKey, JSON.stringify(memory))
  } catch {
    return
  }
}

type MemoryState = Memory & {
  atLoad: Memory
  remember: (kind: ExploreKind, uid: string) => void
}

export const useSourceMemory = create<MemoryState>((set, get) => {
  const stored = parseMemory(read())
  return {
    ...stored,
    atLoad: stored,
    remember: (kind, uid) => {
      const { logs, traces, metrics } = get()
      const next = {
        logs,
        traces,
        metrics,
        [kind]: rememberIn(get()[kind], uid),
      }
      write(next)
      set(next)
    },
  }
})

export function recentSources(kind: ExploreKind): string[] {
  return useSourceMemory.getState()[kind]
}
