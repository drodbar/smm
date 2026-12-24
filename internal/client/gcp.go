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
)

type Gcp struct {
	projectID   string
	ctx         context.Context
	client      *secretmanager.Client
	secretInfos []SecretInfo
	cancel      context.CancelFunc
}

func NewGcp(projectID string) (*Gcp, error) {
	ctx, cancel := context.WithCancel(context.Background())
	gcp := &Gcp{projectID: projectID, ctx: ctx, cancel: cancel}
	err := gcp.gcpConnect()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("failed to connect to GCP Secret Manager: %w", err)
	}

	gcp.secretInfos, err = gcp.fetchSecretInfos()
	return gcp, nil
}

func (g *Gcp) gcpConnect() error {

	var err error
	g.client, err = secretmanager.NewClient(g.ctx)

	if err != nil {
		return err
	}
	return nil
}

func (g *Gcp) Secrets() ([]SecretInfo, error) {
	if g.secretInfos == nil {
		secretInfos, err := g.fetchSecretInfos()
		if err != nil {
			return nil, err
		}
		g.secretInfos = secretInfos
	}
	return g.secretInfos, nil
}

func (g *Gcp) fetchSecretInfos() ([]SecretInfo, error) {
	listSecretsReq := &secretmanagerpb.ListSecretsRequest{
		Parent: fmt.Sprintf("projects/%s", g.projectID),
	}

	listSecrets := g.client.ListSecrets(g.ctx, listSecretsReq)

	var secretInfos []SecretInfo

	for {
		secretData, err := listSecrets.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return nil, err
		}

		name := filepath.Base(secretData.Name)

		secretInfo := SecretInfo{
			Name:        name,
			FullPath:    SecretRef(secretData.Name),
			CreateTime:  secretData.CreateTime.AsTime(),
			Labels:      secretData.Labels,
			Annotations: secretData.Annotations,
		}

		secretInfos = append(secretInfos, secretInfo)
	}

	return secretInfos, nil
}

func (g *Gcp) GetSecretVersions(ref SecretRef) ([]Version, error) {
	req := &secretmanagerpb.ListSecretVersionsRequest{
		Parent: string(ref),
	}

	var versions []Version
	it := g.client.ListSecretVersions(g.ctx, req)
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

func (g *Gcp) GetSecret(ref SecretRef) ([]byte, error) {
	return g.accessVersion(ref, "latest")
}

func (g *Gcp) GetSecretVersion(ref SecretRef, id VersionID) ([]byte, error) {
	if id == "" {
		return nil, errEmptyVersionID
	}
	return g.accessVersion(ref, string(id))
}

func (g *Gcp) accessVersion(ref SecretRef, version string) ([]byte, error) {
	name := fmt.Sprintf("%s/versions/%s", ref, version)

	req := &secretmanagerpb.AccessSecretVersionRequest{
		Name: name,
	}

	result, err := g.client.AccessSecretVersion(g.ctx, req)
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

func (g *Gcp) CreateSecret(name string) error {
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

	_, err := g.client.CreateSecret(g.ctx, req)
	if err != nil {
		return fmt.Errorf("failed to create secret %q: %w", name, err)
	}
	g.secretInfos = nil
	log.Info().Msgf("Created secret: %s", name)
	return nil
}

func (g *Gcp) AddSecretVersion(ref SecretRef, payload []byte) error {
	crc32c := crc32.MakeTable(crc32.Castagnoli)
	checksum := int64(crc32.Checksum(payload, crc32c))

	req := &secretmanagerpb.AddSecretVersionRequest{
		Parent: string(ref),
		Payload: &secretmanagerpb.SecretPayload{
			Data:       payload,
			DataCrc32C: &checksum,
		},
	}

	result, err := g.client.AddSecretVersion(g.ctx, req)
	if err != nil {
		return fmt.Errorf("failed to add secret version: %w", err)
	}
	log.Info().Msgf("Added secret version: %s\n", result.Name)
	return nil
}

func (g *Gcp) SearchInSecrets(query string) ([]SecretInfo, error) {
	secretInfos, err := g.fetchSecretInfos()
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
			secretData, err := g.GetSecret(secretInfo.FullPath)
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

func (g *Gcp) DeleteSecret(ref SecretRef) error {
	log.Info().Str("secret", string(ref)).Msg("Deleting secret")

	req := &secretmanagerpb.DeleteSecretRequest{
		Name: string(ref),
	}

	if err := g.client.DeleteSecret(g.ctx, req); err != nil {
		return fmt.Errorf("failed to delete secret %q: %w", ref, err)
	}

	g.secretInfos = nil
	log.Info().Str("secret", string(ref)).Msg("Secret deleted")
	return nil
}

func (g *Gcp) DestroySecretVersion(ref SecretRef, id VersionID) error {
	if id == "" {
		return errEmptyVersionID
	}
	fullPath := fmt.Sprintf("%s/versions/%s", ref, id)
	log.Info().Str("version", fullPath).Msg("Destroying secret version")

	req := &secretmanagerpb.DestroySecretVersionRequest{
		Name: fullPath,
	}

	if _, err := g.client.DestroySecretVersion(g.ctx, req); err != nil {
		return fmt.Errorf("failed to destroy secret version %q: %w", fullPath, err)
	}

	log.Info().Str("version", fullPath).Msg("Secret version destroyed")
	return nil
}

func (g *Gcp) GetSecretInfo(ref SecretRef) (SecretInfo, error) {
	for _, secretInfo := range g.secretInfos {
		if secretInfo.FullPath == ref {
			return secretInfo, nil
		}
	}

	req := &secretmanagerpb.GetSecretRequest{
		Name: string(ref),
	}

	secret, err := g.client.GetSecret(g.ctx, req)
	if err != nil {
		return SecretInfo{}, fmt.Errorf("failed to get secret info: %w", err)
	}

	name := filepath.Base(secret.Name)

	secretInfo := SecretInfo{
		Name:        name,
		FullPath:    SecretRef(secret.Name),
		CreateTime:  secret.CreateTime.AsTime(),
		Labels:      secret.Labels,
		Annotations: secret.Annotations,
	}

	return secretInfo, nil
}
