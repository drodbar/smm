package page

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"smm/internal/braceexpand"
	"smm/internal/client"
	"smm/internal/config"
	"smm/internal/editor"
	"smm/internal/ui"
	"smm/internal/view"

	tea "charm.land/bubbletea/v2"
	lipgloss "charm.land/lipgloss/v2"
	"github.com/rs/zerolog/log"
)

type Secrets struct {
	ctx        context.Context
	gcp        view.Catalog
	revision   int
	inFlight   int
	components secretsComponents
	Modal      view.Modal
	ListWidth  int
}

type CurrentSecret struct {
	name  string
	title string
	index int
}

type secretsComponents struct {
	list   *view.SecretsList
	detail *view.SecretView
	help   *view.Help
	toast  *view.Toast
}

type RestoreSecretMsg struct {
	FullPath client.SecretRef
	Title    string
	Version  client.VersionID
}

func (S CurrentSecret) Name() string {
	return S.name
}

func (S CurrentSecret) Title() string {
	return S.title
}

func (S CurrentSecret) Index() int {
	return S.index
}

func (s *Secrets) View() string {
	borderedList := ui.StyleBorder(s.components.list.IsFocused).
		Width(s.components.list.Width() + 2).
		Render(s.components.list.View())
	borderedDetail := ui.StyleBorder(s.components.detail.IsFocused).
		Render(s.components.detail.View())

	borderedHelp := ui.StyleLowBorder().
		Width(s.components.list.Width() + s.components.detail.Width() + 4).
		Render(s.components.help.View())

	var x int
	if s.components.list.IsFiltering() {
		x = ((s.ListWidth - len(s.components.list.FilterValue())) / 2) - 1
		listTitle := ui.StyleBorderTitle().Render(s.components.list.FilterValue())
		borderedList = ui.PlaceOverlay(x, 0, "\""+listTitle+"█\"", borderedList, false)
	} else if s.components.list.IsFiltered() {
		x = (s.ListWidth - len(s.components.list.FilterValue())) / 2
		listTitle := ui.StyleBorderTitle().Render(s.components.list.FilterValue())
		borderedList = ui.PlaceOverlay(x, 0, listTitle, borderedList, false)
	}

	if s.components.detail.IsFiltering {
		x = (s.components.detail.Width() - len(s.components.detail.FilterValue)) / 2
		detailTitle := ui.StyleBorderTitle().Render(s.components.detail.FilterValue)
		borderedDetail = ui.PlaceOverlay(x, 0, detailTitle, borderedDetail, false)
	} else {
		title := s.components.list.SelectedItem().Title()
		if s.components.detail.IsVisualMode() {
			title = "[VISUAL] " + title
		}
		x = (s.components.detail.Width() - len(title)) / 2
		detailTitle := ui.StyleBorderTitle().Render(title)
		borderedDetail = ui.PlaceOverlay(x, 0, detailTitle, borderedDetail, false)
	}

	render := lipgloss.JoinVertical(
		lipgloss.Top,
		lipgloss.JoinHorizontal(lipgloss.Top, borderedList, borderedDetail),
		lipgloss.JoinHorizontal(lipgloss.Bottom, borderedHelp),
		lipgloss.JoinHorizontal(lipgloss.Bottom, s.components.toast.View()),
	)

	if s.Modal != nil {
		render = ui.ModalOverlay(s.Modal.View(), render)
	}

	return render
}

func (s *Secrets) Resize(width int, height int) {

	if s.components.list.IsFiltering() {
		s.components.list.SetHeight(height - 12)
	} else {
		s.components.list.SetHeight(height - 6)
	}

	s.components.list.SetWidth(s.ListWidth)
	s.components.detail.SetWidth(width - 5 - s.components.list.Width())
	s.components.detail.SetHeight(height - 6)
	s.components.help.SetWidth(s.components.list.Width() + s.components.detail.Width() + 4)
	s.components.toast.SetWith(width)
}

const versionDeleteUnsupported = "This provider cannot delete a single version"

func (s *Secrets) canDelete(item view.Secret) bool {
	return item.Type() != "version" || s.gcp.Capabilities().DestroyVersion
}

