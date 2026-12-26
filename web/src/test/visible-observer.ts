type VisibleCallback = (entries: { isIntersecting: boolean }[]) => void

export class VisibleObserver {
  private readonly callback: VisibleCallback
  constructor(callback: VisibleCallback) {
    this.callback = callback
  }
  observe() {
    queueMicrotask(() => this.callback([{ isIntersecting: true }]))
  }
  unobserve() {}
  disconnect() {}
}
