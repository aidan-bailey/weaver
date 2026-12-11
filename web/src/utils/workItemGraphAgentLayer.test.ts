import { describe, expect, it } from 'vitest'
import { AGENT_MARKS } from './workItemGraphAgents'
import { AGENT_GLYPH, layerAgentMark } from './workItemGraphAgentLayer'

const layer = layerAgentMark({ glyphAttribute: 'agentGlyph', inkAttribute: 'agentInk', box: 0.4 })

describe('layerAgentMark', () => {
  it("samples no texture, so Sigma's picking pass has nothing to read back from its own framebuffer", () => {
    expect(layer.uniforms).toEqual([])
    expect(layer.lifecycle).toBeUndefined()
    expect(layer.glsl).not.toMatch(/sampler|texture\(/)
  })

  it('reads its glyph and its ink from the node variables it is given', () => {
    expect(layer.attributes.map((a) => [a.name, a.source, a.size])).toEqual([
      ['agentMarkGlyph', 'agentGlyph', 1],
      ['agentMarkInk', 'agentInk', 4],
    ])
    expect(layer.attributes[1].normalized).toBe(true)
  })

  it("names its function and parameters as Sigma's generator calls them", () => {
    expect(layer.name).toBe('agentMark')
    expect(layer.glsl).toContain('vec4 layer_agentMark(float v_agentMarkGlyph, vec4 v_agentMarkInk)')
  })

  it('draws each mark with a glyph of its own, and glyph 0 draws none', () => {
    const codes = AGENT_MARKS.map((m) => AGENT_GLYPH[m])
    expect(new Set(codes).size).toBe(AGENT_MARKS.length)
    expect(codes).not.toContain(0)
    for (const code of codes) expect(layer.glsl).toContain(`glyph == ${code}`)
  })

  it("sizes the glyph's box by its share of the node's radius", () => {
    expect(layer.glsl).toContain('2.5000')
    expect(layerAgentMark({ glyphAttribute: 'g', inkAttribute: 'i', box: 0.5 }).glsl).toContain('2.0000')
  })
})
