package client

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

var _ Client = (*YamlFile)(nil)

func yamlFileWith(t *testing.T, content string) (*YamlFile, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secrets.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0600))
	store, err := NewYamlFile(path)
	require.NoError(t, err)
	return store, path
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(content)
}

func secretNames(t *testing.T, store *YamlFile) []string {
	t.Helper()
	secrets, err := store.Secrets(context.Background())
	require.NoError(t, err)
	names := []string{}
	for _, secret := range secrets {
		assert.Equal(t, SecretRef(secret.Name), secret.FullPath)
		names = append(names, secret.Name)
	}
	return names
}

func TestYamlFileMissingFileIsAnEmptyStoreCreatedPrivateOnFirstWrite(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "nested")
	path := filepath.Join(dir, "secrets.yaml")
	store, err := NewYamlFile(path)
	require.NoError(t, err)

	assert.Empty(t, secretNames(t, store))
	assert.NoFileExists(t, path)

	info, err := store.CreateSecret(ctx, "api-key")
	require.NoError(t, err)

	fileStat, err := os.Stat(path)
	require.NoError(t, err)
	dirStat, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), fileStat.Mode().Perm())
	assert.Equal(t, os.FileMode(0700), dirStat.Mode().Perm())
	assert.Equal(t, SecretInfo{Name: "api-key", FullPath: "api-key", CreateTime: fileStat.ModTime()}, info)
	assert.Equal(t, "api-key: \"\"\n", readFile(t, path))

	payload, err := store.GetSecret(ctx, "api-key")
	require.NoError(t, err)
	assert.Empty(t, payload)
}

func TestYamlFileWithAnEmptyDocumentIsAnEmptyStore(t *testing.T) {
	for _, content := range []string{"", "---\n", "~\n", "null\n", "# secrets\n---\n"} {
		t.Run(fmt.Sprintf("%q", content), func(t *testing.T) {
			store, path := yamlFileWith(t, content)

			assert.Empty(t, secretNames(t, store))
			_, err := store.CreateSecret(context.Background(), "api-key")
			require.NoError(t, err)
			assert.Contains(t, readFile(t, path), "api-key: \"\"\n")
		})
	}
}

func TestYamlFileFirstWriteKeepsACommentOnlyFile(t *testing.T) {
	store, path := yamlFileWith(t, "# team secrets\n# rotate monthly\n")

	_, err := store.CreateSecret(context.Background(), "api-key")
	require.NoError(t, err)

	assert.Equal(t, "# team secrets\n# rotate monthly\n\napi-key: \"\"\n", readFile(t, path))
	assert.Equal(t, []string{"api-key"}, secretNames(t, store))
}

func TestYamlFileWritesAnInlineMappingAsBlocks(t *testing.T) {
	store, path := yamlFileWith(t, "{}\n")

	_, err := store.CreateSecret(context.Background(), "api-key")
	require.NoError(t, err)

	assert.Equal(t, "api-key: \"\"\n", readFile(t, path))
}

func TestNewYamlFileExpandsHomeAndRequiresAPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	store, err := NewYamlFile("~/secrets.yaml")
	require.NoError(t, err)
	_, err = store.CreateSecret(context.Background(), "token")
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(home, "secrets.yaml"))

	_, err = NewYamlFile("")
	assert.Error(t, err)
}

func TestYamlFileWrittenValuesStayStrings(t *testing.T) {
	payloads := []string{
		"0123", "true", "null", "~", "1e3", "0x1F", "2024-01-01", "", " leading", "trailing ",
		"# not a comment", "- item", `{"json": "value"}`, "key: value", `quote " and \ slash`,
		"multi\nline", "multi\nline\n", "blank lines\n\n\n", "\nleading newline", "  indented\nblock",
		"windows\r\nline", "tab\there", "ñandú ✓", "\xff\xfe binary \x00",
		"\n", "\n\n", "\tleading tab\nline", "\t\n", "trailing space \nline", "a\n#b\n---\nc\n...\n",
		strings.Repeat("long line with spaces ", 20), strings.Repeat("long block line ", 20) + "\nend",
	}
	ctx := context.Background()
	store, path := yamlFileWith(t, "")

	for i, payload := range payloads {
		name := fmt.Sprintf("secret-%d", i)
		_, err := store.CreateSecret(ctx, name)
		require.NoError(t, err)
		require.NoError(t, store.AddSecretVersion(ctx, SecretRef(name), []byte(payload)))
	}

	var reparsed map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(readFile(t, path)), &reparsed))
	for i, payload := range payloads {
		name := fmt.Sprintf("secret-%d", i)
		got, err := store.GetSecret(ctx, SecretRef(name))
		require.NoError(t, err)
		assert.Equal(t, payload, string(got), "%q", payload)
		assert.Equal(t, payload, reparsed[name], "other YAML readers see %q as a different type", payload)
	}
}

