package provider

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"smm/internal/client"
	"smm/internal/config"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewBuildsTheRegisteredProvider(t *testing.T) {
	got, err := New(config.Project{ID: "demo", Type: "fake"})

	require.NoError(t, err)
	want, _ := client.FakeClient{}.Secrets(context.Background())
	secrets, err := got.Secrets(context.Background())
	require.NoError(t, err)
	assert.Equal(t, want, secrets)
}

func TestNewBuildsTheYamlProvider(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.yaml")
	require.NoError(t, os.WriteFile(path, []byte("token: abc\n"), 0o600))

	got, err := New(config.Project{ID: "local", Type: "yaml", YAML: &config.YAMLSettings{Path: path}})

	require.NoError(t, err)
	value, err := got.GetSecret(context.Background(), "token")
	require.NoError(t, err)
	assert.Equal(t, "abc", string(value))
}

func TestNewBuildsTheFileProvider(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "billing"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "billing", ".env"), []byte("TOKEN=abc\n"), 0o600))

	got, err := New(config.Project{ID: "env", Type: "file", File: &config.FileSettings{Paths: []config.FilePattern{
		{Pattern: dir + "/*/", FileTypes: []string{".env"}, Name: "[.] fileName"},
	}}})

	require.NoError(t, err)
	secrets, err := got.Secrets(context.Background())
	require.NoError(t, err)
	require.Len(t, secrets, 1)
	assert.Equal(t, "[billing] .env", secrets[0].Name)
	value, err := got.GetSecret(context.Background(), secrets[0].FullPath)
	require.NoError(t, err)
	assert.Equal(t, "TOKEN=abc\n", string(value))
}

type deadlineProbe struct {
	client.FakeClient
	hasDeadline bool
}

func (p *deadlineProbe) Secrets(ctx context.Context) ([]client.SecretInfo, error) {
	_, p.hasDeadline = ctx.Deadline()
	return nil, nil
}

func TestNewBoundsCallsToTheProvider(t *testing.T) {
	t.Cleanup(func() { delete(registry, "probe") })
	probe := &deadlineProbe{}
	Register("probe", func(project config.Project) (client.Client, error) { return probe, nil })

	got, err := New(config.Project{ID: "demo", Type: "probe"})
	require.NoError(t, err)
	_, err = got.Secrets(context.Background())

	require.NoError(t, err)
	assert.True(t, probe.hasDeadline)
}

func TestNewRejectsUnusableEntries(t *testing.T) {
	cases := map[string]struct {
		project config.Project
		wantErr string
	}{
		"unknown type":          {config.Project{ID: "demo", Type: "azure"}, `unknown provider type "azure"`},
		"aws without settings":  {config.Project{ID: "prod", Type: "aws"}, `aws project "prod" needs an aws: block`},
		"type left unresolved":  {config.Project{ID: "demo"}, `unknown provider type ""`},
		"yaml without settings": {config.Project{ID: "local", Type: "yaml"}, `yaml project "local" needs yaml.path`},
		"yaml without path":     {config.Project{ID: "local", Type: "yaml", YAML: &config.YAMLSettings{}}, `yaml project "local" needs yaml.path`},
		"file without settings": {config.Project{ID: "env", Type: "file"}, `file project "env" needs file.paths`},
		"file without pattern":  {config.Project{ID: "env", Type: "file", File: &config.FileSettings{Paths: []config.FilePattern{{}}}}, `file project "env" has a path without pattern`},
		"empty id":              {config.Project{Type: "fake"}, "project entry without id"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := New(tc.project)

			assert.Nil(t, got)
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}
