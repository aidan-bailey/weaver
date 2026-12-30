package service

import "context"

// Sender tells a customer about an order.
type Sender interface {
	Send(ctx context.Context, orderID string) error
}

// EmailSender writes to the customer's mailbox.
type EmailSender struct{}

func (e *EmailSender) Send(ctx context.Context, orderID string) error { return nil }

// PhoneSender rings the customer's phone.
type PhoneSender struct{}

func (p *PhoneSender) Send(ctx context.Context, orderID string) error { return nil }

// PaperSender prints a letter.
type PaperSender struct{}

func (p *PaperSender) Send(ctx context.Context, orderID string) error { return nil }

// QuietSender tells nobody.
type QuietSender struct{}

func (q *QuietSender) Send(ctx context.Context, orderID string) error { return nil }
