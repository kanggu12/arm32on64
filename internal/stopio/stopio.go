// Package stopio makes long copies stop with a context: an app can be gigabytes, and a
// person who stops packing should not wait for a file nobody wants.
package stopio

import (
	"context"
	"io"
)

// reader is an io.Reader that ends with the context's error once the context does.
type reader struct {
	ctx context.Context
	r   io.Reader
}

// Reader reads from r until ctx ends.
func Reader(ctx context.Context, r io.Reader) io.Reader { return reader{ctx, r} }

// Read reads the next bytes, unless the context has ended.
func (r reader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// writer is an io.Writer that ends with the context's error once the context does.
type writer struct {
	ctx context.Context
	w   io.Writer
}

// Writer writes to w until ctx ends.
func Writer(ctx context.Context, w io.Writer) io.Writer { return writer{ctx, w} }

// Write writes p, unless the context has ended.
func (w writer) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.w.Write(p)
}
