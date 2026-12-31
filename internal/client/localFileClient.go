package client

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

// LocalFileClient treats local files as secrets, scanning configured paths
// and managing them through the standard Client interface
type LocalFileClient struct {
	projectID string
	config    LocalClientConfig
}

// LocalClientConfig defines the configuration for the local file client
type LocalClientConfig struct {
	Paths []PathConfig `yaml:"paths"`
}

// PathConfig defines a path pattern with associated file types to scan
type PathConfig struct {
	Pattern   string   `yaml:"pattern"`    // Path pattern with wildcards, e.g., "/home/user/projects/*/config/"
	FileTypes []string `yaml:"file_types"` // File extensions or patterns, e.g., [".env", ".env.*", "*.key"]
	Name      string   `yaml:"name"`       // Optional name pattern for secrets, e.g., "[...] fileName" where ... represents directory levels
}

const (
	secretFileMode os.FileMode = 0600
	secretDirMode  os.FileMode = 0700
)

func NewLocalFileClient(projectID string, paths []PathConfig) (*LocalFileClient, error) {
	return &LocalFileClient{projectID: projectID, config: LocalClientConfig{Paths: paths}}, nil
}

func (l *LocalFileClient) scanFiles() ([]SecretInfo, error) {
	var allFiles []string

	for _, pathConfig := range l.config.Paths {
		files, err := l.expandPathPattern(pathConfig)
		if err != nil {
			log.Warn().Err(err).Str("pattern", pathConfig.Pattern).Msg("Failed to expand path pattern")
			continue
		}
		allFiles = append(allFiles, files...)
	}

	var secretInfos []SecretInfo
	for _, filePath := range allFiles {
		secretInfo, err := l.createSecretInfo(filePath)
		if err != nil {
			log.Warn().Err(err).Str("file", filePath).Msg("Failed to create SecretInfo for file")
			continue
		}
		secretInfos = append(secretInfos, secretInfo)
	}

	log.Debug().Int("count", len(secretInfos)).Msg("File scan completed")
	return secretInfos, nil
}

func (l *LocalFileClient) fileMatchesPathConfig(filePath string, pathConfig PathConfig) bool {
	dirs := l.expandDirectoryPattern(pathConfig.Pattern)

	for _, dir := range dirs {
		if strings.HasPrefix(filePath, dir) {
			fileName := filepath.Base(filePath)
			for _, fileType := range pathConfig.FileTypes {
				if l.fileMatchesType(fileName, fileType) {
					return true
				}
			}
		}
	}

	return false
}

func (l *LocalFileClient) fileMatchesType(fileName, fileType string) bool {
	if strings.HasPrefix(fileType, ".") {
		if strings.Contains(fileType, "*") {
			baseExt := strings.TrimSuffix(fileType, "*")
			return strings.Contains(fileName, baseExt)
		} else {
			return strings.HasSuffix(fileName, fileType)
		}
	} else {
		if strings.Contains(fileType, "*") {
			matched, _ := filepath.Match(fileType, fileName)
			return matched
		} else {
			return fileName == fileType
		}
	}
}

// generateSecretName applies the PathConfig.Name pattern "[...] fileName", where the
// number of dots picks how many directory levels above the file give the bracketed name.
func (l *LocalFileClient) generateSecretName(filePath string, pathConfig PathConfig) string {
	fileName := filepath.Base(filePath)

	if pathConfig.Name == "" {
		return fileName
	}

	startIdx := strings.Index(pathConfig.Name, "[")
	endIdx := strings.Index(pathConfig.Name, "]")

	if startIdx != -1 || endIdx != -1 {
		if startIdx == -1 || endIdx == -1 || endIdx <= startIdx {
			return fileName
		}
	} else {
		return strings.ReplaceAll(pathConfig.Name, "fileName", fileName)
	}

	dotsPattern := pathConfig.Name[startIdx+1 : endIdx]
	dotCount := strings.Count(dotsPattern, ".")

	if dotCount == 0 {
		return fileName
	}

	currentPath := filepath.Dir(filePath)

	// For single dot [.], we want the directory name itself
	// For double dot [..], we want the parent directory name
	// For triple dot [...], we want the grandparent directory name
	targetPath := currentPath
	for i := 1; i < dotCount && targetPath != "/" && targetPath != "." && targetPath != ""; i++ {
		targetPath = filepath.Dir(targetPath)
	}

	targetDirName := filepath.Base(targetPath)
	if targetDirName == "/" || targetDirName == "." || targetDirName == "" {
		targetDirName = "root"
	}

	result := pathConfig.Name[:startIdx+1] + targetDirName + pathConfig.Name[endIdx:]

	result = strings.ReplaceAll(result, "fileName", fileName)

	return result
}

