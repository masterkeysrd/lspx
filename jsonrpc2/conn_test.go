package jsonrpc2

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// Helper: newPipeConn creates a pair of Conns connected by in-process pipes.
// clientConn writes to serverConn and vice versa.
// ---------------------------------------------------------------------------

func newPipeConn(t *testing.T, handler Handler) (client *Conn, server *Conn) {
	t.Helper()
	// client writes → server reads; server writes → client reads
	cr, sw := io.Pipe() // client reads from cr; server writes to sw
	sr, cw := io.Pipe() // server reads from sr; client writes to cw

	clientRWC := struct {
		io.Reader
		io.Writer
		io.Closer
	}{cr, cw, cw}

	serverRWC := struct {
		io.Reader
		io.Writer
		io.Closer
	}{sr, sw, sw}

	client = NewConn(clientRWC, nil)
	server = NewConn(serverRWC, handler)
	return client, server
}

// ---------------------------------------------------------------------------
// TestConn_CallAndResponse — spec example: subtract(42,23)=19
// ---------------------------------------------------------------------------

func TestConn_CallAndResponse(t *testing.T) {
	handler := HandlerFunc(func(_ context.Context, req *Request) (any, error) {
		if req.Method != "subtract" {
			return nil, NewError(MethodNotFound, "method not found")
		}
		var params []int
		if err := json.Unmarshal(req.Params, &params); err != nil || len(params) < 2 {
			return nil, NewError(InvalidParams, "invalid params")
		}
		return params[0] - params[1], nil
	})

	client, server := newPipeConn(t, handler)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	server.Go(ctx)
	client.Go(ctx)

	resp, err := client.Call(ctx, "subtract", []int{42, 23})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if resp.IsError() {
		t.Fatalf("response is error: %v", resp.Error)
	}

	var result int
	if err := resp.UnmarshalResult(&result); err != nil {
		t.Fatalf("UnmarshalResult: %v", err)
	}
	if result != 19 {
		t.Errorf("result = %d, want 19", result)
	}
}

// ---------------------------------------------------------------------------
// TestConn_CallWithNamedParams — spec example: subtract({subtrahend,minuend})=19
// ---------------------------------------------------------------------------

