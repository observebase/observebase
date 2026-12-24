import { ApiError, loadProblemText } from "@/api/errors"
import { addressProblem } from "@/lib/address-problem"

import type {
  CreateProviderBody,
  ModelProvider,
  ProviderKind,
  UpdateProviderBody,
} from "./queries"

export const providerKinds: { value: ProviderKind; label: string }[] = [
  { value: "anthropic", label: "Anthropic" },
  { value: "openai", label: "OpenAI" },
  {
    value: "openai_compatible",
    label: "OpenAI-compatible (vLLM, Ollama, gateway)",
  },
]

const efforts: Record<ProviderKind, string[]> = {
  anthropic: ["low", "medium", "high", "xhigh", "max"],
  openai: ["none", "minimal", "low", "medium", "high", "xhigh"],
  openai_compatible: ["none", "minimal", "low", "medium", "high", "xhigh"],
}

export function effortsOf(kind: ProviderKind): string[] {
  return efforts[kind]
}

export function defaultEffortLabel(kind: ProviderKind): string {
  return kind === "anthropic" ? "Medium (default)" : "Provider's default"
}

export function isProviderKind(value: string): value is ProviderKind {
  return providerKinds.some((kind) => kind.value === value)
}

export function kindLabel(kind: ProviderKind): string {
  return providerKinds.find((one) => one.value === kind)?.label ?? kind
}

export type ProviderInput = {
  kind: ProviderKind
  label: string
  baseURL: string
  apiKey: string
  clearKey: boolean
  models: string
  defaultEffort: string
}

export type ProviderProblems = Partial<
  Record<"label" | "baseURL" | "apiKey" | "models", string>
>

const maxLabelCharacters = 60
const maxBaseURLBytes = 2000
const maxKeyCharacters = 4096
const maxModels = 50
const maxModelCharacters = 100

export const emptyInput: ProviderInput = {
  kind: "openai_compatible",
  label: "",
  baseURL: "",
  apiKey: "",
  clearKey: false,
  models: "",
  defaultEffort: "",
}

export function inputOf(provider: ModelProvider): ProviderInput {
  return {
    kind: provider.kind,
    label: provider.label,
    baseURL: provider.base_url ?? "",
    apiKey: "",
    clearKey: false,
    models: provider.models.join("\n"),
    defaultEffort: provider.default_effort ?? "",
  }
}

export function modelList(text: string): string[] {
  return text
    .split(/[\s,]+/)
    .map((name) => name.trim())
    .filter((name) => name !== "")
}

export function providerProblems(
  input: ProviderInput,
  stored: ModelProvider | undefined
): ProviderProblems {
  const problems: ProviderProblems = {}
  const label = input.label.trim()
  if (label === "") problems.label = "Enter a name."
  else if (Array.from(label).length > maxLabelCharacters) {
    problems.label = `The name can be at most ${maxLabelCharacters} characters.`
  }
  const baseURL = input.baseURL.trim()
  if (baseURL === "") {
    if (input.kind === "openai_compatible") {
      problems.baseURL = "Enter the address the provider is called at."
    }
  } else {
    const found = addressProblem(baseURL, {
      example: "http://vllm.internal:8000/v1",
      noun: "URL",
      maxBytes: maxBaseURLBytes,
    })
    if (found !== undefined) problems.baseURL = found
  }
  const key = input.apiKey.trim()
  const keyKept = stored?.key_set === true && !input.clearKey
  if (key === "" && input.kind !== "openai_compatible" && !keyKept) {
    problems.apiKey = "Enter the provider's API key."
  } else if (key.length > maxKeyCharacters) {
    problems.apiKey = `The key can be at most ${maxKeyCharacters} characters.`
  }
  const models = modelList(input.models)
  if (models.length > maxModels) {
    problems.models = `List at most ${maxModels} models.`
  } else if (new Set(models).size !== models.length) {
    problems.models = "A model is listed twice."
  } else if (models.some((name) => name.length > maxModelCharacters)) {
    problems.models = `A model name can be at most ${maxModelCharacters} characters.`
  }
  return problems
}

export function createBody(input: ProviderInput): CreateProviderBody {
  const body: CreateProviderBody = {
    kind: input.kind,
    label: input.label.trim(),
    models: modelList(input.models),
  }
  if (input.baseURL.trim() !== "") body.base_url = input.baseURL.trim()
  if (input.apiKey.trim() !== "") body.api_key = input.apiKey.trim()
  if (input.defaultEffort !== "") body.default_effort = input.defaultEffort
  return body
}

export function updateBody(
  input: ProviderInput,
  stored: ModelProvider
): UpdateProviderBody {
  const body: UpdateProviderBody = {}
  const models = modelList(input.models)
  if (input.label.trim() !== stored.label) body.label = input.label.trim()
  if (input.baseURL.trim() !== (stored.base_url ?? "")) {
    body.base_url = input.baseURL.trim()
  }
  if (models.join("\n") !== stored.models.join("\n")) body.models = models
  if (input.defaultEffort !== (stored.default_effort ?? "")) {
    body.default_effort = input.defaultEffort
  }
  if (input.apiKey.trim() !== "") body.api_key = input.apiKey.trim()
  else if (input.clearKey) body.api_key = ""
  return body
}

export function providerProblemText(error: unknown): string {
  if (!(error instanceof ApiError)) return loadProblemText(error)
  switch (error.code) {
    case "secret_key_missing":
      return "Set OBSERVEBASE_SECRET_KEY on the server and restart."
    case "label_taken":
      return "Another provider already has that name."
    case "provider_in_use":
      return error.message
    case "too_many_model_providers":
      return "At most 20 providers can be added. Remove one first."
    case "outbound_domain_not_allowed":
      return `${error.message} OBSERVEBASE_OUTBOUND_DOMAINS on the server sets that list, so add the domain there.`
  }
  return error.message
}
