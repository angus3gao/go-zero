// Package bodylimit carries the request body limit of a route to the parsers.
package bodylimit

import "context"

type contextKey struct{}

// With returns a context recording that request bodies are limited to n bytes.
func With(ctx context.Context, n int64) context.Context {
	return context.WithValue(ctx, contextKey{}, n)
}

// From returns the recorded limit, or fallback if there is none.
func From(ctx context.Context, fallback int64) int64 {
	if n, ok := ctx.Value(contextKey{}).(int64); ok {
		return n
	}
	return fallback
}
