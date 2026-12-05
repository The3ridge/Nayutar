package etcdstore

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pb "go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/Kaikei-e/Nayutar/core/store"
)

// These tests take the error texts etcdstore matches on from the real grpc and
// clientv3 libraries, so a dependency bump that rewords them fails here.

const (
	smallLimit = 200
	bigSize    = 4000
)

type kvServer struct {
	pb.UnimplementedKVServer
	respond    func(*pb.RangeRequest) (*pb.RangeResponse, error)
	txnRespond func(*pb.TxnRequest) (*pb.TxnResponse, error)
}

func (s *kvServer) Range(_ context.Context, r *pb.RangeRequest) (*pb.RangeResponse, error) {
	return s.respond(r)
}

func (s *kvServer) Txn(_ context.Context, r *pb.TxnRequest) (*pb.TxnResponse, error) {
	if s.txnRespond != nil {
		return s.txnRespond(r)
	}
	return &pb.TxnResponse{Header: &pb.ResponseHeader{ClusterId: 1, Revision: 1}, Succeeded: true}, nil
}

func newKVClientWithHandlers(t *testing.T, respond func(*pb.RangeRequest) (*pb.RangeResponse, error), txnRespond func(*pb.TxnRequest) (*pb.TxnResponse, error), serverOpts []grpc.ServerOption, dialOpts []grpc.DialOption) pb.KVClient {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer(serverOpts...)
	pb.RegisterKVServer(srv, &kvServer{respond: respond, txnRespond: txnRespond})
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	opts := append([]grpc.DialOption{
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	}, dialOpts...)
	conn, err := grpc.NewClient("passthrough:///bufnet", opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return pb.NewKVClient(conn)
}

func newKVClient(t *testing.T, respond func(*pb.RangeRequest) (*pb.RangeResponse, error), serverOpts []grpc.ServerOption, dialOpts []grpc.DialOption) pb.KVClient {
	t.Helper()
	return newKVClientWithHandlers(t, respond, nil, serverOpts, dialOpts)
}

func rangeWith(t *testing.T, kv pb.KVClient, keySize int, callOpts ...grpc.CallOption) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := kv.Range(ctx, &pb.RangeRequest{Key: []byte(strings.Repeat("k", keySize))}, callOpts...)
	return err
}

func TestExceedsSendLimitRecognisesGRPCLimitErrors(t *testing.T) {
	bigRange := func(*pb.RangeRequest) (*pb.RangeResponse, error) {
		return &pb.RangeResponse{
			Header: &pb.ResponseHeader{ClusterId: 1},
			Kvs:    []*mvccpb.KeyValue{{Key: []byte("a"), Value: []byte(strings.Repeat("v", bigSize))}},
			Count:  1,
		}, nil
	}
	small := func(*pb.RangeRequest) (*pb.RangeResponse, error) {
		return &pb.RangeResponse{Header: &pb.ResponseHeader{ClusterId: 1}}, nil
	}
	cases := []struct {
		name    string
		wantSub string
		run     func(t *testing.T) error
	}{
		{
			name:    "client send too large",
			wantSub: sendLimitPrefix,
			run: func(t *testing.T) error {
				kv := newKVClient(t, small, nil, nil)
				return rangeWith(t, kv, bigSize, grpc.MaxCallSendMsgSize(smallLimit))
			},
		},
		{
			name:    "client receive too large",
			wantSub: receiveLimitPrefix,
			run: func(t *testing.T) error {
				kv := newKVClient(t, bigRange, nil, nil)
				return rangeWith(t, kv, 1, grpc.MaxCallRecvMsgSize(smallLimit))
			},
		},
		{
			name:    "server receive too large",
			wantSub: receiveLimitPrefix,
			run: func(t *testing.T) error {
				kv := newKVClient(t, small, []grpc.ServerOption{grpc.MaxRecvMsgSize(smallLimit)}, nil)
				return rangeWith(t, kv, bigSize)
			},
		},
		{
			name:    "server send too large",
			wantSub: sendLimitPrefix,
			run: func(t *testing.T) error {
				kv := newKVClient(t, bigRange, []grpc.ServerOption{grpc.MaxSendMsgSize(smallLimit)}, nil)
				return rangeWith(t, kv, 1)
			},
		},
		{
			name:    "server receive too large after decompression",
			wantSub: decompressLimitSubstr,
			run: func(t *testing.T) error {
				// Repetitive bytes compress well below the limit and expand far above it.
				kv := newKVClient(t, small, []grpc.ServerOption{grpc.MaxRecvMsgSize(smallLimit)}, nil)
				return rangeWith(t, kv, 100000, grpc.UseCompressor(gzip.Name))
			},
		},
		{
			name:    "client receive too large after decompression",
			wantSub: decompressLimitSubstr,
			run: func(t *testing.T) error {
				bigCompressible := func(*pb.RangeRequest) (*pb.RangeResponse, error) {
					return &pb.RangeResponse{
						Header: &pb.ResponseHeader{ClusterId: 1},
						Kvs:    []*mvccpb.KeyValue{{Key: []byte("a"), Value: []byte(strings.Repeat("v", 100000))}},
						Count:  1,
					}, nil
				}
				kv := newKVClient(t, bigCompressible, nil, nil)
				return rangeWith(t, kv, 1, grpc.UseCompressor(gzip.Name), grpc.MaxCallRecvMsgSize(2*smallLimit+bigSize))
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run(t)
			if err == nil {
				t.Fatal("expected a size limit error")
			}
			if got := status.Code(err); got != codes.ResourceExhausted {
				t.Fatalf("code = %v, want ResourceExhausted (err: %v)", got, err)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q does not contain %q", err, tc.wantSub)
			}
			if !exceedsSendLimit(err) {
				t.Errorf("exceedsSendLimit does not recognise %q", err)
			}
			if !errors.Is(mapErr(err), store.ErrTooLarge) {
				t.Errorf("mapErr(%q) is not ErrTooLarge", err)
			}
		})
	}
}

