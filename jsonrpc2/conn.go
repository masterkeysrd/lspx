package jsonrpc2

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
)

// Conn manages a bidirectional JSON-RPC 2.0 session over an [io.ReadWriteCloser].
//
// A Conn can act simultaneously as a client (using [Conn.Call] and
// [Conn.Notify]) and as a server (dispatching incoming requests to the
// provided [Handler]).
//
// Call [Conn.Serve] (or [Conn.Go]) to start the read loop before making
// outgoing calls.
type Conn struct {
	rwc     io.ReadWriteCloser
	handler Handler

	br  *bufio.Reader
	dec *json.Decoder

	wmu sync.Mutex // guards enc
	enc *json.Encoder

	nextID atomic.Int64

	pmu     sync.Mutex
	pending map[ID]*pendingCall

	done      chan struct{}
	closeOnce sync.Once
	closeErr  error

	rmu            sync.Mutex
	activeRequests map[ID]context.CancelFunc
}

// pendingCall represents an in-flight outgoing request waiting for its response.
type pendingCall struct {
	resp chan *Response
}

// NewConn creates a new Conn over rwc, dispatching incoming requests to handler.
//
// If handler is nil, [NotFoundHandler] is used.
// Call [Conn.Serve] or [Conn.Go] to start processing incoming messages.
func NewConn(rwc io.ReadWriteCloser, handler Handler) *Conn {
	if handler == nil {
		handler = NotFoundHandler
	}
	br := bufio.NewReader(rwc)
	return &Conn{
		rwc:            rwc,
		handler:        handler,
		br:             br,
		dec:            json.NewDecoder(br),
		enc:            json.NewEncoder(rwc),
		pending:        make(map[ID]*pendingCall),
		activeRequests: make(map[ID]context.CancelFunc),
		done:           make(chan struct{}),
	}
}

// Serve runs the read loop in the calling goroutine, blocking until the
// connection is closed or an unrecoverable error occurs.
//
// Serve should be called exactly once per Conn.
func (c *Conn) Serve(ctx context.Context) error {
	for {
		// Check for context cancellation or connection close before each read.
		select {
		case <-ctx.Done():
			c.close(ctx.Err())
			return ctx.Err()
		case <-c.done:
			return c.closeErr
		default:
		}

		if err := c.readOne(ctx); err != nil {
			if isClosedErr(err) {
				c.close(err)
				return err
			}
			// Send a parse error response and continue.
			_ = c.writeJSON(NewErrorResponse(NullID, NewError(ParseError, "parse error")))
		}
	}
}

// Go starts the Serve loop in a new goroutine.
// The returned channel receives the error returned by Serve when it exits.
func (c *Conn) Go(ctx context.Context) <-chan error {
	ch := make(chan error, 1)
	go func() { ch <- c.Serve(ctx) }()
	return ch
}

// Call sends a Request with the given method and params and waits for the
// corresponding Response.
//
// The id is assigned automatically. params follows the same rules as
// [NewRequest]: it must be nil, a JSON Array, a JSON Object, or a Go value
// that marshals to one of those.
//
// Call blocks until the response arrives, the context is cancelled, or the
// connection is closed.
func (c *Conn) Call(ctx context.Context, method string, params any) (*Response, error) {
	id := NumberID(c.nextID.Add(1))

	req, err := NewRequest(id, method, params)
	if err != nil {
		return nil, err
	}

	call := &pendingCall{resp: make(chan *Response, 1)}

	c.pmu.Lock()
	c.pending[id] = call
	c.pmu.Unlock()

	defer func() {
		c.pmu.Lock()
		delete(c.pending, id)
		c.pmu.Unlock()
	}()

	if err := c.writeJSON(req); err != nil {
		return nil, err
	}

	select {
	case <-ctx.Done():
		cancelParams := map[string]any{"id": id}
		_ = c.Notify(context.Background(), "$/cancelRequest", cancelParams)
		return nil, ctx.Err()
	case <-c.done:
		return nil, fmt.Errorf("jsonrpc2: connection closed")
	case resp, ok := <-call.resp:
		if !ok {
			return nil, fmt.Errorf("jsonrpc2: connection closed before response")
		}
		return resp, nil
	}
}

// Notify sends a Notification with the given method and params.
// Per the specification, the server MUST NOT reply to a notification.
func (c *Conn) Notify(ctx context.Context, method string, params any) error {
	n, err := NewNotification(method, params)
	if err != nil {
		return err
	}
	return c.writeJSON(n)
}

// Close closes the underlying ReadWriteCloser and cancels all pending calls.
func (c *Conn) Close() error {
	c.close(nil)
	return c.rwc.Close()
}

// Done returns a channel that is closed when the connection is closed or Serve
// exits.
func (c *Conn) Done() <-chan struct{} {
	return c.done
}

