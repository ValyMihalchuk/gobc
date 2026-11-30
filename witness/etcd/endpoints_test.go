package witness

// Witness for etcd client/v3/naming/endpoints/endpoints_impl.go:169: the watch goroutine sends updates on a cap-1
// channel without a ctx escape. A resolver that cancels its context without draining leaves it blocked forever.

import (
	"context"
	"testing"
	"time"

	mvccpb "go.etcd.io/etcd/api/v3/mvccpb"
	pb "go.etcd.io/etcd/api/v3/etcdserverpb"
	clientv3 "go.etcd.io/etcd/client/v3"
	"go.etcd.io/etcd/client/v3/naming/endpoints"
)

type fakeGetKV struct{ clientv3.KV }

func (fakeGetKV) Get(ctx context.Context, key string, opts ...clientv3.OpOption) (*clientv3.GetResponse, error) {
	// one endpoint already registered: the initial update is buffered in the cap-1 channel
	return &clientv3.GetResponse{Header: &pb.ResponseHeader{Revision: 1},
		Kvs: []*mvccpb.KeyValue{{Key: []byte("svc/0"), Value: []byte(`{"Op":0,"Addr":"10.0.0.0:2379"}`)}}}, nil
}

type fakeWatcher struct {
	clientv3.Watcher
	wch chan clientv3.WatchResponse
}

func (w fakeWatcher) Watch(ctx context.Context, key string, opts ...clientv3.OpOption) clientv3.WatchChan {
	return w.wch
}

func TestEndpointsWatchAbandonedLeaks(t *testing.T) {
	cli := clientv3.NewCtxClient(context.Background())
	cli.KV = fakeGetKV{}
	wch := make(chan clientv3.WatchResponse, 1)
	cli.Watcher = fakeWatcher{wch: wch}
	m, err := endpoints.NewManager(cli, "svc")
	if err != nil {
		t.Fatal(err)
	}
	func() {
		ctx, cancel := context.WithCancel(context.Background())
		if _, err := m.NewWatchChannel(ctx); err != nil { // the initial update fills the cap-1 channel
			t.Fatal(err)
		}
		// an endpoint is added on the server
		wch <- clientv3.WatchResponse{Events: []*clientv3.Event{{Type: mvccpb.PUT,
			Kv: &mvccpb.KeyValue{Key: []byte("svc/a"), Value: []byte(`{"Op":0,"Addr":"10.0.0.1:2379"}`)}}}}
		time.Sleep(50 * time.Millisecond) // the watch goroutine processes the event (a feasible interleaving)
		cancel()                          // the resolver shuts down without draining the update channel
	}()
	if !leaked(t, "naming/endpoints/endpoints_impl.go") {
		t.Fatal("no goroutine leak reported in endpoints_impl.go")
	}
}
