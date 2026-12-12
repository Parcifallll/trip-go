package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	tripv1 "github.com/Parcifallll/trip-go/internal/generated/trip/v1"
)

type Config struct {
	Addr string
}

type Server struct {
	cfg    Config
	grpc   *grpc.Server
	health *health.Server
	logger *slog.Logger
}

// Interceptors перечисляет цепочки для обычных вызовов и для потоков, снаружи внутрь.
type Interceptors struct {
	Unary  []grpc.UnaryServerInterceptor
	Stream []grpc.StreamServerInterceptor
}

func New(cfg Config, svc *TripService, logger *slog.Logger, interceptors Interceptors) (*Server, error) {
	if cfg.Addr == "" {
		return nil, errors.New("grpc server: address is required")
	}

	srv := grpc.NewServer(
		grpc.ChainUnaryInterceptor(interceptors.Unary...),
		grpc.ChainStreamInterceptor(interceptors.Stream...),
	)
	tripv1.RegisterTripServiceServer(srv, svc)

	healthServer := health.NewServer()
	healthpb.RegisterHealthServer(srv, healthServer)
	healthServer.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthServer.SetServingStatus(tripv1.TripService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)

	reflection.Register(srv)

	return &Server{cfg: cfg, grpc: srv, health: healthServer, logger: logger}, nil
}

// Start занимает порт и обслуживает запросы, пока сервер не остановят.
func (s *Server) Start() error {
	lis, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen grpc %s: %w", s.cfg.Addr, err)
	}

	return s.Serve(lis)
}

// Serve обслуживает запросы на переданном листенере (в тестах это порт, выбранный системой).
func (s *Server) Serve(lis net.Listener) error {
	s.logger.Info("grpc server started", slog.String("addr", lis.Addr().String()))

	if err := s.grpc.Serve(lis); err != nil {
		return fmt.Errorf("serve grpc: %w", err)
	}

	return nil
}

// Shutdown останавливает сервер штатно (GracefulStop дожидается текущих вызовов).
// Если ctx истёк раньше, оставшиеся соединения закрываются принудительно.
func (s *Server) Shutdown(ctx context.Context) error {
	s.health.Shutdown()

	done := make(chan struct{})

	go func() {
		s.grpc.GracefulStop()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		s.grpc.Stop()
		<-done

		return fmt.Errorf("graceful stop grpc: %w", ctx.Err())
	}
}
