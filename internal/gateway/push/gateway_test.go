package push_test

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Parcifallll/trip-go/internal/gateway/push"
	pushv1 "github.com/Parcifallll/trip-go/internal/generated/push/v1"
)

var (
	tripID   = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	driverID = uuid.MustParse("22222222-2222-2222-2222-222222222222")
)

type fakePushServer struct {
	pushv1.UnimplementedPushServiceServer

	mu      sync.Mutex
	err     error
	delay   time.Duration
	request *pushv1.SendPushRequest
}

func (s *fakePushServer) SendPush(ctx context.Context, req *pushv1.SendPushRequest) (*pushv1.SendPushResponse, error) {
	s.mu.Lock()
	s.request = req
	err, delay := s.err, s.delay
	s.mu.Unlock()

	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	if err != nil {
		return nil, err
	}

	return &pushv1.SendPushResponse{MessageId: "m-1", AcceptedAt: timestamppb.Now()}, nil
}

type callRecorder struct {
	mu    sync.Mutex
	codes []int
}

func (r *callRecorder) ClientCall(_ context.Context, _ string, code int, _ time.Duration) {
	r.mu.Lock()
	r.codes = append(r.codes, code)
	r.mu.Unlock()
}

func (r *callRecorder) last() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.codes) == 0 {
		return -1
	}

	return r.codes[len(r.codes)-1]
}

func startServer(t *testing.T, fake *fakePushServer) string {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	srv := grpc.NewServer()
	pushv1.RegisterPushServiceServer(srv, fake)

	go func() { _ = srv.Serve(lis) }()

	t.Cleanup(srv.Stop)

	return lis.Addr().String()
}

func newGateway(t *testing.T, addr string, timeout time.Duration) (*push.Gateway, *callRecorder) {
	t.Helper()

	rec := &callRecorder{}

	g, err := push.New(push.Config{Addr: addr, Timeout: timeout}, noop.NewTracerProvider().Tracer("test"), rec)
	if err != nil {
		t.Fatalf("new gateway: %v", err)
	}

	t.Cleanup(func() { _ = g.Close() })

	return g, rec
}

func TestGateway_RequestPosition_Success(t *testing.T) {
	fake := &fakePushServer{}
	g, rec := newGateway(t, startServer(t, fake), time.Second)

	if err := g.RequestPosition(context.Background(), tripID, driverID); err != nil {
		t.Fatalf("request position: %v", err)
	}

	req := fake.request
	if req.GetRecipientId() != driverID.String() {
		t.Errorf("recipient = %q, want %q", req.GetRecipientId(), driverID)
	}
	if req.GetKind() != pushv1.PushKind_PUSH_KIND_REQUEST_POSITION {
		t.Errorf("kind = %v, want REQUEST_POSITION", req.GetKind())
	}
	if req.GetData()["trip_id"] != tripID.String() {
		t.Errorf("data = %v, want trip_id %s", req.GetData(), tripID)
	}
	if req.GetRequestId() == "" {
		t.Error("request_id must not be empty")
	}
	if got := rec.last(); got != int(codes.OK) {
		t.Errorf("recorded code = %d, want OK", got)
	}
}

func TestGateway_RequestPosition_StatusCodesAreDistinguished(t *testing.T) {
	for _, code := range []codes.Code{codes.Unavailable, codes.ResourceExhausted, codes.Internal} {
		t.Run(code.String(), func(t *testing.T) {
			fake := &fakePushServer{err: status.Error(code, "boom")}
			g, rec := newGateway(t, startServer(t, fake), time.Second)

			err := g.RequestPosition(context.Background(), tripID, driverID)

			var callErr *push.CallError
			if !errors.As(err, &callErr) {
				t.Fatalf("error = %v, want *push.CallError", err)
			}
			if callErr.Code != code {
				t.Errorf("code = %s, want %s", callErr.Code, code)
			}
			if got := rec.last(); got != int(code) {
				t.Errorf("recorded code = %d, want %d", got, code)
			}
		})
	}
}

func TestGateway_RequestPosition_Timeout(t *testing.T) {
	fake := &fakePushServer{delay: 2 * time.Second}
	g, _ := newGateway(t, startServer(t, fake), 100*time.Millisecond)

	start := time.Now()
	err := g.RequestPosition(context.Background(), tripID, driverID)

	var callErr *push.CallError
	if !errors.As(err, &callErr) || callErr.Code != codes.DeadlineExceeded {
		t.Fatalf("error = %v, want DEADLINE_EXCEEDED", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("call took %s, the timeout must cut it short", elapsed)
	}
}

func TestGateway_RequestPosition_ContextCancelled(t *testing.T) {
	fake := &fakePushServer{delay: 2 * time.Second}
	g, _ := newGateway(t, startServer(t, fake), 5*time.Second)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)

	err := g.RequestPosition(ctx, tripID, driverID)

	var callErr *push.CallError
	if !errors.As(err, &callErr) || callErr.Code != codes.Canceled {
		t.Fatalf("error = %v, want CANCELED", err)
	}
}

func TestGateway_RequestPosition_TransportError(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	addr := lis.Addr().String()
	_ = lis.Close()

	g, _ := newGateway(t, addr, 500*time.Millisecond)

	err = g.RequestPosition(context.Background(), tripID, driverID)

	var callErr *push.CallError
	if !errors.As(err, &callErr) {
		t.Fatalf("error = %v, want *push.CallError", err)
	}
	if callErr.Code != codes.Unavailable && callErr.Code != codes.DeadlineExceeded {
		t.Errorf("code = %s, want UNAVAILABLE or DEADLINE_EXCEEDED", callErr.Code)
	}
}

func TestNew_RejectsInvalidConfig(t *testing.T) {
	tests := map[string]push.Config{
		"empty address": {Timeout: time.Second},
		"zero timeout":  {Addr: "localhost:1"},
	}

	for name, cfg := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := push.New(cfg, noop.NewTracerProvider().Tracer("test"), nil); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}
