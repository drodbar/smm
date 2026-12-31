package client

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

var testPaths = []PathConfig{{Pattern: "/nonexistent/*/", FileTypes: []string{".env", ".env.*"}, Name: "[.] fileName"}}

func TestNewLocalFileClient(t *testing.T) {
	client, err := NewLocalFileClient("test-local-project", testPaths)
	if err != nil {
		t.Fatalf("Failed to create LocalFileClient: %v", err)
	}

	if client == nil {
		t.Fatal("Expected non-nil client")
	}

	if client.projectID != "test-local-project" {
		t.Errorf("Expected projectID to be 'test-local-project', got '%s'", client.projectID)
	}

	if len(client.config.Paths) == 0 {
		t.Error("Expected config paths to be populated")
	}

	// fileCache no longer exists in simplified implementation
}

func TestLocalFileClient_Interface(t *testing.T) {
	// Verify that LocalFileClient implements the Client interface
	var _ Client = &LocalFileClient{}
}

func TestLocalFileClient_Secrets(t *testing.T) {
	client, err := NewLocalFileClient("test-local-project", testPaths)
	if err != nil {
		t.Fatalf("Failed to create LocalFileClient: %v", err)
	}

	secrets, err := client.Secrets(context.Background())
	if err != nil {
		t.Errorf("Secrets() returned an error: %v", err)
	}

	// Secrets should be a slice (could be empty if no matching files exist)
	// Note: secrets is never nil, it's initialized as empty slice

	t.Logf("Found %d secrets", len(secrets))
	for i, secret := range secrets {
		if i >= 5 { // Only log first 5 to avoid spam
			t.Logf("... and %d more", len(secrets)-i)
			break
		}
		t.Logf("Secret %d: %s (%s)", i+1, secret.Name, secret.FullPath)
	}
}

func TestLocalFileClient_CreateSecretInfo(t *testing.T) {
	client, err := NewLocalFileClient("test-project", testPaths)
	if err != nil {
		t.Fatalf("Failed to create LocalFileClient: %v", err)
	}

	// Create a temporary file for testing
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.env")
	testContent := "DATABASE_URL=localhost:5432\nAPI_KEY=secret123"

	err = os.WriteFile(testFile, []byte(testContent), 0644)
	if err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	secretInfo, err := client.createSecretInfo(testFile)
	if err != nil {
		t.Fatalf("createSecretInfo failed: %v", err)
	}

	if secretInfo.Name != "test.env" {
		t.Errorf("Expected name 'test.env', got '%s'", secretInfo.Name)
	}

	if secretInfo.FullPath != SecretRef(testFile) {
		t.Errorf("Expected FullPath '%s', got '%s'", testFile, secretInfo.FullPath)
	}

	if len(secretInfo.Metadata) != 2 || secretInfo.Metadata[0].Title != "Labels" || secretInfo.Metadata[1].Title != "Annotations" {
		t.Fatalf("Expected Labels and Annotations sections, got %+v", secretInfo.Metadata)
	}
	labels := secretInfo.Metadata[0].Entries

	if labels["type"] != "local-file" {
		t.Errorf("Expected type label 'local-file', got '%s'", labels["type"])
	}

	if labels["extension"] != ".env" {
		t.Errorf("Expected extension label '.env', got '%s'", labels["extension"])
	}

	if labels["file_type"] != "env-file" {
		t.Errorf("Expected file_type label 'env-file', got '%s'", labels["file_type"])
	}
}

func TestLocalFileClient_DestroyVersionIsUnsupported(t *testing.T) {
	client := &LocalFileClient{}

	if client.Capabilities().DestroyVersion {
		t.Error("Expected DestroyVersion capability to be false")
	}
	if err := client.DestroySecretVersion(context.Background(), "any", "1"); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Expected errors.ErrUnsupported, got %v", err)
	}
}

