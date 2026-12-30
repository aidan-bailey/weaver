//go:build !unix

package graphbuild

import (
	"context"
	"os"
)

// The extractor can't be walled off here, so it is not run.
const canExtract = false

func enterRoot() error { return ErrExtractorMissing }

func (b *Builder) extract(context.Context, *work) (*os.File, error) { return nil, ErrExtractorMissing }
