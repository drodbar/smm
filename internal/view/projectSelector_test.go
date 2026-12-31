package view

import (
	"os"
	"path/filepath"
	"testing"

	"smm/internal/config"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func useConfigFile(t *testing.T, yaml string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(yaml), 0o600))
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.SetConfigFile(file)
	require.NoError(t, viper.ReadInConfig())
	return file
}

func submitProject(t *testing.T, input string) (*ProjectSelector, []tea.Msg) {
	t.Helper()
	selector := NewProjectSelectorModal()
	selector.teaView.SetValue(input)

	_, cmd := selector.Update(tea.KeyPressMsg{Code: tea.KeyEnter})

	return selector, selectedMessages(cmd)
}

func selectedMessages(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		var selected []tea.Msg
		for _, inner := range msg {
			selected = append(selected, selectedMessages(inner)...)
		}
		return selected
	case ProjectSelectedMessage:
		return []tea.Msg{msg}
	}
	return nil
}

func TestSelectorAddsAnUnknownIdAsGcp(t *testing.T) {
	file := useConfigFile(t, "projects:\n  - id: demo\n    type: fake\n")

	_, messages := submitProject(t, "my-gcp-project")

	assert.Equal(t, []tea.Msg{ProjectSelectedMessage{ProjectId: "my-gcp-project"}}, messages)
	project, err := config.GetProject("my-gcp-project")
	require.NoError(t, err)
	assert.Equal(t, config.Project{ID: "my-gcp-project", Type: "gcp"}, project)
	assert.Equal(t, "my-gcp-project", config.GetSelectedProjectId())
	saved, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Contains(t, string(saved), "my-gcp-project")
}

func TestSelectorAddsAProjectOfAnotherProvider(t *testing.T) {
	file := useConfigFile(t, "projects:\n  - id: demo\n    type: fake\n")

	_, messages := submitProject(t, "notes yaml ~/secrets.yaml")

	assert.Equal(t, []tea.Msg{ProjectSelectedMessage{ProjectId: "notes"}}, messages)
	assert.Equal(t, "notes", config.GetSelectedProjectId())
	require.NoError(t, viper.ReadInConfig())
	project, err := config.GetProject("notes")
	require.NoError(t, err)
	assert.Equal(t, config.Project{ID: "notes", Type: "yaml", YAML: &config.YAMLSettings{Path: "~/secrets.yaml"}}, project)
	saved, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Contains(t, string(saved), "path: ~/secrets.yaml")
}

func TestSelectorRejectsAnInvalidSpecWithoutSaving(t *testing.T) {
	file := useConfigFile(t, "projects:\n  - id: demo\n    type: fake\nselected: demo\n")
	before, err := os.ReadFile(file)
	require.NoError(t, err)

	for input, alert := range map[string]string{
		"notes yaml":       "yaml needs a file path",
		"prod azure":       "unknown provider type",
		"demo aws us-east": "already exists",
	} {
		selector, messages := submitProject(t, input)

		assert.Empty(t, messages, input)
		assert.Contains(t, selector.alertText, alert, input)
	}

	assert.Equal(t, []string{"demo"}, config.GetProjectIDs())
	assert.Equal(t, "demo", config.GetSelectedProjectId())
	after, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after))
}

func TestSelectorShowsHowToAddAProject(t *testing.T) {
	useConfigFile(t, "projects: []\n")

	assert.Contains(t, NewProjectSelectorModal().View(), "[settings]")
}

func TestSelectorRejectsAnEmptyId(t *testing.T) {
	useConfigFile(t, "projects:\n  - {id: demo, type: fake}\n")

	selector, selected := submitProject(t, "   ")

	assert.Empty(t, selected)
	assert.Equal(t, "enter a project id", selector.alertText)
	assert.Equal(t, []string{"demo"}, config.GetProjectIDs())
}
