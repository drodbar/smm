package provider

import (
	"context"
	"errors"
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
	Register("probe", func(project config.Project) (client.Client, error) { return probe, nil }, nil)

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
		"unknown type":         {config.Project{ID: "demo", Type: "azure"}, `unknown provider type "azure"`},
		"aws without adapter":  {config.Project{ID: "prod", Type: "aws", AWS: &config.AWSSettings{Region: "eu-west-1"}}, `unknown provider type "aws"`},
		"type left unresolved": {config.Project{ID: "demo"}, `unknown provider type ""`},
		"empty id":             {config.Project{Type: "fake"}, "project entry without id"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := New(tc.project)

			assert.Nil(t, got)
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestRegisterAddsAProviderGuardedByItsValidate(t *testing.T) {
	t.Cleanup(func() { delete(registry, "custom") })
	built := false
	Register("custom", func(project config.Project) (client.Client, error) {
		built = true
		return client.FakeClient{}, nil
	}, func(project config.Project) error {
		if project.ID == "bad" {
			return errors.New("bad entry")
		}
		return nil
	})

	_, err := New(config.Project{ID: "bad", Type: "custom"})
	assert.EqualError(t, err, "bad entry")
	assert.False(t, built, "factory ran for an entry its validate rejected")

	_, err = New(config.Project{ID: "good", Type: "custom"})
	assert.NoError(t, err)
	assert.True(t, built)
}
