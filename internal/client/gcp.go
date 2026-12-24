package client

import (
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"path/filepath"
	"strings"
	"sync"

	secretmanager "cloud.google.com/go/secretmanager/apiv1"
	"cloud.google.com/go/secretmanager/apiv1/secretmanagerpb"
	"github.com/rs/zerolog/log"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
)

type Gcp struct {
	projectID string
	client    *secretmanager.Client
}

func NewGcp(projectID string) (*Gcp, error) {
	return newGcp(projectID)
}

func newGcp(projectID string, opts ...option.ClientOption) (*Gcp, error) {
	// The SDK does not say whether this context must outlive the client, so it
	// is never cancelled; Close releases the connection instead.
	sdkClient, err := secretmanager.NewClient(context.Background(), opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to GCP Secret Manager: %w", err)
	}
	return &Gcp{projectID: projectID, client: sdkClient}, nil
}

func (g *Gcp) Close() error {
	return g.client.Close()
}

func (g *Gcp) Secrets(ctx context.Context) ([]SecretInfo, error) {
	listSecretsReq := &secretmanagerpb.ListSecretsRequest{
		Parent: fmt.Sprintf("projects/%s", g.projectID),
	}

	listSecrets := g.client.ListSecrets(ctx, listSecretsReq)

	var secretInfos []SecretInfo

	for {
		secretData, err := listSecrets.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return nil, err
		}

		secretInfos = append(secretInfos, secretInfoFrom(secretData))
	}

	return secretInfos, nil
}

func secretInfoFrom(secret *secretmanagerpb.Secret) SecretInfo {
	return SecretInfo{
		Name:       filepath.Base(secret.Name),
		FullPath:   SecretRef(secret.Name),
		CreateTime: secret.CreateTime.AsTime(),
		Metadata:   labelsAndAnnotations(secret.Labels, secret.Annotations),
	}
}

func (g *Gcp) GetSecretVersions(ctx context.Context, ref SecretRef) ([]Version, error) {
	req := &secretmanagerpb.ListSecretVersionsRequest{
		Parent: string(ref),
	}

	var versions []Version
	it := g.client.ListSecretVersions(ctx, req)
	for {
		resp, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		}

		if err != nil {
			return nil, fmt.Errorf("failed to list secret versions: %w", err)
		}

		versions = append(versions, Version{
			ID:        VersionID(filepath.Base(resp.Name)),
			State:     resp.State.String(),
			CreatedAt: resp.CreateTime.AsTime(),
		})
	}

	// GetSecret reads the "latest" alias, which GCP resolves to the most
	// recently created version.
	markNewestCurrent(versions)
	return versions, nil
}

func (g *Gcp) GetSecret(ctx context.Context, ref SecretRef) ([]byte, error) {
	return g.accessVersion(ctx, ref, "latest")
}

func (g *Gcp) GetSecretVersion(ctx context.Context, ref SecretRef, id VersionID) ([]byte, error) {
	if id == "" {
		return nil, errEmptyVersionID
	}
	return g.accessVersion(ctx, ref, string(id))
}

func (g *Gcp) accessVersion(ctx context.Context, ref SecretRef, version string) ([]byte, error) {
	name := fmt.Sprintf("%s/versions/%s", ref, version)

	req := &secretmanagerpb.AccessSecretVersionRequest{
		Name: name,
	}

	result, err := g.client.AccessSecretVersion(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to access secret version %q: %w", name, err)
	}

	if want := result.Payload.DataCrc32C; want != nil {
		got := int64(crc32.Checksum(result.Payload.Data, crc32.MakeTable(crc32.Castagnoli)))
		if got != *want {
			return nil, fmt.Errorf("data corruption detected: expected crc32c of %d but got %d", *want, got)
		}
	}

	return result.Payload.Data, nil
}