func TestYamlFileCreatedKeysStayStrings(t *testing.T) {
	ctx := context.Background()
	store, path := yamlFileWith(t, "")

	for _, name := range []string{"123", "true", "plain"} {
		_, err := store.CreateSecret(ctx, name)
		require.NoError(t, err)
	}

	assert.Equal(t, "\"123\": \"\"\n\"true\": \"\"\nplain: \"\"\n", readFile(t, path))
}

func TestYamlFileReadsHandWrittenScalarsVerbatim(t *testing.T) {
	store, _ := yamlFileWith(t, "port: 0123\nflag: true\nratio: 1.50\nempty:\nnothing: ~\nbin: !!binary aGk=\nquoted: 'a b'\nblock: |\n  one\n  two\n")

	want := map[SecretRef]string{
		"port": "0123", "flag": "true", "ratio": "1.50", "empty": "", "nothing": "",
		"bin": "hi", "quoted": "a b", "block": "one\ntwo\n",
	}
	for ref, payload := range want {
		got, err := store.GetSecret(context.Background(), ref)
		require.NoError(t, err)
		assert.Equal(t, payload, string(got), ref)
	}
}

func TestYamlFileKeepsCommentsOrderAndForeignEntries(t *testing.T) {
	ctx := context.Background()
	store, path := yamlFileWith(t, `# team secrets
first: one # keep me

# database
second: two
nested:
  # inner
  key: value
list:
  - a
third: three
`)

	require.NoError(t, store.AddSecretVersion(ctx, "second", []byte("2")))
	require.NoError(t, store.DeleteSecret(ctx, "third"))
	_, err := store.CreateSecret(ctx, "fourth")
	require.NoError(t, err)
	require.NoError(t, store.AddSecretVersion(ctx, "fourth", []byte("line one\nline two\n")))

	// yaml.v3 does not keep blank lines.
	assert.Equal(t, `# team secrets
first: one # keep me
# database
second: "2"
nested:
  # inner
  key: value
list:
  - a
fourth: |
  line one
  line two
`, readFile(t, path))
	assert.Equal(t, []string{"first", "second", "fourth"}, secretNames(t, store))
}

func TestYamlFileNonScalarValuesAreNotSecrets(t *testing.T) {
	ctx := context.Background()
	store, path := yamlFileWith(t, "nested:\n  key: value\n? [complex, key]\n: x\nplain: ok\n")
	before := readFile(t, path)

	assert.Equal(t, []string{"plain"}, secretNames(t, store))
	_, err := store.GetSecret(ctx, "nested")
	assert.ErrorContains(t, err, "not found")
	assert.ErrorContains(t, store.AddSecretVersion(ctx, "nested", []byte("x")), "not found")
	assert.ErrorContains(t, store.DeleteSecret(ctx, "nested"), "not found")
	_, err = store.CreateSecret(ctx, "nested")
	assert.ErrorContains(t, err, "already exists")
	assert.Equal(t, before, readFile(t, path))
}

func TestYamlFileRejectsFilesItCannotEditSafely(t *testing.T) {
	cases := map[string]struct{ content, wantErr string }{
		"duplicate key":      {"a: 1\nb: 2\na: 3\n", `key "a" on line 3 is already defined on line 1`},
		"top-level list":     {"- a\n- b\n", "must be a mapping"},
		"top-level scalar":   {"just text\n", "must be a mapping"},
		"several documents":  {"a: 1\n---\nb: 2\n", "single YAML document"},
		"invalid YAML":       {"a: [unclosed\n", "failed to parse"},
		"duplicate as other": {"1: a\n\"1\": b\n", "already defined"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			store, path := yamlFileWith(t, tc.content)

			_, err := store.Secrets(ctx)
			assert.ErrorContains(t, err, tc.wantErr)
			_, err = store.CreateSecret(ctx, "new")
			assert.ErrorContains(t, err, tc.wantErr)
			assert.Equal(t, tc.content, readFile(t, path))
		})
	}
}

func TestYamlNodeDecodingDoesNotRejectDuplicateKeys(t *testing.T) {
	var node yaml.Node
	assert.NoError(t, yaml.Unmarshal([]byte("a: 1\na: 2\n"), &node),
		"yaml.v3 now rejects duplicate keys itself; the check in load is redundant")
}

func TestYamlFileHasASingleCurrentVersion(t *testing.T) {
	ctx := context.Background()
	store, path := yamlFileWith(t, "token: abc\n")
	stat, err := os.Stat(path)
	require.NoError(t, err)

	assert.Equal(t, Capabilities{}, store.Capabilities())

	versions, err := store.GetSecretVersions(ctx, "token")
	require.NoError(t, err)
	assert.Equal(t, []Version{{ID: "current", Current: true, State: "ENABLED", CreatedAt: stat.ModTime()}}, versions)

	payload, err := store.GetSecretVersion(ctx, "token", versions[0].ID)
	require.NoError(t, err)
	assert.Equal(t, "abc", string(payload))

	_, err = store.GetSecretVersion(ctx, "token", "1")
	assert.ErrorContains(t, err, `no version "1"`)
	_, err = store.GetSecretVersion(ctx, "token", "")
	assert.ErrorIs(t, err, errEmptyVersionID)
	assert.ErrorIs(t, store.DestroySecretVersion(ctx, "token", "current"), errors.ErrUnsupported)
	assert.NoError(t, store.Close())
}

