import { describe, expect, it, vi } from 'vitest'

// sigma/rendering reads WebGL2's constants when it loads, and Vitest has no WebGL; any number does for
// the shapes' names and source, which is all this suite reads.
vi.hoisted(() => {
  Object.assign(globalThis, { WebGL2RenderingContext: new Proxy({}, { get: () => 0 }) })
})
import { TYPE_SHAPES } from './workItemGraphPaint'
import { nodeShapes, sdfHexagon } from './workItemGraphShapes'

describe('nodeShapes', () => {
  it('registers every shape a type draws with, the circle first as the default', () => {
    const names = nodeShapes().map((s) => s.name)
    expect(names[0]).toBe('circle')
    for (const { shape } of TYPE_SHAPES) expect(names).toContain(shape)
  })
})

describe('sdfHexagon', () => {
  it("follows Sigma's custom-shape contract", () => {
    const hex = sdfHexagon()
    expect(hex.name).toBe('hexagon')
    expect(hex.glsl).toContain('float sdf_hexagon(vec2 uv, float size)')
    expect(hex.uniforms).toEqual([])
    expect(hex.inradiusFactor).toBeCloseTo(Math.sqrt(3) / 2)
  })
})
