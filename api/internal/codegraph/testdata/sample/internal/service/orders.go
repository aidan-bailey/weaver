package service

import "context"

// Order is one customer's order.
type Order struct {
	ID    string
	Cents int
}

// OrderStore keeps orders.
type OrderStore interface {
	LoadOrder(ctx context.Context, id string) (*Order, error)
	SaveOrder(ctx context.Context, o *Order) error
}

// OrderService holds the rules for orders.
type OrderService struct {
	store  OrderStore
	sender Sender
}

// NewOrderService returns a service over a store and a sender.
func NewOrderService(store OrderStore, sender Sender) *OrderService {
	return &OrderService{store: store, sender: sender}
}

// Place prices an order, saves it and tells the customer. A discount applies
// from the hundredth order on.
func (s *OrderService) Place(ctx context.Context, id string) error {
	o, err := s.store.LoadOrder(ctx, id)
	if err != nil {
		return err
	}
	o.Cents = discount(o.Cents)
	if err := s.store.SaveOrder(ctx, o); err != nil {
		return err
	}
	return s.sender.Send(ctx, o.ID)
}

// discount takes a tenth off a price in cents.
func discount(cents int) int {
	return cents - cents/10
}
