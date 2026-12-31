package page

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"smm/internal/catalog"
	"smm/internal/client"
	"smm/internal/editor"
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

var (
	ctrlD  = tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}
	keyV   = tea.KeyPressMsg{Code: 'v', Text: "v"}
	keyEsc = tea.KeyPressMsg{Code: tea.KeyEscape}
	keyC   = tea.KeyPressMsg{Code: 'c', Text: "c"}
	keyN   = tea.KeyPressMsg{Code: 'n', Text: "n"}
)

// recordingClient lists the secrets "alpha" and "beta", reads every secret as
// its name followed by value, and records the calls that reach it.
type recordingClient struct {
	client.FakeClient
	value string
	// A search reads secrets concurrently.
	mu    sync.Mutex
	calls []string
	ctx   context.Context
}

func (r *recordingClient) record(ctx context.Context, call string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call)
	r.ctx = ctx
}

func (r *recordingClient) Secrets(ctx context.Context) ([]client.SecretInfo, error) {
	r.record(ctx, "Secrets")
	return []client.SecretInfo{{Name: "alpha", FullPath: "alpha"}, {Name: "beta", FullPath: "beta"}}, nil
}

func (r *recordingClient) GetSecret(ctx context.Context, ref client.SecretRef) ([]byte, error) {
	r.record(ctx, "GetSecret")
	return []byte(string(ref) + r.value), nil
}

func (r *recordingClient) GetSecretVersion(ctx context.Context, ref client.SecretRef, id client.VersionID) ([]byte, error) {
	r.record(ctx, "GetSecretVersion")
	return r.FakeClient.GetSecretVersion(ctx, ref, id)
}

func (r *recordingClient) GetSecretVersions(ctx context.Context, _ client.SecretRef) ([]client.Version, error) {
	r.record(ctx, "GetSecretVersions")
	return []client.Version{{ID: "2", Current: true}, {ID: "1"}}, nil
}

func (r *recordingClient) CreateSecret(ctx context.Context, name string) (client.SecretInfo, error) {
	r.record(ctx, "CreateSecret")
	return client.SecretInfo{Name: name, FullPath: client.SecretRef(name)}, ctx.Err()
}

func (r *recordingClient) DeleteSecret(ctx context.Context, _ client.SecretRef) error {
	r.record(ctx, "DeleteSecret")
	return nil
}

func (r *recordingClient) AddSecretVersion(ctx context.Context, _ client.SecretRef, _ []byte) error {
	r.record(ctx, "AddSecretVersion")
	return nil
}

func TestProviderIsOnlyCalledFromTheReturnedCommand(t *testing.T) {
	restoreFirstVersion := view.ConfirmationResultMessage{Result: true, Msg: RestoreSecretMsg{FullPath: "alpha", Version: "1"}}
	cases := map[string]struct {
		msg          tea.Msg
		wantProgress string
		wantCalls    []string
		wantToast    string
	}{
		"copy":     {keyC, "Copying secret", []string{"GetSecret"}, "Secret copied to clipboard"},
		"versions": {keyV, "Loading versions", []string{"GetSecretVersions"}, "Secret has 1 versions"},
		"refresh":  {keyEsc, "Refreshing secrets", []string{"Secrets"}, "Secrets refreshed"},
		"create":   {view.CreateSecretsMessage{Names: []string{"gamma"}}, "Creating secrets", []string{"CreateSecret"}, "Secret created: gamma"},
		"delete":   {view.ConfirmationResultMessage{Result: true, Msg: view.DeleteConfirmMsg{Type: view.DeleteSecret, FullPath: "alpha"}}, "Deleting", []string{"DeleteSecret"}, "Secret deleted"},
		"restore":  {restoreFirstVersion, "Restoring version", []string{"GetSecretVersion", "AddSecretVersion"}, "Secret restored"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			provider := &recordingClient{}
			s := loadedSecrets(provider)
			provider.calls = nil

			cmd := s.Update(tc.msg)

			assert.Empty(t, provider.calls, "the provider was called inside Update")
			assert.Contains(t, s.components.toast.View(), tc.wantProgress)

			for _, result := range results(cmd) {
				s.Update(result)
			}

			assert.Subset(t, provider.calls, tc.wantCalls)
			assert.NotContains(t, s.components.toast.View(), tc.wantProgress)
			assert.Contains(t, s.components.toast.View(), tc.wantToast)
		})
	}
}

