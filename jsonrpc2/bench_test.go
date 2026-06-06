package jsonrpc2

import (
	"context"
	"encoding/json"
	"io"
	"testing"
)

// ---------------------------------------------------------------------------
// Helpers shared by Conn benchmarks
// ---------------------------------------------------------------------------

// benchPipeRWC wraps an io.Pipe pair into an io.ReadWriteCloser.
type benchPipeRWC struct {
	io.Reader
	io.Writer
	closer io.Closer
}

func (b benchPipeRWC) Close() error { return b.closer.Close() }

// newBenchConnPair returns a client+server pair connected by in-process pipes.
func newBenchConnPair(handler Handler) (client, server *Conn) {
	cr, sw := io.Pipe()
	sr, cw := io.Pipe()
	client = NewConn(benchPipeRWC{cr, cw, cw}, nil)
	server = NewConn(benchPipeRWC{sr, sw, sw}, handler)
	return client, server
}

// fixedHandler always returns the integer 19.
var fixedHandler = HandlerFunc(func(_ context.Context, req *Request) (any, error) {
	return 19, nil
})

// ---------------------------------------------------------------------------
// ID — MarshalJSON
// ---------------------------------------------------------------------------

func BenchmarkID_MarshalJSON_String(b *testing.B) {
	b.ReportAllocs()
	id := StringID("request-1")
	for b.Loop() {
		_, _ = json.Marshal(id)
	}
}

func BenchmarkID_MarshalJSON_Number(b *testing.B) {
	b.ReportAllocs()
	id := NumberID(42)
	for b.Loop() {
		_, _ = json.Marshal(id)
	}
}

func BenchmarkID_MarshalJSON_Null(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_, _ = json.Marshal(NullID)
	}
}

// ---------------------------------------------------------------------------
// ID — UnmarshalJSON
// ---------------------------------------------------------------------------

func BenchmarkID_UnmarshalJSON_String(b *testing.B) {
	b.ReportAllocs()
	data := []byte(`"request-1"`)
	for b.Loop() {
		var id ID
		_ = json.Unmarshal(data, &id)
	}
}

func BenchmarkID_UnmarshalJSON_Number(b *testing.B) {
	b.ReportAllocs()
	data := []byte(`42`)
	for b.Loop() {
		var id ID
		_ = json.Unmarshal(data, &id)
	}
}

func BenchmarkID_UnmarshalJSON_Null(b *testing.B) {
	b.ReportAllocs()
	data := []byte(`null`)
	for b.Loop() {
		var id ID
		_ = json.Unmarshal(data, &id)
	}
}

// ---------------------------------------------------------------------------
// Message construction
// ---------------------------------------------------------------------------

func BenchmarkNewRequest_NilParams(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_, _ = NewRequest(NumberID(1), "subtract", nil)
	}
}

func BenchmarkNewRequest_ArrayParams(b *testing.B) {
	b.ReportAllocs()
	params := []int{42, 23}
	for b.Loop() {
		_, _ = NewRequest(NumberID(1), "subtract", params)
	}
}

func BenchmarkNewRequest_ObjectParams(b *testing.B) {
	b.ReportAllocs()
	params := map[string]int{"subtrahend": 23, "minuend": 42}
	for b.Loop() {
		_, _ = NewRequest(NumberID(1), "subtract", params)
	}
}

func BenchmarkNewNotification(b *testing.B) {
	b.ReportAllocs()
	params := []int{1, 2, 3, 4, 5}
	for b.Loop() {
		_, _ = NewNotification("update", params)
	}
}

func BenchmarkNewResponse(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_, _ = NewResponse(NumberID(1), 19)
	}
}

func BenchmarkNewErrorResponse(b *testing.B) {
	b.ReportAllocs()
	rpcErr := NewError(MethodNotFound, "method not found")
	for b.Loop() {
		_ = NewErrorResponse(StringID("1"), rpcErr)
	}
}

// ---------------------------------------------------------------------------
// Message JSON marshal
// ---------------------------------------------------------------------------

func BenchmarkRequest_Marshal(b *testing.B) {
	b.ReportAllocs()
	req, _ := NewRequest(NumberID(1), "subtract", []int{42, 23})
	b.ResetTimer()
	for b.Loop() {
		_, _ = json.Marshal(req)
	}
}

func BenchmarkResponse_Marshal(b *testing.B) {
	b.ReportAllocs()
	resp, _ := NewResponse(NumberID(1), 19)
	b.ResetTimer()
	for b.Loop() {
		_, _ = json.Marshal(resp)
	}
}

func BenchmarkErrorResponse_Marshal(b *testing.B) {
	b.ReportAllocs()
	resp := NewErrorResponse(StringID("1"), NewError(MethodNotFound, "method not found"))
	b.ResetTimer()
	for b.Loop() {
		_, _ = json.Marshal(resp)
	}
}

// ---------------------------------------------------------------------------
// Message JSON unmarshal
// ---------------------------------------------------------------------------