// close marks the connection done, stores the close reason, and unblocks all
// pending calls by closing their response channels.
func (c *Conn) close(err error) {
	c.closeOnce.Do(func() {
		c.closeErr = err
		close(c.done)
		c.pmu.Lock()
		for key, call := range c.pending {
			close(call.resp)
			delete(c.pending, key)
		}
		c.pmu.Unlock()

		c.rmu.Lock()
		for key, cancel := range c.activeRequests {
			cancel()
			delete(c.activeRequests, key)
		}
		c.rmu.Unlock()
	})
}

// writeJSON encodes v as JSON and writes it to the underlying writer.
// It is safe to call from multiple goroutines.
func (c *Conn) writeJSON(v any) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return c.enc.Encode(v)
}

// readOne reads one complete JSON value (or batch) from the connection and
// processes it.
func (c *Conn) readOne(ctx context.Context) error {
	// Skip leading JSON whitespace to peek at the first significant character.
	var nextByte byte
	for {
		b, err := c.br.Peek(1)
		if err != nil {
			return err
		}
		if b[0] == ' ' || b[0] == '\t' || b[0] == '\r' || b[0] == '\n' {
			_, _ = c.br.ReadByte() // discard
			continue
		}
		nextByte = b[0]
		break
	}

	// Batch (starts with '[')
	if nextByte == '[' {
		var raw json.RawMessage
		if err := c.dec.Decode(&raw); err != nil {
			return err
		}
		c.processBatch(ctx, raw)
		return nil
	}

	// Single message
	var msg wireMessage
	if err := c.dec.Decode(&msg); err != nil {
		return err
	}
	c.processWireMessage(ctx, &msg)
	return nil
}

// ---------------------------------------------------------------------------
// wireMessage — single-pass message parsing
//
// Parsing into wireMessage instead of a two-step probe+full-parse halves the
// number of json.Unmarshal calls per received message.
// ---------------------------------------------------------------------------