// sentBy marks a result with the page whose call produced it. The model builds
// a new page on every project switch while the previous project's calls may
// still be finishing, so a page drops results it did not ask for.
type sentBy struct {
	page *Secrets
}

func (o sentBy) sender() *Secrets {
	return o.page
}

type providerResult interface {
	sender() *Secrets
}

// announcedResult ends a call whose progress is on screen. Detail reads report
// unwrapped: they announce nothing, so they must not end someone else's progress.
type announcedResult struct {
	providerResult
}

type SecretsLoadedMsg struct {
	Secrets []client.SecretInfo
}

type SecretLoadedMsg struct {
	sentBy
	Secret  view.Secret
	Text    string
	RawText string
	// The page's revision when the read started; a write since then may have
	// made the value stale.
	revision int
}

// OperationFinishedMsg ends a provider call that leaves the listing as it was.
type OperationFinishedMsg struct {
	sentBy
	Toast string
	Then  tea.Cmd
	// wrote says the call may have changed the selected secret's value.
	wrote bool
	// opensEditor says Then launches the editor rather than a background command.
	opensEditor bool
}

// SecretsChangedMsg ends a provider call after which the listing is rebuilt.
type SecretsChangedMsg struct {
	sentBy
	Toast   string
	Secrets []client.SecretInfo
}

type SearchFinishedMsg struct {
	sentBy
	Query      string
	Matches    []client.SecretInfo
	Unreadable int
	Err        error
}

// VersionsLoadedMsg carries the non-current versions of Secret, newest first.
type VersionsLoadedMsg struct {
	sentBy
	Secret   view.Secret
	Versions []client.Version
	Err      error
}

type SecretInfoLoadedMsg struct {
	sentBy
	Secret view.Secret
	Info   client.SecretInfo
	Err    error
}

func resize() tea.Msg {
	return view.ResizeMessage{}
}

