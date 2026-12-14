import { sdfCircle, sdfDiamond, sdfRectangle, sdfSquare, type SDFShape } from 'sigma/rendering'

/**
 * A regular hexagon with its corners left and right and flat edges top and bottom. `size` is its
 * circumradius, as Sigma's diamond reads it, so it fits the node's quad; `SHAPE_SCALE` makes it as
 * deep as the circle. Inigo Quilez's hexagon distance (https://iquilezles.org/articles/distfunctions2d/).
 */
export function sdfHexagon(): SDFShape {
  return {
    name: 'hexagon',
    uniforms: [],
    inradiusFactor: Math.sqrt(3) / 2,
    glsl: /* glsl */ `
float sdf_hexagon(vec2 uv, float size) {
  const vec3 k = vec3(-0.866025404, 0.5, 0.577350269);
  float r = size * 0.866025404;
  vec2 p = abs(uv);
  p -= 2.0 * min(dot(k.xy, p), 0.0) * k.xy;
  p -= vec2(clamp(p.x, -k.z * r, k.z * r), r);
  return length(p) * sign(p.y);
}
`,
  }
}

/**
 * The work item graph's node shapes, by `NodeShape` name; the circle is first, so it is Sigma's
 * default. The pill is a rectangle 1.6 times as wide as tall whose corner radius clamps to its half
 * height.
 */
export function nodeShapes(): SDFShape[] {
  return [
    sdfCircle(),
    sdfDiamond(),
    sdfHexagon(),
    sdfSquare({ cornerRadius: 0.25 }),
    sdfRectangle({ aspectRatio: 1.6, cornerRadius: 1 }),
  ]
}
