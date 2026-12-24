package client

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/secretmanager/apiv1/secretmanagerpb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const testSecretRef = SecretRef("projects/demo/secrets/api-key")

type secretManagerStub struct {
	secretmanagerpb.UnimplementedSecretManagerServiceServer

	mu        sync.Mutex
	unbounded []string
	hang      bool
}

func (s *secretManagerStub) record(ctx context.Context, method string) error {
	s.mu.Lock()
	if _, bounded := ctx.Deadline(); !bounded {
		s.unbounded = append(s.unbounded, method)
	}
	hang := s.hang
	s.mu.Unlock()

	if hang {
		<-ctx.Done()
		return status.FromContextError(ctx.Err()).Err()
	}
	return nil
}

func (s *secretManagerStub) setHang(hang bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hang = hang
}

func (s *secretManagerStub) ListSecrets(ctx context.Context, _ *secretmanagerpb.ListSecretsRequest) (*secretmanagerpb.ListSecretsResponse, error) {
	return &secretmanagerpb.ListSecretsResponse{Secrets: []*secretmanagerpb.Secret{
		{Name: string(testSecretRef), CreateTime: timestamppb.Now()},
	}}, s.record(ctx, "ListSecrets")
}

func (s *secretManagerStub) GetSecret(ctx context.Context, req *secretmanagerpb.GetSecretRequest) (*secretmanagerpb.Secret, error) {
	return &secretmanagerpb.Secret{Name: req.Name, CreateTime: timestamppb.Now()}, s.record(ctx, "GetSecret")
}

func (s *secretManagerStub) CreateSecret(ctx context.Context, req *secretmanagerpb.CreateSecretRequest) (*secretmanagerpb.Secret, error) {
	return &secretmanagerpb.Secret{Name: req.SecretId}, s.record(ctx, "CreateSecret")
}

func (s *secretManagerStub) DeleteSecret(ctx context.Context, _ *secretmanagerpb.DeleteSecretRequest) (*emptypb.Empty, error) {
	return &emptypb.Empty{}, s.record(ctx, "DeleteSecret")
}

func (s *secretManagerStub) ListSecretVersions(ctx context.Context, req *secretmanagerpb.ListSecretVersionsRequest) (*secretmanagerpb.ListSecretVersionsResponse, error) {
	return &secretmanagerpb.ListSecretVersionsResponse{Versions: []*secretmanagerpb.SecretVersion{
		{Name: req.Parent + "/versions/1", CreateTime: timestamppb.Now()},
	}}, s.record(ctx, "ListSecretVersions")
}

func (s *secretManagerStub) AccessSecretVersion(ctx context.Context, req *secretmanagerpb.AccessSecretVersionRequest) (*secretmanagerpb.AccessSecretVersionResponse, error) {
	return &secretmanagerpb.AccessSecretVersionResponse{
		Name:    req.Name,
		Payload: &secretmanagerpb.SecretPayload{Data: []byte("value")},
	}, s.record(ctx, "AccessSecretVersion")
}

func (s *secretManagerStub) AddSecretVersion(ctx context.Context, req *secretmanagerpb.AddSecretVersionRequest) (*secretmanagerpb.SecretVersion, error) {
	return &secretmanagerpb.SecretVersion{Name: req.Parent + "/versions/2"}, s.record(ctx, "AddSecretVersion")
}

func (s *secretManagerStub) DestroySecretVersion(ctx context.Context, req *secretmanagerpb.DestroySecretVersionRequest) (*secretmanagerpb.SecretVersion, error) {
	return &secretmanagerpb.SecretVersion{Name: req.Name}, s.record(ctx, "DestroySecretVersion")
}

func connectGcp(t *testing.T, stub *secretManagerStub) *Gcp {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	server := grpc.NewServer()
	secretmanagerpb.RegisterSecretManagerServiceServer(server, stub)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	gcp, err := newGcp("demo",
		option.WithEndpoint(listener.Addr().String()),
		option.WithoutAuthentication(),
		option.WithGRPCDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())),
	)
	require.NoError(t, err)
	return gcp
}

func TestBoundedGcpCallsReachTheProviderWithADeadline(t *testing.T) {
	stub := &secretManagerStub{}
	gcp := Bounded(connectGcp(t, stub), time.Minute)
	t.Cleanup(func() { _ = gcp.Close() })
	ctx := context.Background()

	calls := map[string]func() error{
		"Secrets":              func() error { _, err := gcp.Secrets(ctx); return err },
		"GetSecretInfo":        func() error { _, err := gcp.GetSecretInfo(ctx, testSecretRef); return err },
		"CreateSecret":         func() error { _, err := gcp.CreateSecret(ctx, "new-secret"); return err },
		"DeleteSecret":         func() error { return gcp.DeleteSecret(ctx, testSecretRef) },
		"GetSecretVersions":    func() error { _, err := gcp.GetSecretVersions(ctx, testSecretRef); return err },
		"GetSecret":            func() error { _, err := gcp.GetSecret(ctx, testSecretRef); return err },
		"GetSecretVersion":     func() error { _, err := gcp.GetSecretVersion(ctx, testSecretRef, "1"); return err },
		"AddSecretVersion":     func() error { return gcp.AddSecretVersion(ctx, testSecretRef, []byte("value")) },
		"DestroySecretVersion": func() error { return gcp.DestroySecretVersion(ctx, testSecretRef, "1") },
	}
	for name, call := range calls {
		assert.NoError(t, call(), name)
	}

	assert.Empty(t, stub.unbounded, "calls reached the provider without a deadline")
}

func TestBoundedGcpCallGivesUpWhenTheProviderHangs(t *testing.T) {
	stub := &secretManagerStub{}
	gcp := Bounded(connectGcp(t, stub), 200*time.Millisecond)
	t.Cleanup(func() { _ = gcp.Close() })
	stub.setHang(true)

	_, err := gcp.GetSecret(context.Background(), testSecretRef)

	assert.Equal(t, codes.DeadlineExceeded, status.Code(err))
}

func TestGcpCloseReleasesTheConnection(t *testing.T) {
	gcp := connectGcp(t, &secretManagerStub{})

	require.NoError(t, gcp.Close())

	_, err := gcp.GetSecret(context.Background(), testSecretRef)
	assert.Equal(t, codes.Canceled, status.Code(err))
}
