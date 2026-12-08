// Web Worker: answers each LayoutRequest with a LayoutResponse carrying the
// same id, so the memory graph's ForceAtlas2 run stays off the main thread.
import {
  computeLayout,
  layoutIterations,
  type LayoutRequest,
  type LayoutResponse,
} from '@/utils/memoryGraphLayout'

// Typed locally: the app's tsconfig has no `webworker` lib.
const scope = self as unknown as {
  onmessage: ((event: MessageEvent<LayoutRequest>) => void) | null
  postMessage(message: LayoutResponse): void
}

scope.onmessage = (event) => {
  const { id, input, iterations } = event.data
  const positions = computeLayout(input, iterations ?? layoutIterations(input.nodes.length))
  scope.postMessage({ id, positions })
}