func TestExceedsSendLimitRejectsOtherResourceExhausted(t *testing.T) {
	for _, tc := range []struct {
		name string
		sent error
	}{
		{"no space", rpctypes.ErrGRPCNoSpace},
		{"too many requests", rpctypes.ErrGRPCRequestTooManyRequests},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kv := newKVClient(t, func(*pb.RangeRequest) (*pb.RangeResponse, error) { return nil, tc.sent }, nil, nil)
			err := rangeWith(t, kv, 1)
			if status.Code(err) != codes.ResourceExhausted {
				t.Fatalf("code = %v, want ResourceExhausted (err: %v)", status.Code(err), err)
			}
			for name, e := range map[string]error{"raw": err, "converted": rpctypes.Error(err)} {
				if exceedsSendLimit(e) {
					t.Errorf("%s: exceedsSendLimit recognises %q", name, e)
				}
				if errors.Is(mapErr(e), store.ErrTooLarge) {
					t.Errorf("%s: mapErr(%q) is ErrTooLarge", name, e)
				}
			}
		})
	}
}

type stubWatchClient struct{ pb.WatchClient }

func TestNoStreamErrorIsRecognised(t *testing.T) {
	w := clientv3.NewWatchFromWatchClient(stubWatchClient{}, nil)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	err := w.RequestProgress(context.Background())
	if err == nil {
		t.Fatal("RequestProgress on a closed watcher succeeded")
	}
	if !isNoStream(err) {
		t.Fatalf("isNoStream does not recognise %q", err)
	}
	if isNoStream(context.Canceled) {
		t.Error("isNoStream recognises context.Canceled")
	}
}

func newBufStore(t *testing.T, txnRespond func(*pb.TxnRequest) (*pb.TxnResponse, error), serverOpts []grpc.ServerOption, dialOpts []grpc.DialOption) *Store {
	t.Helper()
	kv := newKVClientWithHandlers(t, nil, txnRespond, serverOpts, dialOpts)
	return New(&clientv3.Client{KV: clientv3.NewKVFromKVClient(kv, nil)})
}