func TestConn_CallWithNamedParams(t *testing.T) {
	handler := HandlerFunc(func(_ context.Context, req *Request) (any, error) {
		var params struct {
			Subtrahend int `json:"subtrahend"`
			Minuend    int `json:"minuend"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return nil, NewError(InvalidParams, "invalid params")
		}
		return params.Minuend - params.Subtrahend, nil
	})

	client, server := newPipeConn(t, handler)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	server.Go(ctx)
	client.Go(ctx)

	resp, err := client.Call(ctx, "subtract", map[string]int{"subtrahend": 23, "minuend": 42})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	var result int
	if err := resp.UnmarshalResult(&result); err != nil {
		t.Fatalf("UnmarshalResult: %v", err)
	}
	if result != 19 {
		t.Errorf("result = %d, want 19", result)
	}
}

// ---------------------------------------------------------------------------
// TestConn_Notification — spec: no response for notification
// ---------------------------------------------------------------------------

func TestConn_Notification(t *testing.T) {
	received := make(chan []int, 1)

	handler := HandlerFunc(func(_ context.Context, req *Request) (any, error) {
		if req.IsNotification() && req.Method == "update" {
			var params []int
			_ = json.Unmarshal(req.Params, &params)
			received <- params
		}
		return nil, nil
	})

	client, server := newPipeConn(t, handler)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	server.Go(ctx)

	if err := client.Notify(ctx, "update", []int{1, 2, 3, 4, 5}); err != nil {
		t.Fatalf("Notify: %v", err)
	}

	select {
	case params := <-received:
		if len(params) != 5 || params[0] != 1 || params[4] != 5 {
			t.Errorf("received params = %v, want [1 2 3 4 5]", params)
		}
	case <-time.After(2 * time.Second):
		t.Error("timeout waiting for notification to be received by server")
	}
}

// ---------------------------------------------------------------------------
// TestConn_MethodNotFound — spec: foobar → {code:-32601}
// ---------------------------------------------------------------------------

func TestConn_MethodNotFound(t *testing.T) {
	client, server := newPipeConn(t, NotFoundHandler)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	server.Go(ctx)
	client.Go(ctx)

	resp, err := client.Call(ctx, "foobar", nil)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if !resp.IsError() {
		t.Fatal("expected error response, got success")
	}
	if resp.Error.Code != MethodNotFound {
		t.Errorf("error code = %d, want %d (MethodNotFound)", resp.Error.Code, MethodNotFound)
	}
}

// ---------------------------------------------------------------------------
// TestConn_ContextCancellation — cancel ctx before any response arrives
// ---------------------------------------------------------------------------

func TestConn_ContextCancellation(t *testing.T) {
	// Handler that never responds (blocks until ctx done).
	handler := HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})

	client, server := newPipeConn(t, handler)
	serverCtx := t.Context()
	server.Go(serverCtx)
	// Start client's read loop so it can deliver responses.
	clientCtx := t.Context()
	client.Go(clientCtx)

	callCtx, callCancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer callCancel()

	_, err := client.Call(callCtx, "slow", nil)
	if err == nil {
		t.Fatal("expected error from cancelled context, got nil")
	}
	if err != context.DeadlineExceeded && err != context.Canceled {
		t.Errorf("err = %v, want context deadline/canceled", err)
	}
}

// ---------------------------------------------------------------------------
// TestConn_Close — close the conn; subsequent Call must fail
// ---------------------------------------------------------------------------

func TestConn_Close(t *testing.T) {
	client, server := newPipeConn(t, NotFoundHandler)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	server.Go(ctx)
	client.Go(ctx)

	// Close the client.
	if err := client.Close(); err != nil {
		t.Logf("Close() returned: %v (may be benign)", err)
	}

	// Give the close a moment to propagate.
	time.Sleep(20 * time.Millisecond)

	_, err := client.Call(ctx, "ping", nil)
	if err == nil {
		t.Fatal("expected error after Close, got nil")
	}
}

// ---------------------------------------------------------------------------
// TestConn_Batch — spec batch example
// ---------------------------------------------------------------------------
//
// Batch sent to server:
//   [
//     {"jsonrpc":"2.0","method":"sum","params":[1,2,4],"id":"1"},
//     {"jsonrpc":"2.0","method":"subtract","params":[42,23],"id":"2"},
//     {"foo":"boo"},                              ← invalid → InvalidRequest
//     {"jsonrpc":"2.0","method":"foo.get","params":{"name":"myself"},"id":"5"}
//   ]
//
// Expected batch response (order may vary):
//   sum=7, subtract=19, InvalidRequest, MethodNotFound
// ---------------------------------------------------------------------------

func TestConn_Batch(t *testing.T) {
	handler := HandlerFunc(func(_ context.Context, req *Request) (any, error) {
		switch req.Method {
		case "sum":
			var nums []int
			if err := json.Unmarshal(req.Params, &nums); err != nil {
				return nil, NewError(InvalidParams, "bad params")
			}
			total := 0
			for _, n := range nums {
				total += n
			}
			return total, nil
		case "subtract":
			var nums []int
			if err := json.Unmarshal(req.Params, &nums); err != nil || len(nums) < 2 {
				return nil, NewError(InvalidParams, "bad params")
			}
			return nums[0] - nums[1], nil
		default:
			return nil, NewError(MethodNotFound, "method not found")
		}
	})

	// Build the server side with raw pipes so we can write/read manually.
	sr, cw := io.Pipe() // server reads from sr; client writes to cw
	cr, sw := io.Pipe() // client reads from cr; server writes to sw

	serverRWC := struct {
		io.Reader
		io.Writer
		io.Closer
	}{sr, sw, sw}

	server := NewConn(serverRWC, handler)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server.Go(ctx)

	batch := `[` +
		`{"jsonrpc":"2.0","method":"sum","params":[1,2,4],"id":"1"},` +
		`{"jsonrpc":"2.0","method":"subtract","params":[42,23],"id":"2"},` +
		`{"foo":"boo"},` +
		`{"jsonrpc":"2.0","method":"foo.get","params":{"name":"myself"},"id":"5"}` +
		`]` + "\n"

	// Write batch then close write end so server sees EOF after, but
	// we still need to read — use goroutine.
	go func() {
		_, _ = io.WriteString(cw, batch)
	}()

	// Read batch response from cr.
	dec := json.NewDecoder(cr)
	var responses []json.RawMessage
	readDone := make(chan error, 1)
	go func() {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			readDone <- err
			return
		}
		if err := json.Unmarshal(raw, &responses); err != nil {
			// Maybe it's a single response (shouldn't happen for a batch with non-notif requests).
			responses = []json.RawMessage{raw}
		}
		readDone <- nil
	}()

	select {
	case err := <-readDone:
		if err != nil {
			t.Fatalf("reading batch response: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting for batch response")
	}

	if len(responses) != 4 {
		t.Fatalf("expected 4 response objects, got %d: %s", len(responses), responses)
	}

	// Index responses by id.
	byID := make(map[string]*Response)
	for _, raw := range responses {
		var resp Response
		if err := json.Unmarshal(raw, &resp); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		byID[resp.ID.String()] = &resp
	}

	// sum([1,2,4]) == 7
	if r, ok := byID["1"]; !ok {
		t.Error("no response for id=1")
	} else if r.IsError() {
		t.Errorf("id=1 is error: %v", r.Error)
	} else {
		var v int
		_ = r.UnmarshalResult(&v)
		if v != 7 {
			t.Errorf("sum result = %d, want 7", v)
		}
	}

	// subtract([42,23]) == 19
	if r, ok := byID["2"]; !ok {
		t.Error("no response for id=2")
	} else if r.IsError() {
		t.Errorf("id=2 is error: %v", r.Error)
	} else {
		var v int
		_ = r.UnmarshalResult(&v)
		if v != 19 {
			t.Errorf("subtract result = %d, want 19", v)
		}
	}

	// foo.get → MethodNotFound
	if r, ok := byID["5"]; !ok {
		t.Error("no response for id=5")
	} else if !r.IsError() {
		t.Error("id=5 expected error response")
	} else if r.Error.Code != MethodNotFound {
		t.Errorf("id=5 error code = %d, want %d (MethodNotFound)", r.Error.Code, MethodNotFound)
	}

	// {foo:boo} → InvalidRequest (id is null)
	if r, ok := byID["null"]; !ok {
		t.Error("no response for invalid object (null id)")
	} else if !r.IsError() {
		t.Error("invalid object expected error response")
	} else if r.Error.Code != InvalidRequest {
		t.Errorf("invalid object error code = %d, want %d (InvalidRequest)", r.Error.Code, InvalidRequest)
	}
}

// ---------------------------------------------------------------------------
// TestConn_BatchAllNotifications — spec: all-notification batch → nothing returned
// ---------------------------------------------------------------------------

func TestConn_BatchAllNotifications(t *testing.T) {
	handler := HandlerFunc(func(_ context.Context, req *Request) (any, error) {
		return nil, nil
	})

	sr, cw := io.Pipe()
	cr, sw := io.Pipe()

	serverRWC := struct {
		io.Reader
		io.Writer
		io.Closer
	}{sr, sw, sw}

	server := NewConn(serverRWC, handler)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	server.Go(ctx)

	batch := `[` +
		`{"jsonrpc":"2.0","method":"notify1"},` +
		`{"jsonrpc":"2.0","method":"notify2"}` +
		`]` + "\n"

	go func() {
		_, _ = io.WriteString(cw, batch)
	}()

	// Give the server a moment to process notifications.
	time.Sleep(150 * time.Millisecond)

	// cr should have no data. Try reading with a short timeout using a goroutine.
	readCh := make(chan int, 1)
	go func() {
		buf := make([]byte, 1)
		n, _ := cr.Read(buf)
		readCh <- n
	}()

	select {
	case n := <-readCh:
		if n > 0 {
			t.Errorf("server wrote %d bytes for all-notification batch, expected nothing", n)
		}
	case <-time.After(150 * time.Millisecond):
		// No data received within timeout — correct behaviour.
	}

	// Close the write end so the server's read loop gets EOF and exits cleanly.
	cw.Close()
}

// ---------------------------------------------------------------------------
// TestConn_EmptyBatch — spec: [] → InvalidRequest
// ---------------------------------------------------------------------------

func TestConn_EmptyBatch(t *testing.T) {
	handler := HandlerFunc(func(_ context.Context, req *Request) (any, error) {
		return nil, nil
	})

	sr, cw := io.Pipe()
	cr, sw := io.Pipe()

	serverRWC := struct {
		io.Reader
		io.Writer
		io.Closer
	}{sr, sw, sw}

	server := NewConn(serverRWC, handler)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	server.Go(ctx)

	go func() {
		_, _ = io.WriteString(cw, "[]\n")
	}()

	// Read the single error response from cr.
	dec := json.NewDecoder(cr)
	var resp Response
	readDone := make(chan error, 1)
	go func() {
		readDone <- dec.Decode(&resp)
	}()

	select {
	case err := <-readDone:
		if err != nil {
			t.Fatalf("decode response: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for response to empty batch")
	}

	if !resp.IsError() {
		t.Fatal("expected error response for empty batch")
	}
	if resp.Error.Code != InvalidRequest {
		t.Errorf("error code = %d, want %d (InvalidRequest)", resp.Error.Code, InvalidRequest)
	}
}

// ---------------------------------------------------------------------------
// TestConn_ConcurrentCalls — 10 goroutines call concurrently
// ---------------------------------------------------------------------------

func TestConn_ConcurrentCalls(t *testing.T) {
	handler := HandlerFunc(func(_ context.Context, req *Request) (any, error) {
		time.Sleep(10 * time.Millisecond)
		return req.Method, nil
	})

	client, server := newPipeConn(t, handler)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	server.Go(ctx)
	client.Go(ctx)

	const n = 10
	var wg sync.WaitGroup
	errs := make([]error, n)
	results := make([]string, n)

	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			method := strings.Repeat("m", idx+1) // unique method name per goroutine
			resp, err := client.Call(ctx, method, nil)
			if err != nil {
				errs[idx] = err
				return
			}
			if err := resp.UnmarshalResult(&results[idx]); err != nil {
				errs[idx] = err
			}
		}(i)
	}

	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("goroutine %d: %v", i, err)
		}
	}
	for i, r := range results {
		expected := strings.Repeat("m", i+1)
		if r != expected {
			t.Errorf("goroutine %d: result = %q, want %q", i, r, expected)
		}
	}
}

// ---------------------------------------------------------------------------
// TestConn_BatchAllNotifications_RawPipe — same as above but using raw bytes
// to avoid SetDeadline availability on *io.PipeReader.
// ---------------------------------------------------------------------------

// nopCloser wraps an io.ReadWriter and provides a no-op Close.
type nopCloser struct {
	io.Reader
	io.Writer
}

func (nopCloser) Close() error { return nil }

// limitWriter writes to an underlying Writer but records everything written.
type recordWriter struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (rw *recordWriter) Write(p []byte) (int, error) {
	rw.mu.Lock()
	defer rw.mu.Unlock()
	return rw.buf.Write(p)
}

func (rw *recordWriter) Bytes() []byte {
	rw.mu.Lock()
	defer rw.mu.Unlock()
	b := make([]byte, rw.buf.Len())
	copy(b, rw.buf.Bytes())
	return b
}

// TestConn_RequestCancellation verifies client context cancellation propagates
// via $/cancelRequest and cancels the server-side request context.
func TestConn_RequestCancellation(t *testing.T) {
	handler := HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		<-ctx.Done()
		return nil, NewError(-32800, "request cancelled")
	})

	client, server := newBenchConnPair(handler)
	ctx, cancel := context.WithCancel(context.Background())
	server.Go(ctx)
	client.Go(ctx)
	defer func() {
		cancel()
		client.Close()
		server.Close()
	}()

	callCtx, cancelCall := context.WithCancel(context.Background())

	errChan := make(chan error, 1)
	go func() {
		_, err := client.Call(callCtx, "longMethod", nil)
		errChan <- err
	}()

	time.Sleep(50 * time.Millisecond)
	cancelCall()

	select {
	case err := <-errChan:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("expected context.Canceled, got: %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timeout waiting for client call to return")
	}

	deadline := time.Now().Add(1 * time.Second)
	cleared := false
	for time.Now().Before(deadline) {
		server.rmu.Lock()
		activeLen := len(server.activeRequests)
		server.rmu.Unlock()
		if activeLen == 0 {
			cleared = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if !cleared {
		server.rmu.Lock()
		activeLen := len(server.activeRequests)
		server.rmu.Unlock()
		t.Errorf("expected 0 active requests on server, got %d", activeLen)
	}
}
