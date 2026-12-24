async function* linesOf(
  body: AsyncIterable<Uint8Array>
): AsyncGenerator<string> {
  const decoder = new TextDecoder()
  let partial = ""
  let endedOnCr = false
  for await (const bytes of body) {
    const decoded = decoder.decode(bytes, { stream: true })
    if (decoded === "") {
      continue
    }
    const text: string =
      endedOnCr && decoded.startsWith("\n") ? decoded.slice(1) : decoded
    endedOnCr = text.endsWith("\r")
    const [head = "", ...rest] = text.split(/\r\n|\n|\r/)
    partial += head
    for (const next of rest) {
      yield partial
      partial = next
    }
  }
}

export async function* messageData(
  body: AsyncIterable<Uint8Array>
): AsyncGenerator<string> {
  let event = ""
  let data: string[] = []
  for await (const line of linesOf(body)) {
    if (line === "") {
      const text = data.join("\n")
      if (text !== "" && (event === "" || event === "message")) {
        yield text
      }
      event = ""
      data = []
      continue
    }
    const colon = line.indexOf(":")
    const field = colon === -1 ? line : line.slice(0, colon)
    const value = colon === -1 ? "" : line.slice(colon + 1).replace(/^ /, "")
    if (field === "data") {
      data.push(value)
    } else if (field === "event") {
      event = value
    }
  }
}