func (s *Secrets) Update(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	var cmds []tea.Cmd

	if result, ok := msg.(providerResult); ok {
		if result.sender() != s {
			return nil
		}
		if announced, ok := result.(announcedResult); ok {
			msg = announced.providerResult
			s.inFlight--
			if s.inFlight == 0 {
				s.components.toast.ClearProgress()
			}
		}
	}

	// Deferred so every return path leaves the help matching the selection.
	defer func() {
		s.components.help.SetDeleteEnabled(s.canDelete(s.components.list.SelectedItem()))
	}()

	switch msg := msg.(type) {
	case view.ShowToast:
		s.components.toast.SetText(msg.Text)
		return nil
	case view.ShowProjectSelectMsg:
		modal := view.NewProjectSelectorModal()
		modal.SetAlert(msg.TextAlert)
		s.Modal = modal
		s.Modal.Init()
	case SecretsLoadedMsg:
		s.components.list.SetSecrets(msg.Secrets)
	case OperationFinishedMsg:
		if msg.Toast != "" {
			s.components.toast.SetText(msg.Toast)
		}
		// The editor's result is only handled with no modal open, so the edit
		// would be lost behind one opened while the secret was loading.
		if msg.opensEditor && s.Modal != nil {
			return nil
		}
		if !msg.wrote {
			return msg.Then
		}
		s.revision++
		return tea.Batch(msg.Then, s.refreshDetail())
	case SecretsChangedMsg:
		s.revision++
		s.build(msg.Secrets)
		s.components.toast.SetText(msg.Toast)
		return tea.Batch(resize, s.refreshDetail())
	case SearchFinishedMsg:
		if msg.Err != nil {
			log.Error().Err(msg.Err).Msg("failed to search secrets")
			return nil
		}
		s.components.list.ShowSearchResults(msg.Query, msg.Matches)
		if msg.Unreadable > 0 {
			s.components.toast.SetText(fmt.Sprintf("Search skipped %d unreadable secrets", msg.Unreadable))
		}
		return s.refreshDetail()
	case VersionsLoadedMsg:
		if msg.Err != nil {
			log.Error().Err(msg.Err).Msg("Error getting secret versions")
			s.components.toast.SetText("Error getting secret versions")
			return nil
		}
		selected := s.components.list.SelectedItem()
		if !sameSecret(selected, msg.Secret) {
			return nil
		}
		// A second request for the same secret may already have listed them.
		s.components.list.DelVersionItems()
		s.components.toast.SetText(fmt.Sprintf("Secret has %v versions", len(msg.Versions)))
		for i, version := range msg.Versions {
			secret := view.NewSecret(string(version.ID), selected.FullPath(), "version", version.ID, version.CreatedAt)
			secret.SetRelated(&selected)
			cmd = s.components.list.InsertItem(s.components.list.RealIndex()+1+i, secret)
		}
		s.components.list.Select(selected.Index())
		return cmd
	case SecretInfoLoadedMsg:
		if msg.Err != nil {
			log.Error().Err(msg.Err).Msg("Error getting secret info")
			s.components.toast.SetText("Error getting secret info")
			return nil
		}
		if s.Modal == nil {
			s.Modal = view.NewSecretInfoModal(msg.Info, msg.Secret)
			s.Modal.Init()
		}
		return nil
	case view.SearchMessage:
		s.Modal = nil
		s.components.detail.SetFilteredValue(msg.Query)
		query := msg.Query
		cmds = append(cmds, s.call("Searching secrets", func() providerResult { return s.search(query) }))
	case view.CreateSecretsMessage:
		s.Modal = nil
		names := msg.Names
		if len(names) == 0 {
			s.components.toast.SetText("Error creating secret")
			return nil
		}
		if len(names) > braceexpand.MaxBatchSize {
			s.components.toast.SetText("Too many secrets")
			return nil
		}
		cmds = append(cmds, s.call("Creating secrets", func() providerResult { return s.createSecrets(names) }))
	case view.ConfirmationResultMessage:
		switch confirmed := msg.Msg.(type) {
		case editor.EditFinishedMsg:
			s.Modal = nil
			log.Info().Msgf("Confirmation result in secrets: %v", msg.Result)
			if msg.Result {
				cmds = append(cmds, s.call("Saving new version", func() providerResult { return s.saveEdit(confirmed) }))
			}
		case RestoreSecretMsg:
			s.Modal = nil
			if msg.Result {
				cmds = append(cmds, s.call("Restoring version", func() providerResult { return s.restore(confirmed) }))
			} else {
				s.components.toast.SetText("Restore canceled")
			}
		case view.DeleteConfirmMsg:
			s.Modal = nil
			if msg.Result {
				cmds = append(cmds, s.call("Deleting", func() providerResult { return s.delete(confirmed) }))
			} else {
				s.components.toast.SetText("Canceled")
			}
		}
	}

	if s.Modal == nil {
		switch msg := msg.(type) {
		case tea.KeyPressMsg:
			if s.components.list.IsFiltering() == false && s.components.detail.IsFiltering == false {
				switch msg.String() {
				case "n":
					selected := s.components.list.SelectedItem()
					return s.call("Opening secret", func() providerResult { return s.openInEditor(selected) })
				case "r":
					if s.components.list.SelectedItem().Type() == "current" {
						s.components.toast.SetText("Cannot restore current version")
						return nil
					}
					s.components.toast.SetText(fmt.Sprintf("Restoring version"))
					msg := RestoreSecretMsg{
						FullPath: s.components.list.SelectedItem().Related().FullPath(),
						Title:    s.components.list.SelectedItem().Related().Title(),
						Version:  s.components.list.SelectedItem().Version(),
					}
					s.Modal = view.NewConfirm("Do you want to restore this secret version?", msg)
					cmds = append(cmds, s.Modal.Init())
				case "p":
					s.Modal = view.NewProjectSelectorModal()
					s.Modal.Init()
				case "ctrl+c":
					return tea.Quit
				case "v":
					if s.components.detail.IsFocused {
						if !config.ExpermientalEnabled() {
							return cmd
						}
						s.components.detail.EnterVisualMode()
					} else {
						selected := s.components.list.SelectedItem()
						if selected.Type() == "current" && !s.components.list.DelVersionItems() {
							return s.call("Loading versions", func() providerResult { return s.loadVersions(selected) })
						}
						s.components.list.Select(selected.Index())
						return cmd
					}
				case "ctrl+d":
					selected := s.components.list.SelectedItem()
					if !s.canDelete(selected) {
						s.components.toast.SetText(versionDeleteUnsupported)
						return nil
					}
					if selected.Type() == "current" {
						s.Modal = view.NewDeleteSecretConfirm(selected.Title(), selected.FullPath(), s.gcp.Capabilities().DeleteRecoveryDays)
					} else {
						s.Modal = view.NewDeleteVersionConfirm(
							selected.Title(),
							selected.Related().FullPath(),
							selected.Version(),
						)
					}
					cmds = append(cmds, s.Modal.Init())
				case "c":
					ref := s.components.list.SelectedItem().FullPath()
					return s.call("Copying secret", func() providerResult { return s.copySecret(ref) })
				case "?":
					s.Modal = view.NewHelpModal(*s.components.help)
					s.Modal.Init()
				case "esc":
					if s.components.detail.IsVisualMode() {
						s.components.detail.ExitVisualMode()
						return nil
					}
					if s.components.detail.HasCursor() {
						s.components.detail.ClearCursor()
						return nil
					}
					if s.gcp == nil {
						s.components.toast.SetText("Secrets refreshed")
					}
					cmds = append(cmds, s.call("Refreshing secrets", s.refresh))
				case "ctrl+f":
					s.Modal = view.NewSearchForm()
					s.Modal.Init()
				case "ctrl+n":
					s.Modal = view.NewSecretFormModal()
					s.Modal.Init()
				case "i":
					selected := s.components.list.SelectedItem()
					if selected.FullPath() != "" {
						cmds = append(cmds, s.call("Loading secret info", func() providerResult { return s.loadInfo(selected) }))
					} else {
						s.components.toast.SetText("No secret selected")
					}
				case "tab":
					s.components.list.ToggleFocus()
					s.components.detail.ToggleFocus()
					s.components.detail.SetFilteredValue(s.components.list.SearchQuery)
				case "shift+right":
					cmds = append(cmds, adjustListWidth(s, 1))
					return tea.Batch(cmds...)
				case "shift+left":
					cmds = append(cmds, adjustListWidth(s, -1))
					return tea.Batch(cmds...)
				}
			}
		case editor.EditFinishedMsg:
			if msg.Equal {
				s.components.toast.SetText("No changes detected")
			} else {
				log.Info().Msgf("Changes detected in secret %v", msg.CurrentSecret.Title())
				s.components.toast.SetText("Changes detected")

				s.Modal = view.NewConfirm("Do you want to create a new secret based on this?", msg)
				cmds = append(cmds, s.Modal.Init())

				s.components.detail.SetContent(string(msg.SecretData))
				_, cmd = s.components.detail.Update(msg)
				cmds = append(cmds, cmd)
				return tea.Batch(cmds...)
			}
			return nil
		case SecretLoadedMsg:
			// A read can finish after the selection moved on or the value was
			// rewritten; showing it would put old content under another title.
			if msg.revision == s.revision && sameSecret(msg.Secret, s.components.list.SelectedItem()) {
				s.components.detail.SetContent(msg.Text)
				s.components.detail.SetRawContent(msg.RawText)
			}
			return nil
		}
	} else {
		switch msg := msg.(type) {
		case tea.KeyPressMsg:
			switch msg.String() {
			case "esc":
				s.Modal = nil
				return nil
			}
		}

		modal, cmd := s.Modal.Update(msg)
		s.Modal = modal
		return cmd
	}

	_, cmd = s.components.list.Update(msg)
	cmds = append(cmds, cmd)

	_, cmd = s.components.detail.Update(msg)
	cmds = append(cmds, cmd)

	_, cmd = s.components.help.Update(msg)
	cmds = append(cmds, cmd)

	_, cmd = s.components.toast.Update(msg)
	cmds = append(cmds, cmd)

	cmds = append(cmds, s.refreshDetail())

	return tea.Batch(cmds...)
}