func BenchmarkRequest_Unmarshal(b *testing.B) {
	b.ReportAllocs()
	data := []byte(`{"jsonrpc":"2.0","method":"subtract","params":[42,23],"id":1}`)
	for b.Loop() {
		var req Request
		_ = json.Unmarshal(data, &req)
	}
}

func BenchmarkResponse_Unmarshal(b *testing.B) {
	b.ReportAllocs()
	data := []byte(`{"jsonrpc":"2.0","result":19,"id":1}`)
	for b.Loop() {
		var resp Response
		_ = json.Unmarshal(data, &resp)
	}
}

// ---------------------------------------------------------------------------
// Conn round-trip benchmarks
// ---------------------------------------------------------------------------

// BenchmarkConn_CallRoundTrip measures the latency of a single Call over an
// in-process pipe. This is the most representative benchmark for LSP usage.
func BenchmarkConn_CallRoundTrip(b *testing.B) {
	b.ReportAllocs()

	client, server := newBenchConnPair(fixedHandler)
	ctx, cancel := context.WithCancel(context.Background())
	server.Go(ctx)
	client.Go(ctx)
	b.Cleanup(func() {
		cancel()
		client.Close()
		server.Close()
	})

	b.ResetTimer()
	for b.Loop() {
		resp, err := client.Call(ctx, "ping", nil)
		if err != nil {
			b.Fatalf("Call: %v", err)
		}
		if resp.IsError() {
			b.Fatalf("unexpected error: %v", resp.Error)
		}
	}
}

// BenchmarkConn_CallRoundTrip_Parallel measures throughput under concurrency.
// Each goroutine makes sequential calls; b.RunParallel controls concurrency.
func BenchmarkConn_CallRoundTrip_Parallel(b *testing.B) {
	b.ReportAllocs()

	client, server := newBenchConnPair(fixedHandler)
	ctx, cancel := context.WithCancel(context.Background())
	server.Go(ctx)
	client.Go(ctx)
	b.Cleanup(func() {
		cancel()
		client.Close()
		server.Close()
	})

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			resp, err := client.Call(ctx, "ping", nil)
			if err != nil {
				b.Errorf("Call: %v", err)
				return
			}
			if resp.IsError() {
				b.Errorf("unexpected error: %v", resp.Error)
			}
		}
	})
}

// BenchmarkConn_Notify measures Notify throughput (fire-and-forget).
// There is no response to wait for, so this benchmarks write + encode only.
func BenchmarkConn_Notify(b *testing.B) {
	b.ReportAllocs()

	// Discard all incoming data on the server side.
	devNull := HandlerFunc(func(_ context.Context, _ *Request) (any, error) {
		return nil, nil
	})

	client, server := newBenchConnPair(devNull)
	ctx, cancel := context.WithCancel(context.Background())
	server.Go(ctx)
	b.Cleanup(func() {
		cancel()
		client.Close()
		server.Close()
	})

	b.ResetTimer()
	for b.Loop() {
		if err := client.Notify(ctx, "update", []int{1, 2, 3}); err != nil {
			b.Fatalf("Notify: %v", err)
		}
	}
}

// BenchmarkConn_BatchRoundTrip measures end-to-end latency for a 5-request
// batch sent as raw JSON over the pipe.
func BenchmarkConn_BatchRoundTrip(b *testing.B) {
	b.ReportAllocs()

	// sumHandler returns the sum of an int array.
	sumHandler := HandlerFunc(func(_ context.Context, req *Request) (any, error) {
		var nums []int
		if err := json.Unmarshal(req.Params, &nums); err != nil {
			return nil, NewError(InvalidParams, "bad params")
		}
		total := 0
		for _, n := range nums {
			total += n
		}
		return total, nil
	})

	// Build raw pipes so we can write/read JSON manually.
	sr, cw := io.Pipe()
	cr, sw := io.Pipe()

	server := NewConn(benchPipeRWC{sr, sw, sw}, sumHandler)
	ctx, cancel := context.WithCancel(context.Background())
	server.Go(ctx)
	b.Cleanup(func() {
		cancel()
		server.Close()
		cw.Close()
		cr.Close()
	})

	enc := json.NewEncoder(cw)
	dec := json.NewDecoder(cr)

	// Pre-build a 5-request batch.
	type batchItem struct {
		Jsonrpc string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  []int  `json:"params"`
		ID      int    `json:"id"`
	}
	batch := []batchItem{
		{"2.0", "sum", []int{1, 2, 4}, 1},
		{"2.0", "sum", []int{10, 20}, 2},
		{"2.0", "sum", []int{5, 5, 5}, 3},
		{"2.0", "sum", []int{100}, 4},
		{"2.0", "sum", []int{0, 0}, 5},
	}

	b.ResetTimer()
	for b.Loop() {
		if err := enc.Encode(batch); err != nil {
			b.Fatalf("encode batch: %v", err)
		}
		var responses []json.RawMessage
		if err := dec.Decode(&responses); err != nil {
			b.Fatalf("decode batch response: %v", err)
		}
		if len(responses) != 5 {
			b.Fatalf("expected 5 responses, got %d", len(responses))
		}
	}
}
