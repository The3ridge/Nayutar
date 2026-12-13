//go:build etcd

package etcdstore

import (
	"bytes"
	"context"
	"io"
	"net"
	"testing"
	"time"

	pb "go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"

	"github.com/Kaikei-e/Nayutar/core/store"
)

type watchServer struct {
	pb.UnimplementedWatchServer
	watch func(pb.Watch_WatchServer) error
}

func (s *watchServer) Watch(stream pb.Watch_WatchServer) error {
	return s.watch(stream)
}

func newFakeWatchStore(
	t *testing.T,
	rangeRespond func(*pb.RangeRequest) (*pb.RangeResponse, error),
	onWatch func(pb.Watch_WatchServer) error,
) *Store {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	pb.RegisterKVServer(srv, &kvServer{respond: rangeRespond})
	pb.RegisterWatchServer(srv, &watchServer{watch: onWatch})
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	cli, err := clientv3.New(clientv3.Config{
		Endpoints: []string{"127.0.0.1:2379"},
		DialOptions: []grpc.DialOption{
			grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		},
		Logger: zap.NewNop(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cli.Close() })
	return New(cli)
}

func progressResp(watchID int64, rev store.Rev) *pb.WatchResponse {
	return &pb.WatchResponse{
		Header:  &pb.ResponseHeader{ClusterId: 1, Revision: int64(rev)},
		WatchId: watchID,
	}
}

func putResp(watchID int64, key, value string, rev store.Rev) *pb.WatchResponse {
	return &pb.WatchResponse{
		Header:  &pb.ResponseHeader{ClusterId: 1, Revision: int64(rev)},
		WatchId: watchID,
		Events: []*mvccpb.Event{{
			Type: mvccpb.PUT,
			Kv: &mvccpb.KeyValue{
				Key:         []byte(key),
				Value:       []byte(value),
				ModRevision: int64(rev),
			},
		}},
	}
}

func scriptedWatchHandler(createRev store.Rev, script []*pb.WatchResponse) func(pb.Watch_WatchServer) error {
	return func(stream pb.Watch_WatchServer) error {
		req, err := stream.Recv()
		if err != nil {
			return err
		}
		if req.GetCreateRequest() == nil {
			return io.ErrUnexpectedEOF
		}
		if err := stream.Send(&pb.WatchResponse{
			Header:  &pb.ResponseHeader{ClusterId: 1, Revision: int64(createRev)},
			WatchId: 0,
			Created: true,
		}); err != nil {
			return err
		}
		for _, resp := range script {
			if err := stream.Send(resp); err != nil {
				return err
			}
		}
		<-stream.Context().Done()
		return stream.Context().Err()
	}
}

func equalEvent(a, b store.Event) bool {
	return a.Type == b.Type && a.Rev == b.Rev && a.Key == b.Key && bytes.Equal(a.Value, b.Value)
}

func TestWatchDropsProgressBelowMinProgress(t *testing.T) {
	cases := []struct {
		name         string
		fromRev      store.Rev
		rangeRespond func(*pb.RangeRequest) (*pb.RangeResponse, error)
		createRev    store.Rev
		script       []*pb.WatchResponse
		want         []store.Event
	}{
		{
			name:    "fromRev 0 drops lagging follower progress below CurrentRev",
			fromRev: 0,
			rangeRespond: func(*pb.RangeRequest) (*pb.RangeResponse, error) {
				return &pb.RangeResponse{Header: &pb.ResponseHeader{ClusterId: 1, Revision: 10}}, nil
			},
			createRev: 8,
			script: []*pb.WatchResponse{
				progressResp(clientv3.InvalidWatchID, 8),
				progressResp(0, 9),
				putResp(0, "k", "v9", 9),
				putResp(0, "k", "v10", 10),
				progressResp(clientv3.InvalidWatchID, 10),
				putResp(0, "k", "v11", 11),
				progressResp(clientv3.InvalidWatchID, 11),
			},
			want: []store.Event{
				{Type: store.EventProgress, Rev: 10},
				{Type: store.EventPut, Rev: 11, Key: "k", Value: []byte("v11")},
				{Type: store.EventProgress, Rev: 11},
			},
		},
		{
			name:    "future fromRev drops progress below fromRev including fromRev-1",
			fromRev: 15,
			rangeRespond: func(*pb.RangeRequest) (*pb.RangeResponse, error) {
				return nil, rpctypes.ErrGRPCFutureRev
			},
			createRev: 12,
			script: []*pb.WatchResponse{
				progressResp(clientv3.InvalidWatchID, 12),
				progressResp(clientv3.InvalidWatchID, 14),
				progressResp(0, 14),
				progressResp(clientv3.InvalidWatchID, 15),
				putResp(0, "k", "v15", 15),
				progressResp(clientv3.InvalidWatchID, 16),
			},
			want: []store.Event{
				{Type: store.EventProgress, Rev: 15},
				{Type: store.EventPut, Rev: 15, Key: "k", Value: []byte("v15")},
				{Type: store.EventProgress, Rev: 16},
			},
		},
		{
			name:    "positive fromRev drops lagging follower progress below fromRev",
			fromRev: 15,
			rangeRespond: func(*pb.RangeRequest) (*pb.RangeResponse, error) {
				return &pb.RangeResponse{Header: &pb.ResponseHeader{ClusterId: 1, Revision: 20}}, nil
			},
			createRev: 14,
			script: []*pb.WatchResponse{
				progressResp(clientv3.InvalidWatchID, 14),
				putResp(0, "k", "v15", 15),
				progressResp(clientv3.InvalidWatchID, 15),
				progressResp(clientv3.InvalidWatchID, 20),
			},
			want: []store.Event{
				{Type: store.EventPut, Rev: 15, Key: "k", Value: []byte("v15")},
				{Type: store.EventProgress, Rev: 15},
				{Type: store.EventProgress, Rev: 20},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			st := newFakeWatchStore(t, tc.rangeRespond, scriptedWatchHandler(tc.createRev, tc.script))
			watchCtx, watchCancel := context.WithCancel(ctx)
			defer watchCancel()

			ws, err := st.Watch(watchCtx, "k", tc.fromRev)
			if err != nil {
				t.Fatalf("Watch(fromRev=%d): %v", tc.fromRev, err)
			}

			for i, want := range tc.want {
				select {
				case got, open := <-ws.Events():
					if !open {
						t.Fatalf("event %d: channel closed early (err=%v), want %+v", i, ws.Err(), want)
					}
					if !equalEvent(got, want) {
						t.Fatalf("event %d = %+v, want %+v", i, got, want)
					}
				case <-ctx.Done():
					t.Fatalf("timed out waiting for event %d (%+v): %v", i, want, ctx.Err())
				}
			}
		})
	}

	t.Run("RequestProgress drops below minProgress until follower catches up", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		progressRevs := []store.Rev{8, 9, 10}
		st := newFakeWatchStore(
			t,
			func(*pb.RangeRequest) (*pb.RangeResponse, error) {
				return &pb.RangeResponse{Header: &pb.ResponseHeader{ClusterId: 1, Revision: 10}}, nil
			},
			func(stream pb.Watch_WatchServer) error {
				req, err := stream.Recv()
				if err != nil {
					return err
				}
				if req.GetCreateRequest() == nil {
					return io.ErrUnexpectedEOF
				}
				if err := stream.Send(&pb.WatchResponse{
					Header:  &pb.ResponseHeader{ClusterId: 1, Revision: 8},
					WatchId: 0,
					Created: true,
				}); err != nil {
					return err
				}
				for idx := 0; ; {
					req, err := stream.Recv()
					if err != nil {
						return err
					}
					if req.GetProgressRequest() != nil && idx < len(progressRevs) {
						rev := progressRevs[idx]
						idx++
						if err := stream.Send(progressResp(clientv3.InvalidWatchID, rev)); err != nil {
							return err
						}
					}
				}
			},
		)

		watchCtx, watchCancel := context.WithCancel(ctx)
		defer watchCancel()
		ws, err := st.Watch(watchCtx, "k", 0)
		if err != nil {
			t.Fatalf("Watch(fromRev=0): %v", err)
		}

		for range progressRevs {
			if err := ws.RequestProgress(ctx); err != nil {
				t.Fatalf("RequestProgress: %v", err)
			}
		}

		want := store.Event{Type: store.EventProgress, Rev: 10}
		select {
		case got, open := <-ws.Events():
			if !open {
				t.Fatalf("channel closed early (err=%v), want %+v", ws.Err(), want)
			}
			if !equalEvent(got, want) {
				t.Fatalf("first progress event = %+v, want %+v", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %+v: %v", want, ctx.Err())
		}
	})
}