func TestLocalFileClient_GetSecretVersions(t *testing.T) {
	client, err := NewLocalFileClient("test-project", testPaths)
	if err != nil {
		t.Fatalf("Failed to create LocalFileClient: %v", err)
	}

	// Create a temporary file for testing
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.env")
	testContent := "DATABASE_URL=localhost:5432"

	err = os.WriteFile(testFile, []byte(testContent), 0644)
	if err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	// In the simplified implementation, we need to modify the client config to scan the temp directory
	client.config = LocalClientConfig{
		Paths: []PathConfig{
			{
				Pattern:   tmpDir + "/",
				FileTypes: []string{".env"},
			},
		},
	}

	versions, err := client.GetSecretVersions(context.Background(), "test.env")
	if err != nil {
		t.Fatalf("GetSecretVersions failed: %v", err)
	}

	if len(versions) != 1 {
		t.Errorf("Expected 1 version, got %d", len(versions))
	}

	version := versions[0]
	if version.ID != "1" || !version.Current {
		t.Errorf("Expected current version 1, got %+v", version)
	}

	if version.State != "enabled" {
		t.Errorf("Expected state 'enabled', got '%s'", version.State)
	}
}

func TestLocalFileClient_GetSecret(t *testing.T) {
	client, err := NewLocalFileClient("test-project", testPaths)
	if err != nil {
		t.Fatalf("Failed to create LocalFileClient: %v", err)
	}

	// Create a temporary file for testing
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.env")
	testContent := "DATABASE_URL=localhost:5432\nAPI_KEY=secret123"

	err = os.WriteFile(testFile, []byte(testContent), 0644)
	if err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	// In the simplified implementation, we need to modify the client config to scan the temp directory
	client.config = LocalClientConfig{
		Paths: []PathConfig{
			{
				Pattern:   tmpDir + "/",
				FileTypes: []string{".env"},
			},
		},
	}

	content, err := client.GetSecret(context.Background(), "test.env")
	if err != nil {
		t.Fatalf("GetSecret failed: %v", err)
	}

	if string(content) != testContent {
		t.Errorf("Expected content '%s', got '%s'", testContent, string(content))
	}
}

// TestLocalFileClient_GenerateSecretName tests the new secret naming functionality
func TestLocalFileClient_GenerateSecretName(t *testing.T) {
	client := &LocalFileClient{}

	tests := []struct {
		name         string
		filePath     string
		pathConfig   PathConfig
		expectedName string
		description  string
	}{
		{
			name:         "No name pattern - backward compatibility",
			filePath:     "/home/user/projects/calendar-service/config/.env.dev",
			pathConfig:   PathConfig{Name: ""},
			expectedName: ".env.dev",
			description:  "Should return original filename when no Name pattern is specified",
		},
		{
			name:         "Simple literal pattern",
			filePath:     "/home/user/projects/calendar-service/config/.env.dev",
			pathConfig:   PathConfig{Name: "service-fileName"},
			expectedName: "service-.env.dev",
			description:  "Should replace fileName placeholder with actual filename",
		},
		{
			name:         "Single dot pattern",
			filePath:     "/home/user/projects/calendar-service/config/.env.dev",
			pathConfig:   PathConfig{Name: "[.] fileName"},
			expectedName: "[config] .env.dev",
			description:  "Single dot should go up one directory level",
		},
		{
			name:         "Double dot pattern",
			filePath:     "/home/user/projects/calendar-service/config/.env.dev",
			pathConfig:   PathConfig{Name: "[..] fileName"},
			expectedName: "[calendar-service] .env.dev",
			description:  "Double dot should go up two directory levels",
		},
		{
			name:         "Triple dot pattern",
			filePath:     "/home/user/projects/calendar-service/config/.env.dev",
			pathConfig:   PathConfig{Name: "[...] fileName"},
			expectedName: "[projects] .env.dev",
			description:  "Triple dot should go up three directory levels",
		},
		{
			name:         "Root directory edge case",
			filePath:     "/config/.env.dev",
			pathConfig:   PathConfig{Name: "[...] fileName"},
			expectedName: "[root] .env.dev",
			description:  "Should fallback to 'root' when reaching filesystem root",
		},
		{
			name:         "Complex pattern with prefix and suffix",
			filePath:     "/home/user/projects/calendar-service/config/.env.dev",
			pathConfig:   PathConfig{Name: "prod-[..]-fileName"},
			expectedName: "prod-[calendar-service]-.env.dev",
			description:  "Should handle complex patterns with prefix and suffix",
		},
		{
			name:         "Malformed pattern - no closing bracket",
			filePath:     "/home/user/projects/calendar-service/config/.env.dev",
			pathConfig:   PathConfig{Name: "[.. fileName"},
			expectedName: ".env.dev",
			description:  "Should fallback to filename for malformed patterns",
		},
		{
			name:         "Empty dots pattern",
			filePath:     "/home/user/projects/calendar-service/config/.env.dev",
			pathConfig:   PathConfig{Name: "[] fileName"},
			expectedName: ".env.dev",
			description:  "Should fallback to filename when no dots in pattern",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := client.generateSecretName(tt.filePath, tt.pathConfig)
			if result != tt.expectedName {
				t.Errorf("generateSecretName() = %q, want %q\nDescription: %s", result, tt.expectedName, tt.description)
			}
		})
	}
}

