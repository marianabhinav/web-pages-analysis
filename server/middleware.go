package server

import "net/http"

// Middleware represents an HTTP middleware.
type Middleware func(http.Handler) http.Handler

// Chain composes multiple middlewares into one. The returned middleware applies
// the provided middlewares in order (first -> last) so Chain(a,b)(h) == a(b(h)).
func Chain(mw ...Middleware) Middleware {
	return func(final http.Handler) http.Handler {
		h := final
		// apply in reverse so the first middleware wraps the rest
		for i := len(mw) - 1; i >= 0; i-- {
			h = mw[i](h)
		}
		return h
	}
}
