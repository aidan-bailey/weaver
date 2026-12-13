"""Shapes."""
import math
from dataclasses import dataclass

UNIT = 1.0


class Shape:
    """Anything with an area."""

    def area(self) -> float:
        raise NotImplementedError

    class Meta:
        kind = "abstract"


@dataclass
class Circle(Shape):
    radius: float

    def area(self) -> float:
        return math.pi * self.radius**2

    @property
    def diameter(self) -> float:
        return 2 * self.radius


def total(shapes: list[Shape]) -> float:
    return sum(s.area() for s in shapes)