// TestLocalFileClient_FileMatchesType tests the file type matching functionality
func TestLocalFileClient_FileMatchesType(t *testing.T) {
	client := &LocalFileClient{}

	tests := []struct {
		name     string
		fileName string
		fileType string
		expected bool
	}{
		{"Exact extension match", ".env.dev", ".env", false}, // .env should match files ending with .env
		{"Extension with wildcard", ".env.dev", ".env.*", true},
		{"Exact filename match", "secrets.yaml", "secrets.yaml", true},
		{"Wildcard filename match", "secrets.yaml", "*.yaml", true},
		{"No match", "config.json", ".env", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := client.fileMatchesType(tt.fileName, tt.fileType)
			if result != tt.expected {
				t.Errorf("fileMatchesType(%q, %q) = %t, want %t", tt.fileName, tt.fileType, result, tt.expected)
			}
		})
	}
}

// TestLocalFileClient_CreateSecretInfoWithNewName tests the complete integration
func TestLocalFileClient_CreateSecretInfoWithNewName(t *testing.T) {
	client, err := NewLocalFileClient("test-project", testPaths)
	if err != nil {
		t.Fatalf("Failed to create LocalFileClient: %v", err)
	}

	// Create a temporary directory structure
	tmpDir := t.TempDir()
	projectDir := filepath.Join(tmpDir, "projects", "calendar-service", "config")
	err = os.MkdirAll(projectDir, 0755)
	if err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	testFile := filepath.Join(projectDir, ".env.dev")
	testContent := "DATABASE_URL=localhost:5432\nAPI_KEY=secret123"

	err = os.WriteFile(testFile, []byte(testContent), 0644)
	if err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	// Test with name pattern
	pathConfigWithName := PathConfig{
		Pattern:   filepath.Join(tmpDir, "projects/*/config/"),
		FileTypes: []string{".env.*"},
		Name:      "[..] fileName",
	}

	secretInfo, err := client.createSecretInfoWithConfig(testFile, &pathConfigWithName)
	if err != nil {
		t.Fatalf("createSecretInfoWithConfig failed: %v", err)
	}

	expectedName := "[calendar-service] .env.dev"
	if secretInfo.Name != expectedName {
		t.Errorf("Expected name %q, got %q", expectedName, secretInfo.Name)
	}

	// Test backward compatibility (no name pattern)
	pathConfigNoName := PathConfig{
		Pattern:   filepath.Join(tmpDir, "projects/*/config/"),
		FileTypes: []string{".env.*"},
		// Name field intentionally omitted
	}

	secretInfo2, err := client.createSecretInfoWithConfig(testFile, &pathConfigNoName)
	if err != nil {
		t.Fatalf("createSecretInfoWithConfig failed: %v", err)
	}

	if secretInfo2.Name != ".env.dev" {
		t.Errorf("Expected backward compatibility name '.env.dev', got %q", secretInfo2.Name)
	}
}

