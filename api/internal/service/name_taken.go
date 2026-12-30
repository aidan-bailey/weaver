package service

import (
	"errors"
	"fmt"

	"github.com/aidan-bailey/weaver/internal/model"
)

// nameTakenError turns a repository's model.ErrAlreadyExists into an error that
// says which name is taken, and wraps any other error with what failed.
func nameTakenError(err error, name, what string) error {
	if errors.Is(err, model.ErrAlreadyExists) {
		return model.NewKeyedError(model.ErrAlreadyExists, "name_taken",
			fmt.Sprintf("the name %q is already taken", name), map[string]string{"name": name})
	}
	return fmt.Errorf("%s: %w", what, err)
}
