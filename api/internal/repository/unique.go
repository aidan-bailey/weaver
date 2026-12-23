package repository

import (
	"errors"
	"fmt"

	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// mapUniqueWriteError turns a unique violation into model.ErrAlreadyExists and
// wraps any other error with what the write was doing. It fits a statement
// whose only unique rule is the name in its scope (a project's queues, a
// queue's categories); one that can break several names its constraint instead.
func mapUniqueWriteError(err error, what string) error {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" {
		return model.ErrAlreadyExists
	}
	return fmt.Errorf("%s: %w", what, err)
}
