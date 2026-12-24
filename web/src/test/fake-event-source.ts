type Listener = (event: Event) => void

export class FakeEventSource {
  static readonly CONNECTING = 0
  static readonly OPEN = 1
  static readonly CLOSED = 2
  static instances: FakeEventSource[] = []
  readyState = FakeEventSource.OPEN
  onerror: (() => void) | null = null
  closed = false
  readonly url: string
  private listeners = new Map<string, Listener[]>()

  constructor(url: string) {
    this.url = url
    FakeEventSource.instances.push(this)
  }

  addEventListener(name: string, listener: Listener) {
    this.listeners.set(name, [...(this.listeners.get(name) ?? []), listener])
  }

  close() {
    this.closed = true
    this.readyState = FakeEventSource.CLOSED
  }

  emit(name: string, data?: unknown) {
    const init: MessageEventInit<string> = {}
    if (data !== undefined) init.data = JSON.stringify(data)
    this.dispatch(new MessageEvent(name, init))
  }

  loseConnection() {
    this.dispatch(new Event("error"))
  }

  private dispatch(event: Event) {
    for (const listener of this.listeners.get(event.type) ?? []) listener(event)
  }

  static open(): FakeEventSource[] {
    return FakeEventSource.instances.filter((source) => !source.closed)
  }
}
