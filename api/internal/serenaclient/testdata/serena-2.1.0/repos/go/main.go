package main

import (
	"fmt"

	"example.com/demo/pkg/shapes"
)

func main() {
	c := shapes.Circle{Radius: 2}
	fmt.Println(shapes.Total(c, &shapes.Square{Side: 3}))
	fmt.Println(c.Area())
}
