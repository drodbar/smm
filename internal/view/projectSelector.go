package view

import (
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	lipgloss "charm.land/lipgloss/v2"
	"smm/internal/config"
	"smm/internal/provider"
)

type ProjectSelectedMessage struct {
	ProjectId string
}

type ShowProjectSelectMsg struct {
	TextAlert string
}

type ProjectSelector struct {
	teaView    textinput.Model
	alertText  string
	alertStyle lipgloss.Style
	hintStyle  lipgloss.Style
}

func NewProjectSelectorModal() *ProjectSelector {
	projectId := textinput.New()
	projectId.Prompt = "Project ID: "
	projectId.ShowSuggestions = true
	projectId.SetSuggestions(config.GetProjectIDs())
	projectId.Placeholder = ""
	projectId.Focus()
	projectId.CharLimit = 512
	projectId.SetWidth(32)

	alertStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("#FF6B6B")).
		Bold(true)

	hintStyle := lipgloss.NewStyle().Faint(true)

	return &ProjectSelector{teaView: projectId, alertStyle: alertStyle, hintStyle: hintStyle}
}

func (p *ProjectSelector) Init() tea.Cmd {
	return nil
}

func (p *ProjectSelector) Value() string {
	return p.teaView.Value()
}

func (p *ProjectSelector) Update(msg tea.Msg) (Modal, tea.Cmd) {
	var cmd tea.Cmd
	var cmds []tea.Cmd
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "enter":
			projectId, _, err := provider.Resolve(p.teaView.Value())
			if err != nil {
				p.SetAlert(err.Error())
				return p, nil
			}

			config.SetSelectedProject(projectId)
			config.AddProjectID(projectId)
			_ = config.Save()

			cmd = func() tea.Msg {
				return ProjectSelectedMessage{projectId}
			}
			cmds = append(cmds, cmd)
		}

	}
	p.teaView, cmd = p.teaView.Update(msg)
	cmds = append(cmds, cmd)
	return p, tea.Batch(cmds...)
}

func (p *ProjectSelector) SetAlert(text string) {
	p.alertText = text
}

func (p *ProjectSelector) ClearAlert() {
	p.alertText = ""
}

func (p *ProjectSelector) View() string {
	view := lipgloss.JoinVertical(lipgloss.Left, p.teaView.View(), p.hintStyle.Render(provider.SpecUsage))

	if p.alertText != "" {
		alertView := p.alertStyle.
			Width(32).
			Align(lipgloss.Center).
			Render(p.alertText)
		view = lipgloss.JoinVertical(lipgloss.Left, view, alertView)
	}

	return lipgloss.NewStyle().Width(34).Render(view)
}
