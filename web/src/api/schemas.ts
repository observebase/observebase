type ApiSchemas = typeof import("./schema.zod.gen")

let loaded: ApiSchemas | undefined
let loading: Promise<ApiSchemas> | undefined

export function loadApiSchemas(): Promise<ApiSchemas> {
  loading ??= import("./schema.zod.gen").then((module) => {
    loaded = module
    return module
  })
  return loading
}

export function withApiSchemas(read: (schemas: ApiSchemas) => void): void {
  if (loaded !== undefined) read(loaded)
  else void loadApiSchemas().then(read)
}
