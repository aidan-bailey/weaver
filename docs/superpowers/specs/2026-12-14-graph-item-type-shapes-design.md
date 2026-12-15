# Work item types on the graph nodes (ADEVT-1206)

## Intent

A reader of a work item graph should tell a task, bug, epic, ticket and feedback item apart at a
glance, in the light and dark themes, and be able to find out which type a node is.

## Scope

All work item graphs: the items page's Graph view, the project Graph page and the global Graph page
all render `WorkItemGraphView` (`web/src/components/workitems/graph/`), so one change covers them.
The memory graph is out of scope.

## Constraints

- Colour is spoken for: the fill is the status category, the ring can-start or blocked, the halo
  ready-to-close, the glyph inside the disc the agent's state, and the label's `!`/`‼` the
  priority (`web/src/utils/workItemGraphPaint.ts`). Type must not reuse any of these.
- Sigma styles take no function values (web/CLAUDE.md): the shape comes from a node attribute.
- The item types are a fixed set of five (`api/internal/model/workitem.go`); a stand-in parent has
  no type (`GraphNode.type` is null).

## Approaches

1. **A shape per type (chosen).** Shape is the one visual channel the nodes don't use yet. It reads
   without zooming in and doesn't depend on the theme.
2. **A type letter in the label.** Cheap, but labels drop out when zoomed out or faded, so it doesn't
   read at a glance.
3. **A type-coloured pip on the node's edge.** Clashes with the status colours (a red bug pip beside a
   red cancelled fill or blocked ring).

The user picked 1.

## Design

- **Shapes:** task a circle (the commonest type, so most graphs look as they do today), bug a
  diamond, epic a hexagon, ticket a rounded square, feedback a wide pill (a stadium about 1.6 times
  as wide as it is tall). A node with no type (a parent stand-in), or a type this list doesn't name,
  is a circle; a related-item stand-in carries its type and draws that shape. Feedback was a
  triangle until planning showed that a triangle deep enough for the fixed 3 px bands and the agent
  glyph is about twice the circle's footprint, and node size already means "many sub-items"; the
  user chose the pill instead.
- **Drawing:** Sigma 4 draws node shapes natively (`primitives.nodes.shapes`, picked per node by the
  `shape` style), and `layerBorder` already follows the shape's outline, so the halo, gap, ring and
  fill bands stay as they are. The hexagon is a custom SDF shape. Every shape is as deep (centre to
  nearest edge) as the circle of the same sub-item count, so the fill and agent glyph keep their
  size: a shape's Sigma `size` is the circle's divided by its inradius share, and the agent glyph's
  box is scaled back by the same factor. Picking runs the same shader, so hover and click follow the
  drawn shape. The memory graph is untouched.
- **Legend:** one entry per type, its swatch the shape as a small SVG in the to-do fill, named with
  the existing `workitems.types.*` strings. All five always show.
- **Tooltip:** the hovered node's tooltip names its type beside the display ID (none for a parent
  stand-in).
- **Zoomed-in cards:** `GraphZoomCard` shows a `TypeBadge` in its header, since a card hides its
  node's shape.

## Left to the builder

- Confirm by screenshot, in both themes, that each shape is unclipped and its fill and glyph read
  like the circle's.
- Tests: Vitest for the type-to-shape mapping in `nodePaint`, including null; E2E in the graph view
  spec for the legend's type entries, the tooltip's type and the zoom card's badge.
- Update any doc that describes the node encoding (`docs/ARCHITECTURE.md`, `docs/claude/`).
