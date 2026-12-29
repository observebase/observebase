export class OutsideWorkspace extends Error {
  constructor() {
    super("signed in outside this workspace")
    this.name = "OutsideWorkspace"
  }
}
