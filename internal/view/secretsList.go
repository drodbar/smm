package view

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	client "smm/internal/client"
	"smm/internal/ui"
	"sort"
	"time"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/paginator"
	tea "charm.land/bubbletea/v2"
	"github.com/rs/zerolog/log"
)

type Secret struct {
	title       string
	fullPath    client.SecretRef
	description string
	index       int
	secretType  string
	version     client.VersionID
	related     *Secret
	createdAt   time.Time
}

type ResizeMessage struct{}

func NewSecret(title string, fullPath client.SecretRef, secretType string, version client.VersionID, createdAt time.Time) Secret {
	return Secret{title: title, fullPath: fullPath, description: "test", secretType: secretType, version: version, createdAt: createdAt}
}

func (t Secret) FilterValue() string {
	if t.secretType == "version" {
		return t.related.title
	}
	return t.title
}

func (t Secret) Title() string {
	return t.title
}

func (t Secret) Description() string {
	return t.description
}

func (t Secret) FullPath() client.SecretRef {
	return t.fullPath
}

func (t Secret) Index() int {
	return t.index
}

func (t Secret) Type() string {
	return t.secretType
}

func (t Secret) Version() client.VersionID {
	return t.version
}

func (t Secret) Related() *Secret {
	return t.related
}

func (t Secret) CreatedAt() time.Time {
	return t.createdAt
}

func (t *Secret) SetRelated(secret *Secret) {
	t.related = secret
}

func (t Secret) Hash() string {
	hasher := sha256.New()
	hasher.Write([]byte(t.title))
	return hex.EncodeToString(hasher.Sum(nil)) + ".env"
}

func (t *Secret) SetIndex(index int) {
	t.index = index
}

// Catalog is the project's secrets as the views and pages use them;
// *catalog.Catalog implements it.
type Catalog interface {
	client.Client
	Refresh(ctx context.Context) error
	Search(ctx context.Context, query string) (matches []client.SecretInfo, unreadable int, err error)
}

type SecretsList struct {
	teaView     list.Model
	IsFocused   bool
	SearchQuery string
}

func NewSecretsList(width, height int, catalog Catalog) SecretsList {
	dl := NewListDelegate()
	dl.Styles.SelectedTitle = ui.StyleSelected()
	dl.Styles.NormalTitle = ui.StyleUnselected()

	myList := list.New([]list.Item{}, dl, width, height)
	myList.SetShowHelp(false)
	myList.SetShowTitle(false)
	myList.SetShowStatusBar(false)
	myList.SetShowFilter(false)
	myList.SetShowPagination(true)
	myList.Paginator.Type = paginator.Arabic
	myList.StopSpinner()
	myList.DisableQuitKeybindings()
	myList.Filter = list.UnsortedFilter

	secretsList := SecretsList{teaView: myList, IsFocused: true}

	if catalog != nil {
		secretInfos, err := catalog.Secrets(context.Background())
		if err != nil {
			log.Error().Err(err).Msg("failed to fetch secrets")
		} else {
			secretsList.SetSecrets(secretInfos)
		}
	}

	return secretsList
}

func (sl *SecretsList) SetSecrets(secretInfos []client.SecretInfo) {
	var secretList []list.Item
	for _, secretInfo := range secretInfos {
		secretList = append(secretList, NewSecret(secretInfo.Name, secretInfo.FullPath, "current", "", secretInfo.CreateTime))
	}
	sl.teaView.SetItems(secretList)
}

func (sl *SecretsList) SelectedItem() Secret {
	item := sl.teaView.SelectedItem()

	secret, ok := item.(Secret)
	if !ok {
		return Secret{}
	}

	secret.SetIndex(sl.teaView.Index())
	return secret
}

func (sl *SecretsList) SetItems(myList list.Model, names []string) {
	var secretList []list.Item
	for _, secret := range names {
		secretList = append(secretList, NewSecret(filepath.Base(secret), client.SecretRef(secret), "current", "", time.Now()))
	}

	myList.SetItems(secretList)
}

func (sl *SecretsList) Index() int {
	return sl.teaView.Index()
}