func (l *LocalFileClient) expandPathPattern(pathConfig PathConfig) ([]string, error) {
	var allFiles []string

	// Handle patterns that may contain spaces by using a custom expansion
	dirs := l.expandDirectoryPattern(pathConfig.Pattern)

	for _, dir := range dirs {
		for _, fileType := range pathConfig.FileTypes {
			var pattern string

			if strings.HasPrefix(fileType, ".") {
				if strings.Contains(fileType, "*") {
					pattern = filepath.Join(dir, "*"+fileType)
				} else {
					pattern = filepath.Join(dir, "*"+fileType)
				}
			} else {
				pattern = filepath.Join(dir, fileType)
			}

			files, err := filepath.Glob(pattern)
			if err != nil {
				log.Debug().Err(err).Str("pattern", pattern).Msg("Failed to expand file pattern")
				continue
			}

			for _, file := range files {
				if info, err := os.Stat(file); err == nil && !info.IsDir() {
					allFiles = append(allFiles, file)
				}
			}
		}
	}

	return l.deduplicateFiles(allFiles), nil
}

// expandDirectoryPattern expands wildcards itself when filepath.Glob finds nothing,
// which happens with spaces in the path.
func (l *LocalFileClient) expandDirectoryPattern(pattern string) []string {
	if dirs, err := filepath.Glob(pattern); err == nil && len(dirs) > 0 {
		return dirs
	}

	// If that fails (usually due to spaces), try manual expansion
	wildcardPos := strings.Index(pattern, "*")
	if wildcardPos == -1 {
		if info, err := os.Stat(pattern); err == nil && info.IsDir() {
			return []string{pattern}
		}
		return []string{}
	}

	beforeWildcard := pattern[:wildcardPos]
	afterWildcard := pattern[wildcardPos+1:]

	lastSep := strings.LastIndex(beforeWildcard, string(os.PathSeparator))
	if lastSep == -1 {
		return []string{}
	}

	baseDir := beforeWildcard[:lastSep]
	matchPrefix := beforeWildcard[lastSep+1:]

	entries, err := os.ReadDir(baseDir)
	if err != nil {
		log.Debug().Err(err).Str("baseDir", baseDir).Msg("Failed to read base directory")
		return []string{}
	}

	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), matchPrefix) {
			fullPath := filepath.Join(baseDir, entry.Name()) + afterWildcard
			if info, err := os.Stat(fullPath); err == nil && info.IsDir() {
				dirs = append(dirs, fullPath)
			}
		}
	}

	return dirs
}

func (l *LocalFileClient) deduplicateFiles(files []string) []string {
	seen := make(map[string]bool)
	var result []string

	for _, file := range files {
		if !seen[file] {
			seen[file] = true
			result = append(result, file)
		}
	}

	return result
}

func (l *LocalFileClient) createSecretInfo(filePath string) (SecretInfo, error) {
	var matchingPathConfig *PathConfig
	for _, pathConfig := range l.config.Paths {
		if l.fileMatchesPathConfig(filePath, pathConfig) {
			matchingPathConfig = &pathConfig
			break
		}
	}

	return l.createSecretInfoWithConfig(filePath, matchingPathConfig)
}