// wireMessage is the unified parse target for any JSON-RPC 2.0 message.
// It covers both Request/Notification and Response in one pass.
type wireMessage struct {
	Version string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
	ID      *ID             `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// isRequest reports whether the message is a Request or Notification.
func (m *wireMessage) isRequest() bool { return m.Method != "" }

// isResponse reports whether the message looks like a Response
// (no method, but has result or error).
func (m *wireMessage) isResponse() bool {
	return m.Method == "" && (m.Result != nil || m.Error != nil)
}

// toRequest builds a *Request from the parsed fields. Only call when isRequest() is true.
func (m *wireMessage) toRequest() *Request {
	return &Request{
		Version: m.Version,
		Method:  m.Method,
		Params:  m.Params,
		ID:      m.ID,
	}
}

// toResponse builds a *Response from the parsed fields. Only call when isResponse() is true.
func (m *wireMessage) toResponse() *Response {
	id := NullID
	if m.ID != nil {
		id = *m.ID
	}
	return &Response{
		Version: m.Version,
		Result:  m.Result,
		Error:   m.Error,
		ID:      id,
	}
}

// processWireMessage dispatches a parsed wireMessage.
func (c *Conn) processWireMessage(ctx context.Context, msg *wireMessage) {
	if msg.isRequest() {
		if msg.Version != Version {
			id := NullID
			if msg.ID != nil {
				id = *msg.ID
			}
			_ = c.writeJSON(NewErrorResponse(id, NewError(InvalidRequest, `jsonrpc field must be "2.0"`)))
			return
		}

		// LSP Request Cancellation
		if msg.Method == "$/cancelRequest" && msg.ID == nil {
			var params struct {
				ID ID `json:"id"`
			}
			if err := json.Unmarshal(msg.Params, &params); err == nil {
				c.rmu.Lock()
				cancel, ok := c.activeRequests[params.ID]
				c.rmu.Unlock()
				if ok {
					cancel()
				}
			}
			return
		}

		c.dispatchRequest(ctx, msg.toRequest())
		return
	}

	if msg.isResponse() {
		c.deliverResponse(msg.toResponse())
		return
	}

	// Neither a valid request nor a response (e.g. {"foo":"bar"}).
	_ = c.writeJSON(NewErrorResponse(NullID, NewError(InvalidRequest, "invalid request")))
}

// dispatchRequest runs the handler in a new goroutine and sends the response.
// For notifications (req.IsNotification()) no response is sent.
func (c *Conn) dispatchRequest(ctx context.Context, req *Request) {
	var reqCtx context.Context
	var cancel context.CancelFunc

	if req.ID != nil {
		reqCtx, cancel = context.WithCancel(ctx)
		c.rmu.Lock()
		c.activeRequests[*req.ID] = cancel
		c.rmu.Unlock()
	} else {
		reqCtx = ctx
	}

	go func() {
		if req.ID != nil {
			defer func() {
				c.rmu.Lock()
				delete(c.activeRequests, *req.ID)
				c.rmu.Unlock()
				cancel()
			}()
		}

		result, handlerErr := c.handler.Handle(reqCtx, req)

		// Notifications: never send a response.
		if req.IsNotification() {
			return
		}

		var resp *Response
		if handlerErr != nil {
			var rpcErr *Error
			if !errors.As(handlerErr, &rpcErr) {
				if errors.Is(handlerErr, context.Canceled) {
					rpcErr = NewError(-32800, "request cancelled")
				} else {
					rpcErr = NewError(InternalError, handlerErr.Error())
				}
			}
			resp = NewErrorResponse(*req.ID, rpcErr)
		} else {
			var err error
			resp, err = NewResponse(*req.ID, result)
			if err != nil {
				resp = NewErrorResponse(*req.ID, NewError(InternalError, err.Error()))
			}
		}

		_ = c.writeJSON(resp)
	}()
}

// deliverResponse matches an incoming Response to a pending Call.
func (c *Conn) deliverResponse(resp *Response) {
	c.pmu.Lock()
	call, ok := c.pending[resp.ID]
	if ok {
		delete(c.pending, resp.ID)
	}
	c.pmu.Unlock()

	if ok {
		select {
		case call.resp <- resp:
		default:
		}
	}
}

// processBatch handles a JSON array of requests/responses.
//
// Per the spec:
//   - Each element is processed independently.
//   - Responses are collected and sent as a single batch array.
//   - If the array is empty, an InvalidRequest error is returned.
//   - Notifications within the batch do not generate response entries.
//   - If all elements are notifications, no response is sent.
func (c *Conn) processBatch(ctx context.Context, raw json.RawMessage) {
	dec := json.NewDecoder(bytes.NewReader(raw))

	// Read leading '['
	t, err := dec.Token()
	if err != nil {
		_ = c.writeJSON(NewErrorResponse(NullID, NewError(ParseError, "parse error")))
		return
	}
	delim, ok := t.(json.Delim)
	if !ok || delim != '[' {
		_ = c.writeJSON(NewErrorResponse(NullID, NewError(ParseError, "parse error")))
		return
	}

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		results []*Response
		count   int
	)

	for dec.More() {
		count++
		var msg wireMessage
		if err := dec.Decode(&msg); err != nil {
			mu.Lock()
			results = append(results, NewErrorResponse(NullID, NewError(InvalidRequest, "invalid request")))
			mu.Unlock()
			continue
		}

		if msg.isResponse() {
			// Deliver to a pending Call — no response entry in the batch reply.
			c.deliverResponse(msg.toResponse())
			continue
		}

		if !msg.isRequest() {
			// Object with no method, result, or error (e.g. {"foo":"bar"}).
			mu.Lock()
			results = append(results, NewErrorResponse(NullID, NewError(InvalidRequest, "invalid request")))
			mu.Unlock()
			continue
		}

		if msg.Version != Version {
			id := NullID
			if msg.ID != nil {
				id = *msg.ID
			}
			mu.Lock()
			results = append(results, NewErrorResponse(id, NewError(InvalidRequest, `jsonrpc field must be "2.0"`)))
			mu.Unlock()
			continue
		}

		req := msg.toRequest()

		// Notifications: dispatch but produce no response entry.
		if req.IsNotification() {
			go c.handler.Handle(ctx, req) //nolint:errcheck
			continue
		}

		// Regular request: handle concurrently and collect the response.
		wg.Go(func() {
			result, handlerErr := c.handler.Handle(ctx, req)

			var resp *Response
			if handlerErr != nil {
				var rpcErr *Error
				if !errors.As(handlerErr, &rpcErr) {
					rpcErr = NewError(InternalError, handlerErr.Error())
				}
				resp = NewErrorResponse(*req.ID, rpcErr)
			} else {
				var err error
				resp, err = NewResponse(*req.ID, result)
				if err != nil {
					resp = NewErrorResponse(*req.ID, NewError(InternalError, err.Error()))
				}
			}

			mu.Lock()
			results = append(results, resp)
			mu.Unlock()
		})
	}

	// Read trailing ']'
	_, _ = dec.Token()

	if count == 0 {
		_ = c.writeJSON(NewErrorResponse(NullID, NewError(InvalidRequest, "invalid request")))
		return
	}

	wg.Wait()

	// Per spec: if there are no response objects (all were notifications),
	// the server MUST NOT return an empty array — return nothing at all.
	if len(results) == 0 {
		return
	}

	_ = c.writeJSON(results)
}

// isClosedErr reports whether err signals a permanently closed connection.
func isClosedErr(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrClosedPipe) ||
		errors.Is(err, io.ErrUnexpectedEOF)
}
