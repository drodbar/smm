package client

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/rs/zerolog/log"
	"gopkg.in/yaml.v3"
)

const (
	yamlFileVersion      VersionID = "current"
	yamlFileSaveAttempts           = 3
)

// YamlFile keeps secrets as the top-level keys of one YAML file. The file is
// re-read on every call, so edits made outside smm show up, and it is edited
// as a yaml.Node tree, so comments and key order survive.
type YamlFile struct {
	path string
	// Serialises this process's writers; other processes are only caught by
	// the staleness check in save.
	writing sync.Mutex
}

type yamlStore struct {
	path    string
	stat    fs.FileInfo // nil while the file does not exist
	doc     yaml.Node
	secrets *yaml.Node
}

func NewYamlFile(path string) (*YamlFile, error) {
	if path == "" {
		return nil, errors.New("secrets file path is required")
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("failed to expand %q: %w", path, err)
		}
		path = filepath.Join(home, rest)
	}
	return &YamlFile{path: path}, nil
}

func (y *YamlFile) Close() error {
	return nil
}

func (y *YamlFile) Capabilities() Capabilities {
	return Capabilities{}
}

func (y *YamlFile) Secrets(ctx context.Context) ([]SecretInfo, error) {
	store, err := y.load(ctx)
	if err != nil {
		return nil, err
	}
	var secretInfos []SecretInfo
	pairs := store.secrets.Content
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i].Kind != yaml.ScalarNode || pairs[i+1].Kind != yaml.ScalarNode {
			log.Warn().Str("file", y.path).Int("line", pairs[i].Line).Msg("Skipping entry that is not a plain key and value")
			continue
		}
		secretInfos = append(secretInfos, store.secretInfo(pairs[i].Value))
	}
	return secretInfos, nil
}

func (y *YamlFile) GetSecretInfo(ctx context.Context, ref SecretRef) (SecretInfo, error) {
	store, err := y.load(ctx)
	if err != nil {
		return SecretInfo{}, err
	}
	if _, err := store.value(ref); err != nil {
		return SecretInfo{}, err
	}
	return store.secretInfo(string(ref)), nil
}

func (y *YamlFile) GetSecretVersions(ctx context.Context, ref SecretRef) ([]Version, error) {
	info, err := y.GetSecretInfo(ctx, ref)
	if err != nil {
		return nil, err
	}
	return []Version{{ID: yamlFileVersion, Current: true, State: "ENABLED", CreatedAt: info.CreateTime}}, nil
}

func (y *YamlFile) GetSecret(ctx context.Context, ref SecretRef) ([]byte, error) {
	return y.GetSecretVersion(ctx, ref, yamlFileVersion)
}

func (y *YamlFile) GetSecretVersion(ctx context.Context, ref SecretRef, id VersionID) ([]byte, error) {
	if id == "" {
		return nil, errEmptyVersionID
	}
	if id != yamlFileVersion {
		return nil, fmt.Errorf("secret %q has no version %q: a file keeps only the current value", ref, id)
	}
	store, err := y.load(ctx)
	if err != nil {
		return nil, err
	}
	value, err := store.value(ref)
	if err != nil {
		return nil, err
	}
	// Decoding into a string keeps unquoted numbers and booleans verbatim and
	// unpacks !!binary.
	var payload string
	if err := value.Decode(&payload); err != nil {
		return nil, fmt.Errorf("failed to read secret %q: %w", ref, err)
	}
	return []byte(payload), nil
}

func (y *YamlFile) CreateSecret(ctx context.Context, name string) (SecretInfo, error) {
	if name == "" {
		return SecretInfo{}, errors.New("secret name is required")
	}
	store, err := y.update(ctx, func(store *yamlStore) error {
		if store.index(name) >= 0 {
			return fmt.Errorf("secret %q already exists in %s", name, y.path)
		}
		// Tagged rather than quoted: the encoder quotes only the keys that
		// would otherwise read back as another type.
		key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}
		store.secrets.Content = append(store.secrets.Content, key, stringNode(nil))
		return nil
	})
	if err != nil {
		return SecretInfo{}, err
	}
	return store.secretInfo(name), nil
}

func (y *YamlFile) AddSecretVersion(ctx context.Context, ref SecretRef, payload []byte) error {
	_, err := y.update(ctx, func(store *yamlStore) error {
		value, err := store.value(ref)
		if err != nil {
			return err
		}
		// Assigned field by field so the comments on the node stay.
		replacement := stringNode(payload)
		value.Tag, value.Value, value.Style = replacement.Tag, replacement.Value, replacement.Style
		return nil
	})
	return err
}

func (y *YamlFile) DeleteSecret(ctx context.Context, ref SecretRef) error {
	_, err := y.update(ctx, func(store *yamlStore) error {
		if _, err := store.value(ref); err != nil {
			return err
		}
		i := store.index(string(ref))
		store.secrets.Content = append(store.secrets.Content[:i], store.secrets.Content[i+2:]...)
		return nil
	})
	return err
}

func (y *YamlFile) DestroySecretVersion(context.Context, SecretRef, VersionID) error {
	return fmt.Errorf("a secrets file keeps a single value per secret: %w", errors.ErrUnsupported)
}