func (l *LocalFileClient) createSecretInfoWithConfig(filePath string, pathConfig *PathConfig) (SecretInfo, error) {
	fileInfo, err := os.Stat(filePath)
	if err != nil {
		return SecretInfo{}, fmt.Errorf("failed to stat file %s: %w", filePath, err)
	}

	fileName := filepath.Base(filePath)
	dirPath := filepath.Dir(filePath)
	ext := filepath.Ext(filePath)

	labels := map[string]string{
		"type":      "local-file",
		"directory": dirPath,
		"extension": ext,
	}

	if strings.Contains(fileName, ".env") {
		labels["file_type"] = "env-file"
	} else if strings.HasSuffix(fileName, ".json") {
		labels["file_type"] = "json-file"
	} else if strings.HasSuffix(fileName, ".yaml") || strings.HasSuffix(fileName, ".yml") {
		labels["file_type"] = "yaml-file"
	} else if strings.HasSuffix(fileName, ".key") || strings.HasSuffix(fileName, ".pem") {
		labels["file_type"] = "key-file"
	}

	annotations := map[string]string{
		"size":          fmt.Sprintf("%d", fileInfo.Size()),
		"last_modified": fileInfo.ModTime().Format(time.RFC3339),
		"mode":          fileInfo.Mode().String(),
	}

	var secretName string
	if pathConfig != nil {
		secretName = l.generateSecretName(filePath, *pathConfig)
	} else {
		secretName = fileName
	}

	return SecretInfo{
		Name:     secretName,
		FullPath: SecretRef(filePath),
		// Files carry no portable creation time.
		CreateTime: fileInfo.ModTime(),
		Metadata:   labelsAndAnnotations(labels, annotations),
	}, nil
}

func (l *LocalFileClient) Secrets(_ context.Context) ([]SecretInfo, error) {
	return l.scanFiles()
}

func (l *LocalFileClient) GetSecret(_ context.Context, secretName SecretRef) ([]byte, error) {
	filePath, err := l.findSecretPath(secretName)
	if err != nil {
		return nil, err
	}

	content, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read file %s: %w", filePath, err)
	}

	log.Debug().Str("secret", string(secretName)).Str("path", filePath).
		Int("size", len(content)).Msg("Secret content retrieved")

	return content, nil
}

func (l *LocalFileClient) GetSecretInfo(_ context.Context, fullPath SecretRef) (SecretInfo, error) {
	if _, err := os.Stat(string(fullPath)); err == nil {
		return l.createSecretInfo(string(fullPath))
	}

	secrets, err := l.scanFiles()
	if err != nil {
		return SecretInfo{}, fmt.Errorf("failed to scan files: %w", err)
	}

	for _, info := range secrets {
		if info.FullPath == fullPath || info.Name == string(fullPath) {
			return info, nil
		}
	}

	return SecretInfo{}, fmt.Errorf("secret not found: %s", fullPath)
}

func (l *LocalFileClient) GetSecretVersions(_ context.Context, secretName SecretRef) ([]Version, error) {
	filePath, err := l.findSecretPath(secretName)
	if err != nil {
		return nil, err
	}

	fileInfo, err := os.Stat(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to stat file %s: %w", filePath, err)
	}

	version := Version{
		ID:        "1",
		Current:   true,
		State:     "enabled",
		CreatedAt: fileInfo.ModTime(),
	}

	return []Version{version}, nil
}

// Since local files don't have historical versions, this always returns the current content
func (l *LocalFileClient) GetSecretVersion(ctx context.Context, secretName SecretRef, version VersionID) ([]byte, error) {
	if version == "" {
		return nil, errEmptyVersionID
	}
	log.Debug().Str("secret", string(secretName)).Str("version", string(version)).
		Msg("Returning current version (local files don't support historical versions)")

	return l.GetSecret(ctx, secretName)
}

// CreateSecret never replaces an existing file: the name is new or the call fails.
func (l *LocalFileClient) CreateSecret(_ context.Context, name string) (SecretInfo, error) {
	if len(l.config.Paths) == 0 {
		return SecretInfo{}, fmt.Errorf("no configured paths for LocalFileClient")
	}
	if err := validateNewSecretName(name); err != nil {
		return SecretInfo{}, err
	}

	baseDir := strings.Replace(l.config.Paths[0].Pattern, "*", "", -1)
	baseDir = filepath.Clean(baseDir)
	fileExt := ".env"
	if len(l.config.Paths[0].FileTypes) > 0 {
		fileExt = strings.TrimPrefix(l.config.Paths[0].FileTypes[0], ".")
		fileExt = "." + strings.TrimSuffix(fileExt, ".*")
	}

	filePath := filepath.Join(baseDir, name+fileExt)
	if filepath.Dir(filePath) != baseDir {
		return SecretInfo{}, fmt.Errorf("invalid secret name %q: it must stay inside %s", name, baseDir)
	}
	if err := os.MkdirAll(baseDir, secretDirMode); err != nil {
		return SecretInfo{}, fmt.Errorf("failed to create directory %s: %w", baseDir, err)
	}

	// O_EXCL also refuses a symlink at filePath, so the new file cannot be redirected elsewhere.
	file, err := os.OpenFile(filePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, secretFileMode)
	if errors.Is(err, os.ErrExist) {
		return SecretInfo{}, fmt.Errorf("secret %q already exists: %w", name, os.ErrExist)
	}
	if err != nil {
		return SecretInfo{}, fmt.Errorf("failed to create file %s: %w", filePath, err)
	}
	if err := file.Close(); err != nil {
		return SecretInfo{}, fmt.Errorf("failed to create file %s: %w", filePath, err)
	}

	log.Info().Str("secret", name).Str("path", filePath).Msg("Created empty secret file")
	return l.createSecretInfo(filePath)
}