func TestAnEmptySecretIsShownAsHavingNoContent(t *testing.T) {
	s := loadedSecrets(emptySecretClient{})

	loaded, ok := s.showSecret()().(SecretLoadedMsg)
	require.True(t, ok)
	assert.Equal(t, secretWithoutContent, loaded.Text)
	assert.Empty(t, loaded.RawText)
}

func loadedSecrets(c client.Client) *Secrets {
	return loadedSecretsIn(context.Background(), c)
}

func loadedSecretsIn(ctx context.Context, c client.Client) *Secrets {
	source := catalog.New(c)
	s := NewSecrets(ctx, source, 0)
	secrets, _ := source.Secrets(context.Background())
	settle(s, SecretsLoadedMsg{Secrets: secrets})
	return s
}

// results runs cmd the way the program would, and returns what the page's
// provider calls reported.
func results(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		var reported []tea.Msg
		for _, batched := range msg {
			reported = append(reported, results(batched)...)
		}
		return reported
	case providerResult:
		return []tea.Msg{msg}
	}
	return nil
}

// settle sends msg and then every result of the calls it started.
func settle(s *Secrets, msg tea.Msg) {
	for _, result := range results(s.Update(msg)) {
		settle(s, result)
	}
}

func secretsOnVersionRow(t *testing.T, c client.Client) *Secrets {
	t.Helper()
	s := loadedSecrets(c)
	settle(s, keyV)
	settle(s, tea.KeyPressMsg{Code: tea.KeyDown})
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

	settle(s, view.ConfirmationResultMessage{Result: true, Msg: view.DeleteConfirmMsg{Type: view.DeleteVersion, Version: "1"}})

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

			settle(s, view.ConfirmationResultMessage{Result: true, Msg: view.DeleteConfirmMsg{Type: view.DeleteSecret}})
			assert.Contains(t, s.components.toast.View(), tc.wantToast)
		})
	}
}

func TestSearchListsTheMatchesOnceTheProviderAnswers(t *testing.T) {
	provider := &recordingClient{}
	s := loadedSecrets(provider)
	provider.calls = nil

	cmd := s.Update(view.SearchMessage{Query: "beta"})

	assert.Empty(t, provider.calls, "the provider was called inside Update")
	assert.Contains(t, s.components.toast.View(), "Searching secrets")
	assert.Equal(t, "alpha", s.components.list.SelectedItem().Title())

	for _, result := range results(cmd) {
		settle(s, result)
	}

	assert.Equal(t, "beta", s.components.list.SelectedItem().Title())
	assert.Equal(t, "beta", s.components.list.SearchQuery)
	assert.NotContains(t, s.components.toast.View(), "Searching secrets")
}

func TestCreatedSecretIsListedOnceTheProviderAnswers(t *testing.T) {
	s := loadedSecrets(&recordingClient{})

	settle(s, view.CreateSecretsMessage{Names: []string{"gamma"}})

	s.components.list.SelectByName("gamma")
	assert.Equal(t, "gamma", s.components.list.SelectedItem().Title())
}

func TestSecretInfoOpensOnceTheProviderAnswers(t *testing.T) {
	s := loadedSecrets(&recordingClient{})

	cmd := s.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
	assert.Nil(t, s.Modal)

	for _, result := range results(cmd) {
		s.Update(result)
	}

	assert.IsType(t, &view.SecretInfoModal{}, s.Modal)
}

func TestCallsEndWithThePageContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	provider := &recordingClient{}
	s := loadedSecretsIn(ctx, provider)
	cancel()

	settle(s, view.CreateSecretsMessage{Names: []string{"gamma"}})

	assert.ErrorIs(t, provider.ctx.Err(), context.Canceled)
	assert.Contains(t, s.components.toast.View(), "Error creating secret")
}

func TestResultOfAnotherPageIsDropped(t *testing.T) {
	previous := loadedSecrets(&recordingClient{})
	current := loadedSecrets(emptySecretClient{})
	shown := current.View()

	late := results(previous.Update(view.CreateSecretsMessage{Names: []string{"gamma"}}))
	late = append(late, results(previous.Update(keyV))...)
	late = append(late, results(previous.Update(view.SearchMessage{Query: "beta"}))...)
	require.GreaterOrEqual(t, len(late), 4)
	for _, result := range late {
		assert.Nil(t, current.Update(result))
	}

	assert.Equal(t, shown, current.View())
}

