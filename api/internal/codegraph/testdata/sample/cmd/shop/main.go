package main

import (
	"net/http"

	"example.test/shop/internal/api"
	"example.test/shop/internal/service"
	"example.test/shop/internal/store"
)

// main wires the shop's parts and serves them.
func main() {
	orders := service.NewOrderService(store.NewOrderRepository(), &service.EmailSender{})
	http.Handle("/orders", api.NewOrderHandler(orders))
}