func adjustListWidth(s *Secrets, delta int) tea.Cmd {
	s.ListWidth += delta
	if s.ListWidth > 50 {
		s.ListWidth = 50
	} else if s.ListWidth < 6 {
		s.ListWidth = 6
	}
	return resize
}

func sameSecret(a, b view.Secret) bool {
	return a.FullPath() == b.FullPath() && a.Type() == b.Type() && a.Version() == b.Version()
}

// call starts a provider call off the update loop and tells the user it is
// under way until the last such call is back. What it runs must only read
// s.gcp and s.ctx, which never change: everything else on the page belongs to
// the update loop.
func (s *Secrets) call(progress string, run func() providerResult) tea.Cmd {
	if s.gcp == nil {
		return nil
	}
	s.inFlight++
	s.components.toast.SetProgress(progress)
	return func() tea.Msg {
		return announcedResult{run()}
	}
}

func (s *Secrets) finished(toast string) OperationFinishedMsg {
	return OperationFinishedMsg{sentBy: sentBy{s}, Toast: toast}
}

func (s *Secrets) changed(toast string) SecretsChangedMsg {
	secrets, err := s.gcp.Secrets(s.ctx)
	if err != nil {
		log.Error().Err(err).Msg("failed to fetch secrets")
	}
	return SecretsChangedMsg{sentBy: sentBy{s}, Toast: toast, Secrets: secrets}
}

