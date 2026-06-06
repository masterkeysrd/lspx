// Package jsonrpc2 implements the JSON-RPC 2.0 specification
// (https://www.jsonrpc.org/specification).
//
// JSON-RPC is a stateless, light-weight remote procedure call (RPC) protocol.
// This package provides:
//
//   - Core data structures: [Request], [Response], [Error], [ID]
//   - A [Handler] interface for serving incoming requests
//   - A [Conn] type that manages a full-duplex JSON-RPC 2.0 session over any
//     [io.ReadWriteCloser]
//
// # Usage as a client
//
//	conn := jsonrpc2.NewConn(rwc, nil)
//	go conn.Serve(ctx)
//
//	resp, err := conn.Call(ctx, "subtract", []int{42, 23})
//
// # Usage as a server
//
//	handler := jsonrpc2.HandlerFunc(func(ctx context.Context, req *jsonrpc2.Request) (any, error) {
//		switch req.Method {
//		case "subtract":
//			// decode params, compute, return result
//			return 19, nil
//		default:
//			return nil, jsonrpc2.NewError(jsonrpc2.MethodNotFound, "method not found")
//		}
//	})
//	conn := jsonrpc2.NewConn(rwc, handler)
//	conn.Serve(ctx)
//
// # Transport
//
// This package is transport-agnostic. It reads messages using [encoding/json]
// directly from the [io.ReadWriteCloser]. For protocols that require framing
// (such as LSP's Content-Length headers), wrap the underlying stream in a
// framing reader/writer before passing it to [NewConn].
package jsonrpc2
