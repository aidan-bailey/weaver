//go:build !unix

package graphbuild

import "context"

// The extractor can't be walled off here, so it is not run.
const canExtract = false

const withoutWaiting = 0

func enterRoot() error { return ErrExtractorMissing }

func (b *Builder) extract(context.Context, *work) (*madeFile, string, error) {
	return nil, "", ErrExtractorMissing
}
