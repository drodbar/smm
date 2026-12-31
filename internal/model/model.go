package model

import (
	"context"

	"smm/internal/catalog"
	"smm/internal/client"
	"smm/internal/config"
	"smm/internal/page"
	"smm/internal/provider"
	"smm/internal/view"

	tea "charm.land/bubbletea/v2"
	"github.com/rs/zerolog/log"
)

type Page interface {
	Init()
	View() string
	Resize(int, int)
	Update(cmd tea.Msg) tea.Cmd
}

type Model struct {
	err       error
	catalog   view.Catalog
	width     int
	height    int
	page      Page
	ProjectId string

	// projectCtx scopes the current project's background work; it is
	// cancelled when the project is switched or closed.
	projectCtx    context.Context
	cancelProject context.CancelFunc
	// loads counts started secret loads, so a result that arrives after a
	// project switch is recognised as stale.
	loads int
}

type secretsLoadedMsg struct {
	load    int
	secrets []client.SecretInfo
	err     error
}

func New(projectId string) *Model {
	return &Model{ProjectId: projectId}
}

func (m *Model) Init() tea.Cmd {
	cmd := m.openProject(m.ProjectId)
	if m.ProjectId == "" {
		m.page.Update(tea.KeyPressMsg{Text: "p"})
	}
	return cmd
}

func (m *Model) openProject(projectId string) tea.Cmd {
	err := m.setProjectId(projectId)
	m.initialize()

	if err != nil {
		m.page.Update(view.ShowProjectSelectMsg{TextAlert: err.Error()})
	}
	return m.loadSecrets()
}

func (m *Model) loadSecrets() tea.Cmd {
	if m.catalog == nil {
		return nil
	}
	m.loads++
	source, ctx, load := m.catalog, m.projectCtx, m.loads
	m.page.Update(view.ShowToast{Text: "Loading secrets"})
	return func() tea.Msg {
		secrets, err := source.Secrets(ctx)
		return secretsLoadedMsg{load: load, secrets: secrets, err: err}
	}
}

// Close cancels the current project's background work and releases its
// client; call it once the program has quit.
func (m *Model) Close() {
	if m.catalog == nil {
		return
	}
	m.cancelProject()
	if err := m.catalog.Close(); err != nil {
		log.Error().Err(err).Msg("failed to close secrets client")
	}
	m.catalog = nil
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd

	switch msg := msg.(type) {
	case view.ProjectSelectedMessage:
		return m, m.openProject(msg.ProjectId)
	case secretsLoadedMsg:
		if msg.load != m.loads {
			return m, nil
		}
		if msg.err != nil {
			return m, m.page.Update(view.ShowProjectSelectMsg{TextAlert: msg.err.Error()})
		}
		return m, m.page.Update(page.SecretsLoadedMsg{Secrets: msg.secrets})
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.resize()
		return m, nil
	case view.ResizeMessage:
		m.resize()
	}

	if m.page != nil {
		cmd = m.page.Update(msg)
		return m, cmd
	}

	return m, nil
}

func (m *Model) initialize() {
	var selected page.CurrentSecret

	m.page = page.NewSecrets(m.catalog, selected.Index())
	m.page.Resize(m.width, m.height)
}

func (m *Model) resize() {
	if m.page != nil && m.width > 0 && m.height > 0 {
		m.page.Resize(m.width, m.height)
	}
}

func (m *Model) View() tea.View {
	if m.page == nil {
		return tea.NewView("Error: Application not properly initialized. Please restart.")
	}

	v := tea.NewView(m.page.View())
	v.AltScreen = true
	return v
}

func (m *Model) setProjectId(projectId string) error {
	if projectId == "" {
		m.ProjectId = projectId
		return nil
	}

	project, err := config.GetProject(projectId)
	if err != nil {
		return err
	}
	newClient, err := provider.New(project)
	if err != nil {
		return err
	}
	m.Close()
	m.catalog = catalog.New(newClient)
	m.projectCtx, m.cancelProject = context.WithCancel(context.Background())
	m.ProjectId = projectId

	return nil
}
