package api

import (
	"net/http"

	"example.test/shop/internal/service"
)

// OrderHandler serves the shop's orders over HTTP.
type OrderHandler struct {
	orders *service.OrderService
}

// NewOrderHandler returns a handler over the order service.
func NewOrderHandler(orders *service.OrderService) *OrderHandler {
	return &OrderHandler{orders: orders}
}

// ServeHTTP places the order a customer sent.
func (h *OrderHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := h.orders.Place(r.Context(), r.URL.Query().Get("id")); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
	}
}
