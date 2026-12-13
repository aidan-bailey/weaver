// Package shapes holds shapes.
package shapes

import "math"

// Shape is anything with an area.
type Shape interface {
	Area() float64
}

// Circle is a round shape.
type Circle struct {
	Radius float64
}

// Area returns the circle's area.
func (c Circle) Area() float64 {
	return math.Pi * c.Radius * c.Radius
}

// Square is a square.
type Square struct {
	Side float64
}

// Area returns the square's area.
func (s *Square) Area() float64 {
	return s.Side * s.Side
}

// Total sums the areas.
func Total(shapes ...Shape) float64 {
	sum := 0.0
	for _, s := range shapes {
		sum += s.Area()
	}
	return sum
}

const Unit = 1.0

var DefaultCircle = Circle{Radius: Unit}
