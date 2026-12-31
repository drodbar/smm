package model

import (
	"context"
	"errors"
	"strings"
	"testing"

	"smm/internal/client"
	"smm/internal/config"
	"smm/internal/page"
	"smm/internal/provider"
	"smm/internal/view"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingClient struct {
	client.FakeClient
	secretName string
	listErr    error
	lists      int
	closes     int
}

func (r *recordingClient) Secrets(ctx context.Context) ([]client.SecretInfo, error) {
	r.lists++
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.listErr != nil {
		return nil, r.listErr
	}
	return []client.SecretInfo{{Name: r.secretName, FullPath: client.SecretRef(r.secretName)}}, nil
}

func (r *recordingClient) Close() error {
	r.closes++
	return nil
}

// useRecordingProviders configures projects "one" and "two" (listing
// "one-secret" and "two-secret"), "denied" (connects, cannot list) and
// "broken" (cannot connect), and returns the clients built so far by project.
func useRecordingProviders(t *testing.T) map[string]*recordingClient {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.SetConfigType("yaml")
	require.NoError(t, viper.ReadConfig(strings.NewReader(`
projects:
  - {id: one, type: model-test-recording}
  - {id: two, type: model-test-recording}
  - {id: denied, type: model-test-recording}
  - {id: broken, type: model-test-broken}
`)))

	built := map[string]*recordingClient{}
	provider.Register("model-test-recording", func(project config.Project) (client.Client, error) {
		built[project.ID] = &recordingClient{secretName: project.ID + "-secret"}
		if project.ID == "denied" {
			built[project.ID].listErr = errors.New("denied")
		}
		return built[project.ID], nil
	})
	provider.Register("model-test-broken", func(project config.Project) (client.Client, error) {
		return nil, errors.New("boom")
	})
	return built
}

func openModel(projectId string) (*Model, tea.Cmd) {
	m := New(projectId)
	cmd := m.Init()
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	return m, cmd
}

func selectorAlert(t *testing.T, m *Model) string {
	selector, ok := m.page.(*page.Secrets).Modal.(*view.ProjectSelector)
	require.True(t, ok, "project selector is not open")
	return selector.View()
}

func TestInitLoadsSecretsOffTheUpdatePath(t *testing.T) {
	built := useRecordingProviders(t)

	m, load := openModel("one")

	require.NotNil(t, load)
	assert.Zero(t, built["one"].lists, "secrets were listed before the load command ran")
	assert.NotContains(t, m.page.View(), "one-secret")

	m.Update(load())

	assert.Equal(t, 1, built["one"].lists)
	assert.Contains(t, m.page.View(), "one-secret")
	assert.Nil(t, m.page.(*page.Secrets).Modal)
}

func TestLoadErrorOpensSelectorWithAlert(t *testing.T) {
	useRecordingProviders(t)
	m, load := openModel("denied")

	m.Update(load())

	assert.Contains(t, selectorAlert(t, m), "denied")
}

func TestSwitchClosesOldClientExactlyOnce(t *testing.T) {
	built := useRecordingProviders(t)
	m, _ := openModel("one")

	m.Update(view.ProjectSelectedMessage{ProjectId: "two"})

	assert.Equal(t, 1, built["one"].closes)
	assert.Zero(t, built["two"].closes)

	m.Close()
	m.Close()

	assert.Equal(t, 1, built["one"].closes)
	assert.Equal(t, 1, built["two"].closes)
}

func TestFailedSwitchKeepsOldClient(t *testing.T) {
	built := useRecordingProviders(t)
	m, load := openModel("one")
	m.Update(load())

	_, reload := m.Update(view.ProjectSelectedMessage{ProjectId: "broken"})

	assert.Zero(t, built["one"].closes)
	assert.Equal(t, "one", m.ProjectId)
	assert.Contains(t, selectorAlert(t, m), "boom")

	require.NotNil(t, reload)
	m.Update(reload())

	assert.Equal(t, 1, built["one"].lists, "the catalog kept the listing")
	assert.Contains(t, m.page.View(), "one-secret")
}

func TestLoadFinishingAfterASwitchIsCancelledAndDropped(t *testing.T) {
	useRecordingProviders(t)
	m, staleLoad := openModel("one")
	_, load := m.Update(view.ProjectSelectedMessage{ProjectId: "two"})

	stale := staleLoad()
	assert.ErrorIs(t, stale.(secretsLoadedMsg).err, context.Canceled)
	m.Update(stale)

	assert.NotContains(t, m.page.View(), "one-secret")

	m.Update(load())

	assert.Contains(t, m.page.View(), "two-secret")
	assert.NotContains(t, m.page.View(), "one-secret")
}

func delivered(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return []tea.Msg{msg}
	}
	var msgs []tea.Msg
	for _, batched := range batch {
		msgs = append(msgs, delivered(batched)...)
	}
	return msgs
}

func TestPageCallFinishingAfterASwitchIsCancelledAndDropped(t *testing.T) {
	built := useRecordingProviders(t)
	m, load := openModel("one")
	m.Update(load())
	_, staleRefresh := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	_, load = m.Update(view.ProjectSelectedMessage{ProjectId: "two"})
	m.Update(load())

	for _, msg := range delivered(staleRefresh) {
		m.Update(msg)
	}

	assert.Equal(t, 2, built["one"].lists, "the refresh did not reach the provider")
	assert.Contains(t, m.page.View(), "two-secret")
	assert.NotContains(t, m.page.View(), "one-secret")
	assert.NotContains(t, m.page.View(), "refreshing secrets")
}

func TestPageCallFinishingAfterAFailedSwitchIsDropped(t *testing.T) {
	built := useRecordingProviders(t)
	m, load := openModel("one")
	m.Update(load())
	_, staleRefresh := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	_, reload := m.Update(view.ProjectSelectedMessage{ProjectId: "broken"})
	m.Update(reload())
	shown := m.page.View()

	stale := delivered(staleRefresh)
	require.NotEmpty(t, stale)
	for _, msg := range stale {
		_, followUp := m.Update(msg)
		assert.Nil(t, followUp)
	}

	assert.Zero(t, built["one"].closes)
	assert.Contains(t, selectorAlert(t, m), "boom")
	assert.Equal(t, shown, m.page.View())
}
