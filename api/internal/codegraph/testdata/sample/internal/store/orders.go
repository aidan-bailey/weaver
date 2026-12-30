package store

import (
	"context"

	"example.test/shop/internal/service"
)

// OrderRepository keeps orders in the database.
type OrderRepository struct {
	rows map[string]*service.Order
}

// NewOrderRepository returns an empty repository.
func NewOrderRepository() *OrderRepository {
	return &OrderRepository{rows: map[string]*service.Order{}}
}

// LoadOrder reads one order's row.
func (r *OrderRepository) LoadOrder(ctx context.Context, id string) (*service.Order, error) {
	return r.rows[id], nil
}

// SaveOrder writes an order's row.
func (r *OrderRepository) SaveOrder(ctx context.Context, o *service.Order) error {
	r.rows[o.ID] = o
	return nil
}