func TestTxnPreApplyErrorsAndRecvLimitSafety(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	t.Run("ErrInvalidArgument rejects before RPC", func(t *testing.T) {
		var called atomic.Int32
		st := newBufStore(t, func(*pb.TxnRequest) (*pb.TxnResponse, error) {
			called.Add(1)
			return &pb.TxnResponse{Header: &pb.ResponseHeader{Revision: 2}, Succeeded: true}, nil
		}, nil, nil)

		cases := []struct {
			name string
			cmps []store.Cmp
			ops  []store.Op
		}{
			{"duplicate key", nil, []store.Op{{Type: store.OpPut, Key: "k", Value: []byte("1")}, {Type: store.OpPut, Key: "k", Value: []byte("2")}}},
			{"empty key op", nil, []store.Op{{Type: store.OpPut, Key: "", Value: []byte("1")}}},
			{"negative cmp rev", []store.Cmp{{Key: "k", Op: store.CmpEqual, ModRev: -1}}, []store.Op{{Type: store.OpPut, Key: "a", Value: []byte("1")}}},
		}
		for _, tc := range cases {
			_, _, err := st.Txn(ctx, tc.cmps, tc.ops)
			if !errors.Is(err, store.ErrInvalidArgument) {
				t.Errorf("%s: err = %v, want ErrInvalidArgument", tc.name, err)
			}
		}
		if got := called.Load(); got != 0 {
			t.Fatalf("server Txn called %d times on invalid arguments, want 0", got)
		}
	})

	t.Run("oversized Txn above maxTxnRequestBytes maps to ErrTooLarge before RPC", func(t *testing.T) {
		var called atomic.Int32
		st := newBufStore(t, func(*pb.TxnRequest) (*pb.TxnResponse, error) {
			called.Add(1)
			return &pb.TxnResponse{Header: &pb.ResponseHeader{Revision: 2}, Succeeded: true}, nil
		}, nil, []grpc.DialOption{grpc.WithDefaultCallOptions(grpc.MaxCallSendMsgSize(maxTxnRequestBytes))})

		_, _, err := st.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "k", Value: []byte(strings.Repeat("v", 4<<20))}})
		if !errors.Is(err, store.ErrTooLarge) {
			t.Fatalf("oversized Txn err = %v, want store.ErrTooLarge", err)
		}
		if got := called.Load(); got != 0 {
			t.Fatalf("server Txn called %d times on oversized Txn, want 0", got)
		}
	})

	t.Run("txnRequestBytes upper bound and OpDelete ignored Value under 2 MiB MaxCallSendMsgSize", func(t *testing.T) {
		var called atomic.Int32
		st := newBufStore(t, func(*pb.TxnRequest) (*pb.TxnResponse, error) {
			called.Add(1)
			return &pb.TxnResponse{Header: &pb.ResponseHeader{Revision: 2}, Succeeded: true}, nil
		}, nil, []grpc.DialOption{grpc.WithDefaultCallOptions(grpc.MaxCallSendMsgSize(maxTxnRequestBytes))})

		// Compare-only Txn with the two implicit count-only probe ops:
		// key of (maxTxnRequestBytes - 32) previously slipped past the guard and hit gRPC ResourceExhausted.
		oldBoundaryCmp := []store.Cmp{{Key: strings.Repeat("c", maxTxnRequestBytes-32), Op: store.CmpNotEqual, ModRev: math.MaxInt64}}
		if _, _, err := st.Txn(ctx, oldBoundaryCmp, nil); !errors.Is(err, store.ErrTooLarge) {
			t.Fatalf("compare-only oversized Txn err = %v, want store.ErrTooLarge", err)
		}
		if got := called.Load(); got != 0 {
			t.Fatalf("server Txn called %d times on compare-only oversized Txn, want 0", got)
		}

		// Exact admitted compare-only boundary (single large cmp + two probes == maxTxnRequestBytes) succeeds,
		// and +1 byte rejects pre-RPC with store.ErrTooLarge.
		probeOverhead := 2 * (len(probeKey) + 32)
		maxCmpKey := maxTxnRequestBytes - probeOverhead - 32
		exactCmp := []store.Cmp{{Key: strings.Repeat("c", maxCmpKey), Op: store.CmpNotEqual, ModRev: math.MaxInt64}}
		if got := txnRequestBytes(exactCmp, nil); got != maxTxnRequestBytes {
			t.Fatalf("txnRequestBytes(exactCmp, nil) = %d, want %d", got, maxTxnRequestBytes)
		}
		ok, _, err := st.Txn(ctx, exactCmp, nil)
		if !ok || err != nil {
			t.Fatalf("compare-only exact boundary Txn = (%v, %v), want (true, nil)", ok, err)
		}
		overCmp := []store.Cmp{{Key: strings.Repeat("c", maxCmpKey+1), Op: store.CmpNotEqual, ModRev: math.MaxInt64}}
		beforeOver := called.Load()
		if _, _, err := st.Txn(ctx, overCmp, nil); !errors.Is(err, store.ErrTooLarge) {
			t.Fatalf("compare-only boundary+1 err = %v, want store.ErrTooLarge", err)
		}
		if called.Load() != beforeOver {
			t.Fatalf("compare-only boundary+1 invoked server RPC")
		}

		// Many small compares summing to <= maxTxnRequestBytes also stay under gRPC's 2 MiB send limit.
		manyCount := (maxTxnRequestBytes - probeOverhead) / (4 + 32)
		manyCmps := make([]store.Cmp, manyCount)
		for i := range manyCmps {
			manyCmps[i] = store.Cmp{Key: fmt.Sprintf("k%03x", i&0xfff), Op: store.CmpNotEqual, ModRev: math.MaxInt64}
		}
		if got := txnRequestBytes(manyCmps, nil); got > maxTxnRequestBytes {
			t.Fatalf("manyCmps txnRequestBytes = %d > %d", got, maxTxnRequestBytes)
		}
		ok, _, err = st.Txn(ctx, manyCmps, nil)
		if !ok || err != nil {
			t.Fatalf("many small compares Txn = (%v, %v), want (true, nil)", ok, err)
		}

		// OpPut at exact boundary succeeds under 2 MiB MaxCallSendMsgSize; +1 byte rejects pre-RPC.
		exactPut := []store.Op{{Type: store.OpPut, Key: "k", Value: []byte(strings.Repeat("v", maxTxnRequestBytes-33))}}
		if got := txnRequestBytes(nil, exactPut); got != maxTxnRequestBytes {
			t.Fatalf("txnRequestBytes(nil, exactPut) = %d, want %d", got, maxTxnRequestBytes)
		}
		ok, _, err = st.Txn(ctx, nil, exactPut)
		if !ok || err != nil {
			t.Fatalf("OpPut exact boundary Txn = (%v, %v), want (true, nil)", ok, err)
		}
		overPut := []store.Op{{Type: store.OpPut, Key: "k", Value: []byte(strings.Repeat("v", maxTxnRequestBytes-32))}}
		beforeOver = called.Load()
		if _, _, err := st.Txn(ctx, nil, overPut); !errors.Is(err, store.ErrTooLarge) {
			t.Fatalf("OpPut boundary+1 err = %v, want store.ErrTooLarge", err)
		}
		if called.Load() != beforeOver {
			t.Fatalf("OpPut boundary+1 invoked server RPC")
		}

		// OpDelete ignores op.Value per Store contract, so a large residual Value must succeed.
		beforeDel := called.Load()
		ok, _, err = st.Txn(ctx, nil, []store.Op{{Type: store.OpDelete, Key: "k", Value: make([]byte, 3<<20)}})
		if !ok || err != nil {
			t.Fatalf("OpDelete with ignored 3 MiB Value = (%v, %v), want (true, nil)", ok, err)
		}
		if called.Load() != beforeDel+1 {
			t.Fatalf("OpDelete with ignored 3 MiB Value did not reach server")
		}

		// OpDelete with an oversized key itself still rejects pre-RPC with store.ErrTooLarge.
		beforeDel = called.Load()
		if _, _, err := st.Txn(ctx, nil, []store.Op{{Type: store.OpDelete, Key: strings.Repeat("d", maxTxnRequestBytes-31)}}); !errors.Is(err, store.ErrTooLarge) {
			t.Fatalf("OpDelete oversized key err = %v, want store.ErrTooLarge", err)
		}
		if called.Load() != beforeDel {
			t.Fatalf("OpDelete oversized key invoked server RPC")
		}
	})

	t.Run("post-apply server MaxSendMsgSize on TxnResponse does NOT map to ErrTooLarge", func(t *testing.T) {
		var applied atomic.Int32
		st := newBufStore(t, func(*pb.TxnRequest) (*pb.TxnResponse, error) {
			applied.Add(1)
			resps := make([]*pb.ResponseOp, 20)
			for i := range resps {
				resps[i] = &pb.ResponseOp{
					Response: &pb.ResponseOp_ResponsePut{
						ResponsePut: &pb.PutResponse{
							Header: &pb.ResponseHeader{ClusterId: 1, MemberId: 2, Revision: 99, RaftTerm: 3},
						},
					},
				}
			}
			return &pb.TxnResponse{
				Header:    &pb.ResponseHeader{ClusterId: 1, MemberId: 2, Revision: 99, RaftTerm: 3},
				Succeeded: true,
				Responses: resps,
			}, nil
		}, []grpc.ServerOption{grpc.MaxSendMsgSize(smallLimit)}, nil)

		_, _, err := st.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "k", Value: []byte("v")}})
		if err == nil {
			t.Fatal("expected server MaxSendMsgSize error, got nil")
		}
		if applied.Load() != 1 {
			t.Fatalf("applied = %d, want 1 (post-apply server send failure)", applied.Load())
		}
		if got := status.Code(err); got != codes.ResourceExhausted {
			t.Fatalf("code = %v, want ResourceExhausted (err: %v)", got, err)
		}
		if errors.Is(err, store.ErrTooLarge) {
			t.Fatalf("post-apply server MaxSendMsgSize must not map to store.ErrTooLarge, got %v", err)
		}
	})

	t.Run("etcd ErrTooManyOps and ErrRequestTooLarge map to ErrTooLarge", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"too many ops", rpctypes.ErrGRPCTooManyOps},
			{"request too large", rpctypes.ErrGRPCRequestTooLarge},
		} {
			t.Run(tc.name, func(t *testing.T) {
				st := newBufStore(t, func(*pb.TxnRequest) (*pb.TxnResponse, error) {
					return nil, tc.err
				}, nil, nil)
				_, _, err := st.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "k", Value: []byte("v")}})
				if !errors.Is(err, store.ErrTooLarge) {
					t.Fatalf("%s: err = %v, want store.ErrTooLarge", tc.name, err)
				}
			})
		}
	})

	t.Run("post-apply client receive limit does NOT map to ErrTooLarge", func(t *testing.T) {
		var applied atomic.Int32
		st := newBufStore(t, func(req *pb.TxnRequest) (*pb.TxnResponse, error) {
			applied.Add(1)
			resps := make([]*pb.ResponseOp, 20)
			for i := range resps {
				resps[i] = &pb.ResponseOp{
					Response: &pb.ResponseOp_ResponsePut{
						ResponsePut: &pb.PutResponse{
							Header: &pb.ResponseHeader{ClusterId: 1, MemberId: 2, Revision: 99, RaftTerm: 3},
						},
					},
				}
			}
			return &pb.TxnResponse{
				Header:    &pb.ResponseHeader{ClusterId: 1, MemberId: 2, Revision: 99, RaftTerm: 3},
				Succeeded: true,
				Responses: resps,
			}, nil
		}, nil, []grpc.DialOption{grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(smallLimit))})

		_, _, err := st.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "k", Value: []byte("v")}})
		if err == nil {
			t.Fatal("expected receive limit error, got nil")
		}
		if applied.Load() != 1 {
			t.Fatalf("applied = %d, want 1 (post-apply receive failure)", applied.Load())
		}
		if errors.Is(err, store.ErrTooLarge) {
			t.Fatalf("post-apply client receive limit must not map to store.ErrTooLarge, got %v", err)
		}
	})

	t.Run("post-apply client receive decompression limit does NOT map to ErrTooLarge", func(t *testing.T) {
		var applied atomic.Int32
		st := newBufStore(t, func(*pb.TxnRequest) (*pb.TxnResponse, error) {
			applied.Add(1)
			resps := make([]*pb.ResponseOp, 1000)
			for i := range resps {
				resps[i] = &pb.ResponseOp{
					Response: &pb.ResponseOp_ResponsePut{
						ResponsePut: &pb.PutResponse{
							Header: &pb.ResponseHeader{ClusterId: 1, MemberId: 2, Revision: 99, RaftTerm: 3},
						},
					},
				}
			}
			return &pb.TxnResponse{
				Header:    &pb.ResponseHeader{ClusterId: 1, MemberId: 2, Revision: 99, RaftTerm: 3},
				Succeeded: true,
				Responses: resps,
			}, nil
		}, nil, []grpc.DialOption{
			grpc.WithDefaultCallOptions(
				grpc.UseCompressor(gzip.Name),
				grpc.MaxCallRecvMsgSize(2*smallLimit+bigSize),
			),
		})

		_, _, err := st.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "k", Value: []byte("v")}})
		if err == nil {
			t.Fatal("expected decompression receive limit error, got nil")
		}
		if applied.Load() != 1 {
			t.Fatalf("applied = %d, want 1", applied.Load())
		}
		if errors.Is(err, store.ErrTooLarge) {
			t.Fatalf("post-apply decompression receive limit must not map to store.ErrTooLarge, got %v", err)
		}
	})
}
