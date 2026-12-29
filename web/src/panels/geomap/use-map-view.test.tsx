import { useState } from "react"
import { act, fireEvent, render, screen } from "@testing-library/react"
import { expect, it } from "vitest"

import { useMapView } from "./use-map-view"

const initial = { center: { x: 0.5, y: 0.5 }, zoom: 3 }
const limits = {}
const onMove = () => {}

function Map({ located }: { located: boolean }) {
  const [surface, setSurface] = useState<SVGSVGElement | null>(null)
  const { zoomBy } = useMapView({
    surface,
    initial,
    width: 600,
    height: 300,
    limits,
    wheelZoom: true,
    stateScope: "test",
    shared: false,
    onMove,
  })
  return (
    <>
      <button onClick={() => zoomBy(1)}>Zoom in</button>
      {located ? <svg ref={setSurface} data-testid="map" /> : null}
    </>
  )
}

it("zooms with the wheel after a moved map lost its data and got it back", () => {
  const { rerender } = render(<Map located />)
  act(() => screen.getByRole("button", { name: "Zoom in" }).click())
  rerender(<Map located={false} />)
  rerender(<Map located />)
  const unhandled = fireEvent.wheel(screen.getByTestId("map"), { deltaY: -100 })
  expect(unhandled).toBe(false)
})