func (g *Gcp) CreateSecret(ctx context.Context, name string) error {
	parent := fmt.Sprintf("projects/%s", g.projectID)
	req := &secretmanagerpb.CreateSecretRequest{
		Parent:   parent,
		SecretId: name,
		Secret: &secretmanagerpb.Secret{
			Replication: &secretmanagerpb.Replication{
				Replication: &secretmanagerpb.Replication_Automatic_{
					Automatic: &secretmanagerpb.Replication_Automatic{},
				},
			},
		},
	}

	_, err := g.client.CreateSecret(ctx, req)
	if err != nil {
		return fmt.Errorf("failed to create secret %q: %w", name, err)
	}
	log.Info().Msgf("Created secret: %s", name)
	return nil
}

func (g *Gcp) AddSecretVersion(ctx context.Context, ref SecretRef, payload []byte) error {
	crc32c := crc32.MakeTable(crc32.Castagnoli)
	checksum := int64(crc32.Checksum(payload, crc32c))

	req := &secretmanagerpb.AddSecretVersionRequest{
		Parent: string(ref),
		Payload: &secretmanagerpb.SecretPayload{
			Data:       payload,
			DataCrc32C: &checksum,
		},
	}

	result, err := g.client.AddSecretVersion(ctx, req)
	if err != nil {
		return fmt.Errorf("failed to add secret version: %w", err)
	}
	log.Info().Msgf("Added secret version: %s\n", result.Name)
	return nil
}

func (g *Gcp) SearchInSecrets(ctx context.Context, query string) ([]SecretInfo, error) {
	secretInfos, err := g.Secrets(ctx)
	if err != nil {
		return nil, err
	}

	var foundSecrets []SecretInfo
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, secretInfo := range secretInfos {
		wg.Add(1)
		go func(secretInfo SecretInfo) {
			defer wg.Done()
			secretData, err := g.GetSecret(ctx, secretInfo.FullPath)
			if err != nil {
				log.Error().Err(err).Str("secret", string(secretInfo.FullPath)).Msg("failed to get secret during search")
				return
			}

			if strings.Contains(string(secretData), query) {
				mu.Lock()
				foundSecrets = append(foundSecrets, secretInfo)
				mu.Unlock()
			}
		}(secretInfo)
	}

	wg.Wait()
	return foundSecrets, nil
}

func (g *Gcp) Capabilities() Capabilities {
	return Capabilities{DestroyVersion: true}
}

func (g *Gcp) DeleteSecret(ctx context.Context, ref SecretRef) error {
	log.Info().Str("secret", string(ref)).Msg("Deleting secret")

	req := &secretmanagerpb.DeleteSecretRequest{
		Name: string(ref),
	}

	if err := g.client.DeleteSecret(ctx, req); err != nil {
		return fmt.Errorf("failed to delete secret %q: %w", ref, err)
	}

	log.Info().Str("secret", string(ref)).Msg("Secret deleted")
	return nil
}

func (g *Gcp) DestroySecretVersion(ctx context.Context, ref SecretRef, id VersionID) error {
	if id == "" {
		return errEmptyVersionID
	}
	fullPath := fmt.Sprintf("%s/versions/%s", ref, id)
	log.Info().Str("version", fullPath).Msg("Destroying secret version")

	req := &secretmanagerpb.DestroySecretVersionRequest{
		Name: fullPath,
	}

	if _, err := g.client.DestroySecretVersion(ctx, req); err != nil {
		return fmt.Errorf("failed to destroy secret version %q: %w", fullPath, err)
	}

	log.Info().Str("version", fullPath).Msg("Secret version destroyed")
	return nil
}

func (g *Gcp) GetSecretInfo(ctx context.Context, ref SecretRef) (SecretInfo, error) {
	secret, err := g.client.GetSecret(ctx, &secretmanagerpb.GetSecretRequest{Name: string(ref)})
	if err != nil {
		return SecretInfo{}, fmt.Errorf("failed to get secret info: %w", err)
	}
	return secretInfoFrom(secret), nil
}