func (sl *SecretsList) RealIndex() int {
	selected := sl.teaView.SelectedItem()
	for i, item := range sl.teaView.Items() {
		if item == selected {
			return i
		}
	}

	return 0
}

func (sl *SecretsList) Init() tea.Cmd {
	return nil
}

func (sl *SecretsList) View() string {
	return sl.teaView.View()
}

func (sl *SecretsList) Width() int {
	return sl.teaView.Width()
}

func (sl *SecretsList) Height() int {
	return sl.teaView.Height()
}

func (sl *SecretsList) SetWidth(width int) {
	sl.teaView.SetWidth(width)
}

func (sl *SecretsList) SetHeight(height int) {
	sl.teaView.SetHeight(height)
}

func (sl *SecretsList) Select(index int) {
	sl.teaView.Select(index)
}

func (sl *SecretsList) SelectByName(name string) {
	sl.teaView.ResetSelected()
	for i, item := range sl.teaView.Items() {
		if item.(Secret).Title() == name {
			sl.teaView.Select(i)
			break
		}
	}
}

func (sl *SecretsList) Update(msg tea.Msg) (SecretsList, tea.Cmd) {
	var cmd tea.Cmd
	var cmds []tea.Cmd

	if _, ok := msg.(tea.KeyPressMsg); ok && !sl.IsFocused {
		return *sl, cmd
	}

	sl.teaView, cmd = sl.teaView.Update(msg)
	cmds = append(cmds, cmd)

	//Fix for resizing after filtering
	if msg, ok := msg.(tea.KeyPressMsg); ok {
		switch msg.String() {
		case "esc":
			resizeCmd := func() tea.Msg {
				return ResizeMessage{}
			}
			cmds = append(cmds, resizeCmd)
		}
	}

	return *sl, tea.Batch(cmds...)
}

func (sl *SecretsList) InsertItem(index int, item Secret) tea.Cmd {
	cmd := sl.teaView.InsertItem(index, item)
	return cmd
}

func (sl *SecretsList) IsFiltering() bool {
	return sl.teaView.SettingFilter()
}

func (sl *SecretsList) IsFiltered() bool {
	return sl.teaView.IsFiltered()
}

func (sl *SecretsList) FilterValue() string {
	return sl.teaView.FilterValue()
}

func (sl *SecretsList) DelVersionItems() bool {
	items := sl.teaView.Items()
	var indexToDelete []int
	deleted := false
	for i, item := range items {
		if item != nil && item.(Secret).Type() == "version" {
			indexToDelete = append(indexToDelete, i)
		}
	}

	sort.Sort(sort.Reverse(sort.IntSlice(indexToDelete)))
	for _, index := range indexToDelete {
		sl.teaView.RemoveItem(index)
		deleted = true
	}

	return deleted
}

func (sl *SecretsList) ResetFilter() {
	sl.teaView.ResetFilter()
}

// DeepSearch reports how many secrets could not be read, and so not searched.
func (sl *SecretsList) DeepSearch(query string, catalog Catalog) (unreadable int) {

	var secretList []list.Item

	if query == "" {
		secretInfos, err := catalog.Secrets(context.Background())
		if err != nil {
			log.Error().Err(err).Msg("failed to fetch secrets")
			return 0
		}
		for _, secretInfo := range secretInfos {
			secretList = append(secretList, NewSecret(secretInfo.Name, secretInfo.FullPath, "current", "", secretInfo.CreateTime))
		}
	} else {
		searchResults, failed, err := catalog.Search(context.Background(), query)
		if err != nil {
			log.Error().Err(err).Msg("failed to search secrets")
			return 0
		}
		unreadable = failed
		for _, secretInfo := range searchResults {
			secretList = append(secretList, NewSecret(secretInfo.Name, secretInfo.FullPath, "current", "", secretInfo.CreateTime))
		}
	}

	sl.SearchQuery = query

	sl.teaView.SetItems(secretList)
	return unreadable
}

func (sl *SecretsList) ToggleFocus() {
	if sl.IsFocused {
		sl.IsFocused = false
	} else {
		sl.IsFocused = true
	}
}
