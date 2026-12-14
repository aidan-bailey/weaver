import type { FragmentLayer } from 'sigma/rendering'
import type { AgentMark } from './workItemGraphAgents'

/** Each mark's glyph code in the canvas's `agentGlyph` variable; 0 draws none. */
export const AGENT_GLYPH: Readonly<Record<AgentMark, number>> = { working: 1, waiting: 2, finished: 3, stalled: 4 }

// WebGL's type enums, literal so the module loads where WebGL2RenderingContext doesn't exist (Vitest).
const FLOAT = 0x1406
const UNSIGNED_BYTE = 0x1401

export interface AgentMarkLayerOptions {
  /** The node variable holding the glyph code (`AGENT_GLYPH`). */
  glyphAttribute: string
  /** The node variable holding the glyph's colour. */
  inkAttribute: string
  /**
   * The node variable holding the half-width of the glyph's square box, as a share of the node's
   * radius (its bands included). Per node, so a shape drawn larger than its circle keeps the glyph's
   * pixel size.
   */
  boxAttribute: string
}

/**
 * The agent mark, drawn over a node's disc as signed-distance shapes. It samples no texture:
 * Sigma runs a layer's `beforeRender` hook for the visible pass only, so a sampler that hook sets
 * (`@sigma/node-image`'s) reads texture unit 0 in the picking pass, where Sigma leaves the picking
 * framebuffer's own texture; WebGL refuses that draw, and no node can be hovered or clicked.
 *
 * The shapes are the legend's SVG glyphs (`agentMarkImage`), in the same 64-unit box, y down.
 */
export function layerAgentMark({ glyphAttribute, inkAttribute, boxAttribute }: AgentMarkLayerOptions): FragmentLayer {
  const g = AGENT_GLYPH
  return {
    name: 'agentMark',
    uniforms: [],
    attributes: [
      { name: 'agentMarkGlyph', size: 1, type: FLOAT, source: glyphAttribute },
      { name: 'agentMarkInk', size: 4, type: UNSIGNED_BYTE, normalized: true, source: inkAttribute },
      { name: 'agentMarkBox', size: 1, type: FLOAT, source: boxAttribute },
    ],
    glsl: /* glsl */ `
float agentMarkSegment(vec2 p, vec2 a, vec2 b) {
  vec2 pa = p - a, ba = b - a;
  float h = clamp(dot(pa, ba) / dot(ba, ba), 0.0, 1.0);
  return length(pa - ba * h);
}

float agentMarkTriangle(vec2 p, vec2 p0, vec2 p1, vec2 p2) {
  vec2 e0 = p1 - p0, e1 = p2 - p1, e2 = p0 - p2;
  vec2 v0 = p - p0, v1 = p - p1, v2 = p - p2;
  vec2 q0 = v0 - e0 * clamp(dot(v0, e0) / dot(e0, e0), 0.0, 1.0);
  vec2 q1 = v1 - e1 * clamp(dot(v1, e1) / dot(e1, e1), 0.0, 1.0);
  vec2 q2 = v2 - e2 * clamp(dot(v2, e2) / dot(e2, e2), 0.0, 1.0);
  float s = sign(e0.x * e2.y - e0.y * e2.x);
  vec2 d = min(min(vec2(dot(q0, q0), s * (v0.x * e0.y - v0.y * e0.x)),
                   vec2(dot(q1, q1), s * (v1.x * e1.y - v1.y * e1.x))),
                   vec2(dot(q2, q2), s * (v2.x * e2.y - v2.y * e2.x)));
  return -sqrt(d.x) * sign(d.y);
}

float agentMarkBox(vec2 p, vec2 center, vec2 halfSize, float r) {
  vec2 q = abs(p - center) - halfSize + r;
  return length(max(q, 0.0)) + min(max(q.x, q.y), 0.0) - r;
}

// The glyph's signed distance in its 64-unit box: negative inside.
float agentMarkGlyph(int glyph, vec2 p) {
  if (glyph == ${g.working}) return agentMarkTriangle(p, vec2(20.0, 8.0), vec2(56.0, 32.0), vec2(20.0, 56.0));
  if (glyph == ${g.waiting}) {
    // The hook: a 240-degree arc round (32, 22) from (19, 22) over the top to (38.5, 33.3), then
    // down to the stem's foot; strokes 10 wide with round ends. Then the dot.
    vec2 d = p - vec2(32.0, 22.0);
    float a = atan(d.y, d.x);
    float arc = (a > 1.0488 && a < 3.1415)
      ? min(length(p - vec2(19.0, 22.0)), length(p - vec2(38.5, 33.3)))
      : abs(length(d) - 13.0);
    float tail = min(agentMarkSegment(p, vec2(38.5, 33.3), vec2(32.0, 39.0)), agentMarkSegment(p, vec2(32.0, 39.0), vec2(32.0, 44.0)));
    return min(min(arc, tail) - 5.0, length(p - vec2(32.0, 55.0)) - 6.0);
  }
  if (glyph == ${g.finished}) {
    return min(agentMarkSegment(p, vec2(10.0, 34.0), vec2(25.0, 49.0)), agentMarkSegment(p, vec2(25.0, 49.0), vec2(54.0, 16.0))) - 5.0;
  }
  if (glyph == ${g.stalled}) {
    return min(agentMarkBox(p, vec2(20.5, 32.0), vec2(6.5, 24.0), 3.0), agentMarkBox(p, vec2(43.5, 32.0), vec2(6.5, 24.0), 3.0));
  }
  return 1.0e6;
}

vec4 layer_agentMark(float v_agentMarkGlyph, vec4 v_agentMarkInk, float v_agentMarkBox) {
  int glyph = int(v_agentMarkGlyph + 0.5);
  if (glyph == 0) return vec4(0.0);
  // context.uv spans the node, -1 to 1 with y up; the glyph's box is the middle 2 × box of it.
  float scale = 32.0 / v_agentMarkBox;
  vec2 p = vec2(32.0) + vec2(context.uv.x, -context.uv.y) * scale;
  float aa = context.aaWidth * scale;
  float alpha = smoothstep(aa, -aa, agentMarkGlyph(glyph, p));
  // Sigma packs a colour's alpha into 254 steps, as the border layer undoes.
  return vec4(v_agentMarkInk.rgb, v_agentMarkInk.a * (255.0 / 254.0) * alpha);
}
`,
  }
}