func TestLateReadDoesNotReplaceTheSelectedSecret(t *testing.T) {
	s := loadedSecrets(&recordingClient{})
	late := s.showSecret()()

	settle(s, tea.KeyPressMsg{Code: tea.KeyDown})
	require.Contains(t, s.components.detail.View(), "beta")
	s.Update(late)

	assert.Contains(t, s.components.detail.View(), "beta")
	assert.NotContains(t, s.components.detail.View(), "alpha")
}

func TestReadStartedBeforeAWriteDoesNotReplaceItsResult(t *testing.T) {
	provider := &recordingClient{value: "-old"}
	s := loadedSecrets(provider)
	settle(s, tea.KeyPressMsg{Code: tea.KeyDown})
	settle(s, tea.KeyPressMsg{Code: tea.KeyUp})
	require.Contains(t, s.components.detail.View(), "alpha-old")
	edited := view.ConfirmationResultMessage{Result: true, Msg: editor.EditFinishedMsg{CurrentSecret: s.components.list.SelectedItem(), SecretData: []byte("alpha-new")}}

	readBeforeTheWrite := s.showSecret()()
	save := s.Update(edited)
	provider.value = "-new"
	for _, result := range results(save) {
		settle(s, result)
	}
	s.Update(readBeforeTheWrite)

	assert.Contains(t, s.components.detail.View(), "alpha-new")
}

func TestLateVersionsOfAnotherSecretKeepTheExpandedOne(t *testing.T) {
	s := loadedSecrets(gcpLikeClient{})
	versionsOfFirst := s.Update(keyV)
	settle(s, tea.KeyPressMsg{Code: tea.KeyDown})
	second := s.components.list.SelectedItem().Title()
	versionsOfSecond := s.Update(keyV)

	for _, result := range append(results(versionsOfSecond), results(versionsOfFirst)...) {
		settle(s, result)
	}

	require.Equal(t, second, s.components.list.SelectedItem().Title())
	settle(s, tea.KeyPressMsg{Code: tea.KeyDown})
	assert.Equal(t, "version", s.components.list.SelectedItem().Type())
}

func TestProgressStaysWhileAnotherCallIsInFlight(t *testing.T) {
	s := loadedSecrets(&recordingClient{})
	search := s.Update(view.SearchMessage{Query: "beta"})
	create := s.Update(view.CreateSecretsMessage{Names: []string{"gamma"}})
	require.Contains(t, s.components.toast.View(), "Creating secrets")

	for _, result := range results(search) {
		s.Update(result)
	}
	assert.Contains(t, s.components.toast.View(), "Creating secrets")

	for _, result := range results(create) {
		s.Update(result)
	}
	assert.NotContains(t, s.components.toast.View(), "Creating secrets")
	assert.Contains(t, s.components.toast.View(), "Secret created: gamma")
}

func TestDetailReadDoesNotEndTheProgressOfACall(t *testing.T) {
	s := loadedSecrets(&recordingClient{})
	s.Update(view.CreateSecretsMessage{Names: []string{"gamma"}})

	s.Update(s.showSecret()())

	assert.Contains(t, s.components.toast.View(), "Creating secrets")
}

func TestCopyDoesNotReadTheDetailAgain(t *testing.T) {
	// Keeps the clipboard command from spawning xclip.
	t.Setenv("DISPLAY", "")
	provider := &recordingClient{}
	s := loadedSecrets(provider)
	provider.calls = nil

	for _, result := range results(s.Update(keyC)) {
		results(s.Update(result))
	}

	assert.Equal(t, []string{"GetSecret"}, provider.calls)
}

func TestEditorIsNotLaunchedBehindAModalOpenedMeanwhile(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("DISPLAY", "")
	cases := map[string]struct {
		key        tea.KeyPressMsg
		openModal  bool
		wantLaunch bool
	}{
		"editor without modal": {keyN, false, true},
		"editor behind modal":  {keyN, true, false},
		"copy behind modal":    {keyC, true, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := loadedSecrets(&recordingClient{})
			finished := results(s.Update(tc.key))
			require.Len(t, finished, 1)
			if tc.openModal {
				s.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
				require.NotNil(t, s.Modal)
			}

			then := s.Update(finished[0])

			assert.Equal(t, tc.wantLaunch, then != nil)
			assert.NotContains(t, s.components.toast.View(), "Opening secret")
		})
	}
}
