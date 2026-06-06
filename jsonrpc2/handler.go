package jsonrpc2

import (
	"context"
	"encoding/json"
	"fmt"
)

// Handler handles incoming JSON-RPC 2.0 requests and notifications.
type Handler interface {
	// Handle is called for each incoming [Request] (including notifications).
	//
	// For requests (req.IsNotification() == false), Handle MUST return either
	// a result (which will be marshaled into a [Response]) or a non-nil error
	// (which will be sent as a [Response] with an [Error] object). Returning
	// (nil, nil) sends a Response with a JSON null result.
	//
	// For notifications (req.IsNotification() == true), the return values are
	// ignored and no response is sent, per the specification.
	Handle(ctx context.Context, req *Request) (result any, err error)
}

// HandlerFunc is a function type that implements [Handler].
type HandlerFunc func(ctx context.Context, req *Request) (any, error)

// Handle implements [Handler].
func (f HandlerFunc) Handle(ctx context.Context, req *Request) (any, error) {
	return f(ctx, req)
}

// NotFoundHandler is a [Handler] that replies with [MethodNotFound] to every
// request and silently drops notifications.
var NotFoundHandler Handler = HandlerFunc(func(_ context.Context, req *Request) (any, error) {
	return nil, NewError(MethodNotFound, "method not found")
})

// HandlerFor wraps a strongly-typed handler function using Go generics and
// returns a [Handler].
//
// The wrapper automatically handles unmarshalling the JSON-RPC request parameters
// into the concrete Req type before calling f.
func HandlerFor[Req any, Resp any](f func(ctx context.Context, req *Req) (Resp, error)) Handler {
	return HandlerFunc(func(ctx context.Context, r *Request) (any, error) {
		var reqVal Req
		if len(r.Params) > 0 {
			if err := json.Unmarshal(r.Params, &reqVal); err != nil {
				return nil, NewError(InvalidParams, fmt.Sprintf("invalid parameters: %v", err))
			}
		}
		return f(ctx, &reqVal)
	})
}