// TestLocalFileClient_shouldRefreshCache is no longer relevant as caching was removed
// The simplified implementation always scans fresh

func newTempFileClient(t *testing.T, fileTypes ...string) (*LocalFileClient, string) {
	t.Helper()
	dir := t.TempDir()
	client, err := NewLocalFileClient("test-project", []PathConfig{{Pattern: dir + "/", FileTypes: fileTypes}})
	if err != nil {
		t.Fatalf("NewLocalFileClient: %v", err)
	}
	return client, dir
}

func writeTestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("%s has mode %o, want %o", path, got, want)
	}
}

func assertContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile %s: %v", path, err)
	}
	if string(got) != want {
		t.Errorf("%s contains %q, want %q", path, got, want)
	}
}

func TestLocalFileClient_PartialNameNeverMatches(t *testing.T) {
	ctx := context.Background()
	client, dir := newTempFileClient(t, ".env")
	target := filepath.Join(dir, "prod.env")
	writeTestFile(t, target, "KEEP=1", 0600)

	for _, ref := range []SecretRef{"prod", "env", "rod.en", ".env"} {
		if err := client.AddSecretVersion(ctx, ref, []byte("HIJACKED")); err == nil {
			t.Errorf("AddSecretVersion(%q) succeeded on a partial name", ref)
		}
		if err := client.DeleteSecret(ctx, ref); err == nil {
			t.Errorf("DeleteSecret(%q) succeeded on a partial name", ref)
		}
		if _, err := client.GetSecret(ctx, ref); err == nil {
			t.Errorf("GetSecret(%q) succeeded on a partial name", ref)
		}
	}
	assertContent(t, target, "KEEP=1")

	if err := client.AddSecretVersion(ctx, "prod.env", []byte("BY_NAME")); err != nil {
		t.Fatalf("AddSecretVersion by exact name: %v", err)
	}
	assertContent(t, target, "BY_NAME")
	if err := client.AddSecretVersion(ctx, SecretRef(target), []byte("BY_PATH")); err != nil {
		t.Fatalf("AddSecretVersion by path: %v", err)
	}
	assertContent(t, target, "BY_PATH")
}

func TestLocalFileClient_AmbiguousNameIsRefused(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	first := filepath.Join(root, "a", "app.env")
	second := filepath.Join(root, "b", "app.env")
	writeTestFile(t, first, "A", 0600)
	writeTestFile(t, second, "B", 0600)
	client, err := NewLocalFileClient("test-project", []PathConfig{{Pattern: root + "/*/", FileTypes: []string{".env"}}})
	if err != nil {
		t.Fatalf("NewLocalFileClient: %v", err)
	}

	if err := client.DeleteSecret(ctx, "app.env"); err == nil {
		t.Error("DeleteSecret succeeded on a name shared by two files")
	}
	if err := client.AddSecretVersion(ctx, "app.env", []byte("X")); err == nil {
		t.Error("AddSecretVersion succeeded on a name shared by two files")
	}
	assertContent(t, first, "A")
	assertContent(t, second, "B")

	if err := client.DeleteSecret(ctx, SecretRef(second)); err != nil {
		t.Fatalf("DeleteSecret by path: %v", err)
	}
	assertContent(t, first, "A")
	if _, err := os.Stat(second); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected %s to be deleted, stat err = %v", second, err)
	}
}

