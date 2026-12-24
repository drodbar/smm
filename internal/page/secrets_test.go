package page

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"smm/internal/catalog"
	"smm/internal/client"
	"smm/internal/view"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gcpLikeClient pins the version count, which FakeClient derives from the
// secret name and may leave at one (nothing to expand).
type gcpLikeClient struct {
	client.FakeClient
}

func (gcpLikeClient) GetSecretVersions(context.Context, client.SecretRef) ([]client.Version, error) {
	return []client.Version{{ID: "2", Current: true}, {ID: "1"}}, nil
}

// awsLikeClient has the gaps AWS Secrets Manager has: no single-version
// destroy, and secret deletion scheduled behind a recovery window.
type awsLikeClient struct {
	gcpLikeClient
}

func (awsLikeClient) Capabilities() client.Capabilities {
	return client.Capabilities{DeleteRecoveryDays: 30}
}

func (awsLikeClient) DestroySecretVersion(context.Context, client.SecretRef, client.VersionID) error {
	return fmt.Errorf("destroy version: %w", errors.ErrUnsupported)
}

// emptySecretClient reads secrets the way the YAML file provider reads a
// freshly created one: no error, no bytes.
type emptySecretClient struct {
	client.FakeClient
}

func (emptySecretClient) GetSecret(context.Context, client.SecretRef) ([]byte, error) {
	return []byte{}, nil
}

var ctrlD = tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}

func TestAnEmptySecretIsShownAsHavingNoContent(t *testing.T) {
	s := loadedSecrets(emptySecretClient{})

	loaded, ok := s.showSecret()().(SecretLoadedMsg)
	require.True(t, ok)
	assert.Equal(t, secretWithoutContent, loaded.Text)
	assert.Empty(t, loaded.RawText)
}

func loadedSecrets(c client.Client) *Secrets {
	s := NewSecrets(catalog.New(c), 0)
	s.Init()
	return s
}

func secretsOnVersionRow(t *testing.T, c client.Client) *Secrets {
	t.Helper()
	s := loadedSecrets(c)
	s.Update(tea.KeyPressMsg{Code: 'v', Text: "v"})
	s.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	require.Equal(t, "version", s.components.list.SelectedItem().Type())
	return s
}

func TestVersionDeleteIsNotOfferedWhenProviderCannotDestroyVersions(t *testing.T) {
	s := secretsOnVersionRow(t, awsLikeClient{})

	assert.NotContains(t, s.components.help.View(), "Delete")

	s.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	require.NotNil(t, s.Modal)
	assert.NotContains(t, s.Modal.View(), "Delete")
	s.Modal = nil

	s.Update(ctrlD)
	assert.Nil(t, s.Modal)
	assert.Contains(t, s.components.toast.View(), versionDeleteUnsupported)

	s.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	assert.Contains(t, s.components.help.View(), "Delete")
}

func TestVersionDeleteIsOfferedWhenProviderCanDestroyVersions(t *testing.T) {
	s := secretsOnVersionRow(t, gcpLikeClient{})

	assert.Contains(t, s.components.help.View(), "Delete")

	s.Update(ctrlD)
	require.NotNil(t, s.Modal)
	assert.Contains(t, s.Modal.View(), "Delete Version")
}

func TestUnsupportedVersionDestroyIsReportedIfCalledAnyway(t *testing.T) {
	s := loadedSecrets(awsLikeClient{})

	s.Update(view.ConfirmationResultMessage{Result: true, Msg: view.DeleteConfirmMsg{Type: view.DeleteVersion, Version: "1"}})

	assert.Contains(t, s.components.toast.View(), versionDeleteUnsupported)
}

func TestSecretDeleteReflectsTheProviderRecoveryWindow(t *testing.T) {
	cases := map[string]struct {
		client    client.Client
		wantTitle string
		wantToast string
	}{
		"immediate": {gcpLikeClient{}, "Delete Secret?", "Secret deleted"},
		"scheduled": {awsLikeClient{}, "recoverable until then", "Secret scheduled for deletion"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := loadedSecrets(tc.client)

			s.Update(ctrlD)
			require.NotNil(t, s.Modal)
			assert.Contains(t, s.Modal.View(), tc.wantTitle)

			s.Update(view.ConfirmationResultMessage{Result: true, Msg: view.DeleteConfirmMsg{Type: view.DeleteSecret}})
			assert.Contains(t, s.components.toast.View(), tc.wantToast)
		})
	}
}