func (y *YamlFile) load(ctx context.Context) (*yamlStore, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	store := &yamlStore{path: y.path}
	// Writes replace the file by rename, which on a symlink would swap the
	// link for a regular file instead of updating its target.
	if resolved, err := filepath.EvalSymlinks(y.path); err == nil {
		store.path = resolved
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	// Stat before reading so a change landing in between is caught by save.
	var data []byte
	stat, err := os.Stat(store.path)
	if err == nil {
		store.stat = stat
		data, err = os.ReadFile(store.path)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	decoder := yaml.NewDecoder(bytes.NewReader(data))
	err = decoder.Decode(&store.doc)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("failed to parse %s: %w", y.path, err)
	}
	if err == nil && !errors.Is(decoder.Decode(new(yaml.Node)), io.EOF) {
		return nil, fmt.Errorf("%s must hold a single YAML document", y.path)
	}
	// A document of just "---", "~" or "null" holds no secrets, like an empty file.
	if store.doc.Kind == 0 || store.doc.Content[0].ShortTag() == "!!null" {
		headComment := store.doc.HeadComment
		if store.doc.Kind == 0 {
			// yaml.v3 yields no document for a comment-only file, so its comments
			// would otherwise vanish on the first write.
			headComment = strings.TrimSpace(string(data))
		}
		store.doc = yaml.Node{
			Kind:        yaml.DocumentNode,
			HeadComment: headComment,
			Content:     []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}},
		}
	}
	store.secrets = store.doc.Content[0]
	if store.secrets.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("top level of %s must be a mapping of secret names to values", y.path)
	}
	// An inline "{}" would otherwise keep every secret SMM adds on one line.
	store.secrets.Style &^= yaml.FlowStyle

	// yaml.v3 only rejects duplicate keys when decoding into Go maps.
	firstLine := map[string]int{}
	for i := 0; i < len(store.secrets.Content); i += 2 {
		key := store.secrets.Content[i]
		if key.Kind != yaml.ScalarNode {
			continue
		}
		if line, duplicated := firstLine[key.Value]; duplicated {
			return nil, fmt.Errorf("%s: key %q on line %d is already defined on line %d", y.path, key.Value, key.Line, line)
		}
		firstLine[key.Value] = key.Line
	}
	return store, nil
}

func (y *YamlFile) update(ctx context.Context, mutate func(*yamlStore) error) (*yamlStore, error) {
	y.writing.Lock()
	defer y.writing.Unlock()

	for range yamlFileSaveAttempts {
		store, err := y.load(ctx)
		if err != nil {
			return nil, err
		}
		if err := mutate(store); err != nil {
			return nil, err
		}
		saved, err := store.save()
		if err != nil {
			return nil, fmt.Errorf("failed to write %s: %w", y.path, err)
		}
		if saved {
			return store, nil
		}
	}
	return nil, fmt.Errorf("%s kept changing while writing, nothing was saved", y.path)
}

// save reports false, leaving the file untouched, when the file changed since
// it was loaded.
func (s *yamlStore) save() (bool, error) {
	var encoded bytes.Buffer
	encoder := yaml.NewEncoder(&encoded)
	encoder.SetIndent(2)
	if err := encoder.Encode(&s.doc); err != nil {
		return false, err
	}

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return false, err
	}
	// os.CreateTemp creates the file 0600; it sits next to the target so the
	// rename stays on one filesystem and is atomic.
	temp, err := os.CreateTemp(dir, "."+filepath.Base(s.path)+".tmp-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(temp.Name())

	_, err = temp.Write(encoded.Bytes())
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return false, err
	}

	current, err := os.Stat(s.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if (current == nil) != (s.stat == nil) {
		return false, nil
	}
	if current != nil && (current.Size() != s.stat.Size() || !current.ModTime().Equal(s.stat.ModTime())) {
		return false, nil
	}
	if err := os.Rename(temp.Name(), s.path); err != nil {
		return false, err
	}
	s.stat, err = os.Stat(s.path)
	return err == nil, err
}

func (s *yamlStore) index(key string) int {
	for i := 0; i < len(s.secrets.Content); i += 2 {
		if s.secrets.Content[i].Kind == yaml.ScalarNode && s.secrets.Content[i].Value == key {
			return i
		}
	}
	return -1
}

func (s *yamlStore) value(ref SecretRef) (*yaml.Node, error) {
	i := s.index(string(ref))
	if i < 0 || s.secrets.Content[i+1].Kind != yaml.ScalarNode {
		return nil, fmt.Errorf("secret %q not found in %s", ref, s.path)
	}
	return s.secrets.Content[i+1], nil
}

func (s *yamlStore) secretInfo(key string) SecretInfo {
	info := SecretInfo{Name: key, FullPath: SecretRef(key)}
	if s.stat != nil {
		info.CreateTime = s.stat.ModTime()
	}
	return info
}

// stringNode pins the scalar style so a value such as 0123 or true reads back
// as the same text instead of a number or a boolean.
func stringNode(payload []byte) *yaml.Node {
	if !utf8.Valid(payload) {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!binary", Value: base64.StdEncoding.EncodeToString(payload)}
	}
	node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: string(payload), Style: yaml.LiteralStyle}
	if !bytes.ContainsRune(payload, '\n') || !roundTrips(node) {
		node.Style = yaml.DoubleQuotedStyle
	}
	return node
}

// yaml.v3 writes block scalars it then misreads, e.g. when the text starts
// with a newline or a tab.
func roundTrips(node *yaml.Node) bool {
	encoded, err := yaml.Marshal(map[string]*yaml.Node{"value": node})
	var decoded map[string]string
	return err == nil && yaml.Unmarshal(encoded, &decoded) == nil && decoded["value"] == node.Value
}