func TestLocalFileClient_NewFilesAndBackupsAreOwnerOnly(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	base := filepath.Join(root, "new", "nested")
	client, err := NewLocalFileClient("test-project", []PathConfig{{Pattern: base + "/", FileTypes: []string{".env"}}})
	if err != nil {
		t.Fatalf("NewLocalFileClient: %v", err)
	}

	info, err := client.CreateSecret(ctx, "fresh")
	if err != nil {
		t.Fatalf("CreateSecret: %v", err)
	}
	created := filepath.Join(base, "fresh.env")
	if string(info.FullPath) != created {
		t.Errorf("FullPath = %q, want %q", info.FullPath, created)
	}
	assertMode(t, created, 0600)
	assertMode(t, base, 0700)
	assertMode(t, filepath.Dir(base), 0700)

	existing := filepath.Join(base, "legacy.env")
	untouched := filepath.Join(base, "untouched.env")
	writeTestFile(t, existing, "OLD", 0644)
	writeTestFile(t, untouched, "SAME", 0644)

	if err := client.AddSecretVersion(ctx, SecretRef(existing), []byte("NEW")); err != nil {
		t.Fatalf("AddSecretVersion: %v", err)
	}
	assertContent(t, existing, "NEW")
	assertMode(t, existing, 0644)
	assertMode(t, untouched, 0644)

	backupDir := filepath.Join(base, ".smm-backups")
	assertMode(t, backupDir, 0700)
	backups, err := os.ReadDir(backupDir)
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected one backup, got %d (err %v)", len(backups), err)
	}
	backup := filepath.Join(backupDir, backups[0].Name())
	assertContent(t, backup, "OLD")
	assertMode(t, backup, 0600)
}

func TestLocalFileClient_ExistingDirectoriesKeepTheirMode(t *testing.T) {
	ctx := context.Background()
	client, dir := newTempFileClient(t, ".env")
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	backupDir := filepath.Join(dir, ".smm-backups")
	if err := os.Mkdir(backupDir, 0755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := os.Chmod(backupDir, 0755); err != nil {
		t.Fatalf("Chmod: %v", err)
	}

	if _, err := client.CreateSecret(ctx, "app"); err != nil {
		t.Fatalf("CreateSecret: %v", err)
	}
	if err := client.AddSecretVersion(ctx, "app.env", []byte("V")); err != nil {
		t.Fatalf("AddSecretVersion: %v", err)
	}
	assertMode(t, dir, 0755)
	assertMode(t, backupDir, 0755)
}

func TestLocalFileClient_CreateSecretRefusesExistingFile(t *testing.T) {
	ctx := context.Background()
	client, dir := newTempFileClient(t, ".env")
	existing := filepath.Join(dir, "app.env")
	writeTestFile(t, existing, "PRECIOUS", 0644)

	_, err := client.CreateSecret(ctx, "app")
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("CreateSecret error = %v, want os.ErrExist", err)
	}
	assertContent(t, existing, "PRECIOUS")
	assertMode(t, existing, 0644)
}

func TestLocalFileClient_CreateSecretRefusesSymlink(t *testing.T) {
	ctx := context.Background()
	client, dir := newTempFileClient(t, ".env")
	outside := filepath.Join(t.TempDir(), "outside.env")
	if err := os.Symlink(outside, filepath.Join(dir, "link.env")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	if _, err := client.CreateSecret(ctx, "link"); err == nil {
		t.Error("CreateSecret followed a dangling symlink")
	}
	if _, err := os.Stat(outside); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("symlink target was created, stat err = %v", err)
	}
}

func TestLocalFileClient_CreateSecretRejectsEscapingNames(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	base := filepath.Join(root, "secrets")
	client, err := NewLocalFileClient("test-project", []PathConfig{{Pattern: base + "/", FileTypes: []string{".env"}}})
	if err != nil {
		t.Fatalf("NewLocalFileClient: %v", err)
	}

	for _, name := range []string{"", " ", ".", "..", "../escaped", "sub/escaped", `sub\escaped`, "/abs", "../../escaped", "nul\x00byte"} {
		if _, err := client.CreateSecret(ctx, name); err == nil {
			t.Errorf("CreateSecret(%q) succeeded", name)
		}
	}

	var created []string
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			created = append(created, path)
		}
		return err
	})
	if err != nil {
		t.Fatalf("WalkDir: %v", err)
	}
	if len(created) != 0 {
		t.Errorf("rejected names still created files: %v", created)
	}
	if _, err := os.Stat(base); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("rejected names created the base directory, stat err = %v", err)
	}

	if _, err := client.CreateSecret(ctx, "..dotted"); err != nil {
		t.Errorf("CreateSecret(\"..dotted\") failed: %v", err)
	}
}
