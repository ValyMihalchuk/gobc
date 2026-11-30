package witness

// Witness for etcd client/v3/kv.go:182/186 (GetStream/RangeStream): the stream goroutine sends on a cap-1 channel
// without a ctx escape. A caller that takes the first chunk, cancels and stops reading leaves it blocked forever.
// Confirmed only if Go's goroutineleak profile reports a goroutine blocked inside client/v3/kv.go.

import (
	"bytes"
	"context"
	"runtime"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	pb "go.etcd.io/etcd/api/v3/etcdserverpb"
	clientv3 "go.etcd.io/etcd/client/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

type fakeStream struct {
	ctx  context.Context
	sent int
}

func (s *fakeStream) Recv() (*pb.RangeStreamResponse, error) {
	if s.sent < 3 { // a server streaming three chunks
		s.sent++
		return &pb.RangeStreamResponse{RangeResponse: &pb.RangeResponse{More: true}}, nil
	}
	<-s.ctx.Done()
	return nil, s.ctx.Err()
}
func (s *fakeStream) Header() (metadata.MD, error) { return nil, nil }
func (s *fakeStream) Trailer() metadata.MD         { return nil }
func (s *fakeStream) CloseSend() error             { return nil }
func (s *fakeStream) Context() context.Context     { return s.ctx }
func (s *fakeStream) SendMsg(any) error            { return nil }
func (s *fakeStream) RecvMsg(any) error            { return nil }

type fakeKV struct{ pb.KVClient }

func (fakeKV) RangeStream(ctx context.Context, in *pb.RangeRequest, opts ...grpc.CallOption) (grpc.ServerStreamingClient[pb.RangeStreamResponse], error) {
	return &fakeStream{ctx: ctx}, nil
}

func leaked(t *testing.T, where string) bool {
	time.Sleep(200 * time.Millisecond)
	runtime.GC()
	var b bytes.Buffer
	pprof.Lookup("goroutineleak").WriteTo(&b, 1)
	t.Log(b.String())
	return strings.Contains(b.String(), where)
}

func TestGetStreamAbandonedLeaks(t *testing.T) {
	kv := clientv3.NewKVFromKVClient(fakeKV{}, nil)
	func() {
		ctx, cancel := context.WithCancel(context.Background())
		ch, err := kv.GetStream(ctx, "k", clientv3.WithPrefix())
		if err != nil {
			t.Fatal(err)
		}
		<-ch     // take the first chunk
		cancel() // give up and stop reading (the channel is dropped)
	}()
	if !leaked(t, "client/v3/kv.go") {
		t.Fatal("no goroutine leak reported in client/v3/kv.go")
	}
}