func TestYamlFileUnknownSecretsAndInvalidNamesFail(t *testing.T) {
	ctx := context.Background()
	store, path := yamlFileWith(t, "token: abc\n")

	_, err := store.GetSecretInfo(ctx, "missing")
	assert.ErrorContains(t, err, `secret "missing" not found`)
	_, err = store.GetSecretVersions(ctx, "missing")
	assert.ErrorContains(t, err, "not found")
	_, err = store.GetSecret(ctx, "missing")
	assert.ErrorContains(t, err, "not found")
	assert.ErrorContains(t, store.AddSecretVersion(ctx, "missing", []byte("x")), "not found")
	assert.ErrorContains(t, store.DeleteSecret(ctx, "missing"), "not found")
	_, err = store.CreateSecret(ctx, "token")
	assert.ErrorContains(t, err, "already exists")
	_, err = store.CreateSecret(ctx, "")
	assert.Error(t, err)

	assert.Equal(t, "token: abc\n", readFile(t, path))
}

func TestYamlFileSeesExternalEditsOnEveryCall(t *testing.T) {
	store, path := yamlFileWith(t, "token: abc\n")
	assert.Equal(t, []string{"token"}, secretNames(t, store))

	require.NoError(t, os.WriteFile(path, []byte("other: xyz\n"), 0600))

	assert.Equal(t, []string{"other"}, secretNames(t, store))
}

func TestYamlFileWritesThroughASymlink(t *testing.T) {
	ctx := context.Background()
	store, target := yamlFileWith(t, "token: abc\n")
	link := filepath.Join(t.TempDir(), "link.yaml")
	require.NoError(t, os.Symlink(target, link))
	linked, err := NewYamlFile(link)
	require.NoError(t, err)

	require.NoError(t, linked.AddSecretVersion(ctx, "token", []byte("new")))

	linkStat, err := os.Lstat(link)
	require.NoError(t, err)
	assert.NotZero(t, linkStat.Mode()&os.ModeSymlink, "the symlink was replaced by a regular file")
	payload, err := store.GetSecret(ctx, "token")
	require.NoError(t, err)
	assert.Equal(t, "new", string(payload))
}

func TestYamlFileRetriesOnTopOfAConcurrentExternalEdit(t *testing.T) {
	store, path := yamlFileWith(t, "token: abc\n")
	attempts := 0

	_, err := store.update(context.Background(), func(loaded *yamlStore) error {
		if attempts++; attempts == 1 {
			require.NoError(t, os.WriteFile(path, []byte("token: abc\nexternal: edit\n"), 0600))
		}
		value, err := loaded.value("token")
		require.NoError(t, err)
		value.Value = "new"
		return nil
	})

	require.NoError(t, err)
	assert.Equal(t, 2, attempts)
	assert.Equal(t, "token: new\nexternal: edit\n", readFile(t, path))
}

func TestYamlFileGivesUpWithoutWritingWhileTheFileKeepsChanging(t *testing.T) {
	store, path := yamlFileWith(t, "token: abc\n")
	attempts := 0

	_, err := store.update(context.Background(), func(*yamlStore) error {
		attempts++
		return os.WriteFile(path, fmt.Appendf(nil, "token: abc\nedit: %d\n", attempts), 0600)
	})

	assert.ErrorContains(t, err, "kept changing")
	assert.Equal(t, yamlFileSaveAttempts, attempts)
	assert.Equal(t, fmt.Sprintf("token: abc\nedit: %d\n", attempts), readFile(t, path))
	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "temporary files were left behind")
}

func TestYamlFileDoesNotCreateAFileThatAppearedMeanwhile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.yaml")
	store, err := NewYamlFile(path)
	require.NoError(t, err)
	loaded, err := store.load(context.Background())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, []byte("external: edit\n"), 0600))

	saved, err := loaded.save()

	require.NoError(t, err)
	assert.False(t, saved)
	assert.Equal(t, "external: edit\n", readFile(t, path))
}

func TestYamlFileConcurrentWritersLoseNothing(t *testing.T) {
	ctx := context.Background()
	store, path := yamlFileWith(t, "")
	const writers = 16

	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			name := fmt.Sprintf("secret-%d", i)
			_, err := store.CreateSecret(ctx, name)
			assert.NoError(t, err)
			assert.NoError(t, store.AddSecretVersion(ctx, SecretRef(name), []byte(name)))
		})
	}
	wg.Wait()

	assert.Len(t, secretNames(t, store), writers)
	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "temporary files were left behind")
}

func TestYamlFileHonoursACancelledContext(t *testing.T) {
	store, path := yamlFileWith(t, "token: abc\n")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := store.Secrets(ctx)
	assert.ErrorIs(t, err, context.Canceled)
	assert.ErrorIs(t, store.DeleteSecret(ctx, "token"), context.Canceled)
	assert.Equal(t, "token: abc\n", readFile(t, path))
}