func validateNewSecretName(name string) error {
	switch {
	case strings.TrimSpace(name) == "":
		return errors.New("invalid secret name: it is blank")
	case name == "." || name == "..":
		return fmt.Errorf("invalid secret name %q", name)
	case strings.ContainsAny(name, `/\`+"\x00") || strings.ContainsRune(name, filepath.Separator):
		return fmt.Errorf("invalid secret name %q: it cannot contain path separators", name)
	}
	return nil
}

// AddSecretVersion overwrites the file: local files have no version history,
// so the previous content is only kept as a backup copy next to it.
func (l *LocalFileClient) AddSecretVersion(_ context.Context, secretName SecretRef, payload []byte) error {
	filePath, err := l.findSecretPath(secretName)
	if err != nil {
		return fmt.Errorf("secret not found for update: %w", err)
	}

	backupDir := filepath.Join(filepath.Dir(filePath), ".smm-backups")
	if err := os.MkdirAll(backupDir, secretDirMode); err != nil {
		log.Warn().Err(err).Msg("Failed to create backup directory")
	} else {
		backupFile := filepath.Join(backupDir, fmt.Sprintf("%s.%d.backup",
			filepath.Base(filePath), time.Now().Unix()))
		if originalContent, err := os.ReadFile(filePath); err == nil {
			if err := os.WriteFile(backupFile, originalContent, secretFileMode); err != nil {
				log.Warn().Err(err).Str("backup", backupFile).Msg("Failed to create backup")
			} else {
				log.Info().Str("backup", backupFile).Msg("Created backup before overwrite")
			}
		}
	}

	if err := os.WriteFile(filePath, payload, secretFileMode); err != nil {
		return fmt.Errorf("failed to write file %s: %w", filePath, err)
	}

	log.Info().Str("secret", string(secretName)).Str("path", filePath).
		Int("size", len(payload)).Msg("Secret version added (file overwritten)")

	return nil
}

func (l *LocalFileClient) DeleteSecret(_ context.Context, name SecretRef) error {
	filePath, err := l.findSecretPath(name)
	if err != nil {
		return fmt.Errorf("secret not found for deletion: %w", err)
	}

	if err := os.Remove(filePath); err != nil {
		return fmt.Errorf("failed to delete file %s: %w", filePath, err)
	}

	log.Info().Str("secret", string(name)).Str("path", filePath).Msg("Secret file deleted")
	return nil
}

func (l *LocalFileClient) Close() error {
	return nil
}

func (l *LocalFileClient) Capabilities() Capabilities {
	return Capabilities{}
}

func (l *LocalFileClient) DestroySecretVersion(_ context.Context, name SecretRef, version VersionID) error {
	return fmt.Errorf("destroy version of local file: %w", errors.ErrUnsupported)
}

// A ref is a file path or a whole secret name. Names are not unique across
// directories, so a name shared by several files is refused rather than
// letting a write or delete land on an arbitrary one.
func (l *LocalFileClient) findSecretPath(secretName SecretRef) (string, error) {
	secrets, err := l.scanFiles()
	if err != nil {
		return "", fmt.Errorf("failed to scan files: %w", err)
	}

	for _, info := range secrets {
		if info.FullPath == secretName {
			return string(info.FullPath), nil
		}
	}

	var named []string
	for _, info := range secrets {
		if info.Name == string(secretName) && !slices.Contains(named, string(info.FullPath)) {
			named = append(named, string(info.FullPath))
		}
	}
	switch len(named) {
	case 0:
		return "", fmt.Errorf("secret not found: %s", secretName)
	case 1:
		return named[0], nil
	default:
		return "", fmt.Errorf("secret name %q is ambiguous: it matches %s", secretName, strings.Join(named, ", "))
	}
}