func (s *Secrets) search(query string) providerResult {
	result := SearchFinishedMsg{sentBy: sentBy{s}, Query: query}
	if query == "" {
		result.Matches, result.Err = s.gcp.Secrets(s.ctx)
	} else {
		result.Matches, result.Unreadable, result.Err = s.gcp.Search(s.ctx, query)
	}
	return result
}

func (s *Secrets) createSecrets(names []string) providerResult {
	var failed int
	for _, name := range names {
		if _, err := s.gcp.CreateSecret(s.ctx, name); err != nil {
			failed++
			log.Error().Err(err).Str("secret", name).Msg("Error creating secret")
		}
	}
	switch {
	case len(names) == 1 && failed == 1:
		return s.finished("Error creating secret")
	case len(names) == 1:
		return s.changed("Secret created: " + names[0])
	case failed == 0:
		return s.changed(fmt.Sprintf("%d secrets created", len(names)))
	default:
		return s.changed(fmt.Sprintf("Created %d/%d secrets", len(names)-failed, len(names)))
	}
}

func (s *Secrets) saveEdit(edit editor.EditFinishedMsg) providerResult {
	ref := edit.CurrentSecret.FullPath()
	log.Info().Msgf("Creating new secret based on %v", ref)
	saved := s.finished("")
	if err := s.gcp.AddSecretVersion(s.ctx, ref, edit.SecretData); err != nil {
		log.Error().Msgf("Error creating new secret: %v", err)
		return saved
	}
	saved.wrote = true
	return saved
}

func (s *Secrets) restore(version RestoreSecretMsg) providerResult {
	log.Info().Msgf("Restoring secret %v version %v", version.Title, version.Version)
	secretData, err := s.gcp.GetSecretVersion(s.ctx, version.FullPath, version.Version)
	if err != nil {
		log.Error().Err(err).Msg("Error getting secret version for restore")
		return s.finished("Error getting secret version")
	}
	log.Info().Msg("Restoring secret")
	if err := s.gcp.AddSecretVersion(s.ctx, version.FullPath, secretData); err != nil {
		log.Error().Msgf("Error creating new secret: %v", err)
		return s.finished("Error restoring secret")
	}
	restored := s.finished("Secret restored")
	restored.wrote = true
	return restored
}

func (s *Secrets) delete(target view.DeleteConfirmMsg) providerResult {
	var toastText string
	switch target.Type {
	case view.DeleteSecret:
		err := s.gcp.DeleteSecret(s.ctx, target.FullPath)
		if err != nil {
			log.Error().Err(err).Msg("Error deleting secret")
			toastText = "Error deleting secret"
		} else if s.gcp.Capabilities().DeleteRecoveryDays > 0 {
			toastText = "Secret scheduled for deletion"
		} else {
			toastText = "Secret deleted"
		}
	case view.DeleteVersion:
		err := s.gcp.DestroySecretVersion(s.ctx, target.FullPath, target.Version)
		if errors.Is(err, errors.ErrUnsupported) {
			toastText = versionDeleteUnsupported
		} else if err != nil {
			log.Error().Err(err).Msg("Error deleting version")
			toastText = "Error deleting version"
		} else {
			toastText = "Version deleted"
		}
	}
	return s.changed(toastText)
}

