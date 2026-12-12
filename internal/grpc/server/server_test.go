package server_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"

	"github.com/Parcifallll/trip-go/internal/domain/position"
	"github.com/Parcifallll/trip-go/internal/domain/trip"
	tripv1 "github.com/Parcifallll/trip-go/internal/generated/trip/v1"
	"github.com/Parcifallll/trip-go/internal/grpc/grpcerror"
	"github.com/Parcifallll/trip-go/internal/grpc/interceptor"
	"github.com/Parcifallll/trip-go/internal/grpc/server"
	"github.com/Parcifallll/trip-go/internal/watch"
)

type stubGet struct{}

func (stubGet) Handle(_ context.Context, req *tripv1.GetTripRequest) (*tripv1.Trip, error) {
	if req.GetTripId() == "missing" {
		return nil, grpcerror.From(trip.ErrTripNotFound)
	}

	return &tripv1.Trip{Id: req.GetTripId(), Status: tripv1.TripStatus_TRIP_STATUS_ACTIVE}, nil
}

type stubCreate struct{}

func (stubCreate) Handle(context.Context, *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	panic("handler bug")
}

type stubFinish struct{}

func (stubFinish) Handle(context.Context, *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	return &tripv1.Trip{}, nil
}

type stubAdd struct{}

func (stubAdd) Handle(context.Context, *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	return &tripv1.Position{}, nil
}

type stubWatch struct{ hub *watch.Hub }

func (w stubWatch) Handle(req *tripv1.WatchTripPositionsRequest, stream grpc.ServerStreamingServer[tripv1.Position]) error {
	id, err := uuid.Parse(req.GetTripId())
	if err != nil {
		return grpcerror.From(err)
	}

	sub, err := w.hub.Subscribe(id)
	if err != nil {
		return status.Error(codes.Unavailable, "shutting down")
	}
	defer sub.Close()

	for {
		select {
		case p, ok := <-sub.C():
			if !ok {
				return nil
			}

			if err := stream.Send(&tripv1.Position{Id: p.ID, TripId: p.TripID.String()}); err != nil {
				return err
			}
		case <-stream.Context().Done():
			return stream.Context().Err()
		}
	}
}

type stubList struct{}

func (stubList) Handle(context.Context, *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	return &tripv1.ListPositionsResponse{}, nil
}

func start(t *testing.T) (*server.Server, *grpc.ClientConn) {
	t.Helper()

	srv, conn, _ := startWithHub(t)

	return srv, conn
}

func startWithHub(t *testing.T) (*server.Server, *grpc.ClientConn, *watch.Hub) {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	hub, err := watch.New(4, nil)
	if err != nil {
		t.Fatalf("new hub: %v", err)
	}

	srv, err := server.New(
		server.Config{Addr: "127.0.0.1:0"},
		server.NewTripService(stubCreate{}, stubGet{}, stubFinish{}, stubAdd{}, stubList{}, stubWatch{hub: hub}),
		logger,
		server.Interceptors{
			Unary:  []grpc.UnaryServerInterceptor{interceptor.Logging(logger), interceptor.Recover(logger)},
			Stream: []grpc.StreamServerInterceptor{interceptor.StreamLogging(logger), interceptor.StreamRecover(logger)},
		},
	)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	go func() { _ = srv.Serve(lis) }()

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}

	t.Cleanup(func() {
		_ = conn.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		_ = srv.Shutdown(ctx)
	})

	return srv, conn, hub
}

func TestServer_RoutesCallsToHandlers(t *testing.T) {
	_, conn := start(t)
	client := tripv1.NewTripServiceClient(conn)

	got, err := client.GetTrip(context.Background(), &tripv1.GetTripRequest{TripId: "abc"})
	if err != nil {
		t.Fatalf("GetTrip: %v", err)
	}
	if got.GetId() != "abc" {
		t.Errorf("id = %q, want abc", got.GetId())
	}

	_, err = client.GetTrip(context.Background(), &tripv1.GetTripRequest{TripId: "missing"})
	if status.Code(err) != codes.NotFound {
		t.Errorf("code = %s, want %s", status.Code(err), codes.NotFound)
	}
}

func TestServer_PanicInHandlerBecomesInternal(t *testing.T) {
	_, conn := start(t)

	_, err := tripv1.NewTripServiceClient(conn).CreateTrip(context.Background(), &tripv1.CreateTripRequest{})
	if status.Code(err) != codes.Internal {
		t.Errorf("code = %s, want %s", status.Code(err), codes.Internal)
	}

	// сервер пережил панику и продолжает отвечать
	if _, err := tripv1.NewTripServiceClient(conn).GetTrip(context.Background(), &tripv1.GetTripRequest{TripId: "x"}); err != nil {
		t.Errorf("server must keep serving after a panic: %v", err)
	}
}

func TestServer_HealthCheck(t *testing.T) {
	_, conn := start(t)

	resp, err := healthpb.NewHealthClient(conn).Check(context.Background(), &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("health check: %v", err)
	}
	if resp.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		t.Errorf("status = %s, want SERVING", resp.GetStatus())
	}
}

func TestServer_ShutdownIsGraceful(t *testing.T) {
	srv, _ := start(t)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		t.Errorf("shutdown: %v", err)
	}
}

func TestNew_RejectsEmptyAddress(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	if _, err := server.New(server.Config{}, server.NewTripService(nil, nil, nil, nil, nil, nil), logger, server.Interceptors{}); err == nil {
		t.Fatal("expected an error")
	}
}

func TestServer_WatchTripPositionsStreamsAndEndsWhenTripFinishes(t *testing.T) {
	_, conn, hub := startWithHub(t)
	tripID := uuid.New()

	stream, err := tripv1.NewTripServiceClient(conn).WatchTripPositions(context.Background(),
		&tripv1.WatchTripPositionsRequest{TripId: tripID.String()})
	if err != nil {
		t.Fatalf("WatchTripPositions: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for hub.Subscribers() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the stream was not registered in time")
		}

		time.Sleep(time.Millisecond)
	}

	hub.Publish(position.Position{ID: 1, TripID: tripID})
	hub.Publish(position.Position{ID: 2, TripID: tripID})

	for _, want := range []int64{1, 2} {
		got, err := stream.Recv()
		if err != nil {
			t.Fatalf("recv: %v", err)
		}
		if got.GetId() != want {
			t.Errorf("position id = %d, want %d", got.GetId(), want)
		}
	}

	hub.TripFinished(tripID)

	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Errorf("after the trip finished Recv error = %v, want io.EOF", err)
	}
}

func TestServer_GracefulShutdownWaitsForNoStreamsAfterHubClose(t *testing.T) {
	srv, conn, hub := startWithHub(t)
	tripID := uuid.New()

	stream, err := tripv1.NewTripServiceClient(conn).WatchTripPositions(context.Background(),
		&tripv1.WatchTripPositionsRequest{TripId: tripID.String()})
	if err != nil {
		t.Fatalf("WatchTripPositions: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for hub.Subscribers() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the stream was not registered in time")
		}

		time.Sleep(time.Millisecond)
	}

	hub.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("graceful stop must not hang on an open stream once the hub is closed: %v", err)
	}

	if _, err := stream.Recv(); err != nil && !errors.Is(err, io.EOF) && status.Code(err) != codes.Unavailable {
		t.Errorf("recv error = %v", err)
	}
}
