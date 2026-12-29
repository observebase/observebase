import { Component, type ReactNode } from "react"

import { couldNotLoad } from "@/lib/copy"
import { PanelErrorState } from "@/panels/panel-error"
import { RendererLoadError } from "@/panels/renderer-load"

type State = { failed: boolean; error: unknown }

type Props = {
  children: ReactNode
  subject?: string
  fallback?: ReactNode
  onRetry?: () => void
}

export class EditorBoundary extends Component<Props, State> {
  state: State = { failed: false, error: undefined }

  static getDerivedStateFromError(error: unknown): State {
    return { failed: true, error }
  }

  retry = () => {
    if (this.state.error instanceof RendererLoadError) location.reload()
    else {
      this.props.onRetry?.()
      this.setState({ failed: false, error: undefined })
    }
  }

  render() {
    if (!this.state.failed) return this.props.children
    const { subject = "the panel editor", fallback = null } = this.props
    return (
      <>
        <PanelErrorState
          title={couldNotLoad(subject)}
          error={this.state.error}
          onRetry={this.retry}
          retryLabel={
            this.state.error instanceof RendererLoadError
              ? "Reload page"
              : "Retry"
          }
        />
        {fallback}
      </>
    )
  }
}