func (s *Secrets) refresh() providerResult {
	if err := s.gcp.Refresh(s.ctx); err != nil {
		log.Error().Err(err).Msg("Error refreshing secrets")
		return s.changed("Error refreshing secrets")
	}
	return s.changed("Secrets refreshed")
}

func (s *Secrets) loadVersions(secret view.Secret) providerResult {
	versions, err := s.gcp.GetSecretVersions(s.ctx, secret.FullPath())
	versions = slices.DeleteFunc(versions, func(v client.Version) bool { return v.Current })
	slices.SortStableFunc(versions, func(a, b client.Version) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return VersionsLoadedMsg{sentBy: sentBy{s}, Secret: secret, Versions: versions, Err: err}
}

func (s *Secrets) loadInfo(secret view.Secret) providerResult {
	info, err := s.gcp.GetSecretInfo(s.ctx, secret.FullPath())
	return SecretInfoLoadedMsg{sentBy: sentBy{s}, Secret: secret, Info: info, Err: err}
}

func (s *Secrets) copySecret(ref client.SecretRef) providerResult {
	data, err := s.gcp.GetSecret(s.ctx, ref)
	if err != nil {
		log.Error().Err(err).Msg("Error getting secret for clipboard")
		return s.finished("Error getting secret")
	}
	copied := s.finished("Secret copied to clipboard")
	copied.Then = view.CopyToClipboard(string(data))
	return copied
}

func (s *Secrets) openInEditor(secret view.Secret) providerResult {
	data, err := s.readSecret(secret)
	if err != nil && secret.Type() == "version" {
		log.Error().Err(err).Msg("Error getting secret version")
		return s.finished("No content to edit")
	}
	if err != nil {
		log.Error().Err(err).Msg("Error getting secret, starting with empty content")
	}

	f, err := os.OpenFile(filepath.Join(os.TempDir(), secret.Hash()), os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return s.finished("Failed to create temporary file")
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return s.finished("Failed to write secret to temporary file")
	}

	opened := s.finished("")
	opened.Then = editor.OpenEditor(string(data), secret)
	opened.opensEditor = true
	return opened
}

const secretWithoutContent = "Secret has no content yet"

func (s *Secrets) refreshDetail() tea.Cmd {
	if s.components.list.IsFiltering() || s.components.detail.IsVisualMode() || s.components.detail.HasCursor() {
		return nil
	}
	return s.showSecret()
}

func (s *Secrets) showSecret() tea.Cmd {
	selected := s.components.list.SelectedItem()
	loaded := SecretLoadedMsg{sentBy: sentBy{s}, Secret: selected, revision: s.revision}

	if selected.FullPath() == "" || s.gcp == nil {
		return func() tea.Msg {
			return loaded
		}
	}

	return func() tea.Msg {
		secretData, err := s.readSecret(selected)
		if err != nil || len(secretData) == 0 {
			loaded.Text = secretWithoutContent
		} else {
			loaded.Text = ui.SyntaxHighlight(secretData)
			loaded.RawText = string(secretData)
		}
		return loaded
	}
}

func (s *Secrets) readSecret(item view.Secret) ([]byte, error) {
	if item.Type() == "version" {
		return s.gcp.GetSecretVersion(s.ctx, item.FullPath(), item.Version())
	}
	return s.gcp.GetSecret(s.ctx, item.FullPath())
}

// NewSecrets builds the page with an empty listing; the model sends it a
// SecretsLoadedMsg once the project's secrets are in. ctx scopes every
// provider call the page starts.
func NewSecrets(ctx context.Context, gcp view.Catalog, selected int) *Secrets {
	if ctx == nil {
		ctx = context.Background()
	}
	page := &Secrets{ctx: ctx, gcp: gcp, ListWidth: 31}
	page.build(nil)
	page.Select(selected)
	return page
}

func (s *Secrets) build(secrets []client.SecretInfo) {
	secretList := view.NewSecretsList(50, 50)
	secretList.SetSecrets(secrets)
	secretView := view.NewSecretView(50, 50)
	help := view.NewHelp()
	toast := view.NewToast()

	s.components = secretsComponents{
		list:   &secretList,
		detail: &secretView,
		help:   &help,
		toast:  &toast,
	}
}

func (s *Secrets) Select(index int) {
	s.components.list.Select(index)
}
