// Package plugins provides a system for installing bundled extensions
// (skills + commands + hooks) into Crush.
package plugins

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Manifest describes a plugin's metadata and contents.
type Manifest struct {
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	Description string            `json:"description"`
	Author      string            `json:"author,omitempty"`
	Skills      []string          `json:"skills,omitempty"`     // Relative paths to skill dirs
	Commands    []string          `json:"commands,omitempty"`   // Relative paths to command .md files
	Hooks       map[string][]Hook `json:"hooks,omitempty"`      // Hook configurations by event
	Config      map[string]any    `json:"config,omitempty"`     // Config overrides to merge
}

// Hook describes a single hook entry within a plugin.
type Hook struct {
	Command string `json:"command"`
	Matcher string `json:"matcher,omitempty"`
	Timeout string `json:"timeout,omitempty"`
	Async   bool   `json:"async,omitempty"`
}

const manifestFile = "plugin.json"

// Discover scans a directory for plugin subdirectories, each containing
// a plugin.json manifest. Returns manifests for all valid plugins found.
func Discover(dirs []string) ([]Manifest, error) {
	var plugins []Manifest
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue // Directory doesn't exist or isn't readable
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			manifestPath := filepath.Join(dir, entry.Name(), manifestFile)
			m, err := LoadManifest(manifestPath)
			if err != nil {
				continue // Not a valid plugin directory
			}
			plugins = append(plugins, m)
		}
	}
	return plugins, nil
}

// LoadManifest reads and parses a plugin.json file.
func LoadManifest(path string) (Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, fmt.Errorf("read manifest: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse manifest: %w", err)
	}
	if m.Name == "" {
		return Manifest{}, fmt.Errorf("manifest missing required 'name' field")
	}
	return m, nil
}

// ResolveSkillPaths returns absolute paths to skill directories referenced
// by the plugin, resolved relative to the plugin's base directory.
func (m Manifest) ResolveSkillPaths(baseDir string) []string {
	paths := make([]string, 0, len(m.Skills))
	for _, s := range m.Skills {
		if filepath.IsAbs(s) {
			paths = append(paths, s)
		} else {
			paths = append(paths, filepath.Join(baseDir, s))
		}
	}
	return paths
}

// ResolveCommandPaths returns absolute paths to command files referenced
// by the plugin, resolved relative to the plugin's base directory.
func (m Manifest) ResolveCommandPaths(baseDir string) []string {
	paths := make([]string, 0, len(m.Commands))
	for _, c := range m.Commands {
		if filepath.IsAbs(c) {
			paths = append(paths, c)
		} else {
			paths = append(paths, filepath.Join(baseDir, c))
		}
	}
	return paths
}

// PluginDirs returns the default directories where plugins are discovered.
func PluginDirs() []string {
	dirs := []string{}

	// User-level plugins.
	if homeDir, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(homeDir, ".config", "crush", "plugins"))
		dirs = append(dirs, filepath.Join(homeDir, ".crush", "plugins"))
	}

	// Project-level plugins (relative to cwd).
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, filepath.Join(wd, ".crush", "plugins"))
	}

	return dirs
}

// Install copies a plugin from source to the user plugins directory.
func Install(srcPath string) (string, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("home dir: %w", err)
	}

	destDir := filepath.Join(homeDir, ".config", "crush", "plugins")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", fmt.Errorf("create plugins dir: %w", err)
	}

	// Read manifest to get plugin name.
	manifestPath := filepath.Join(srcPath, manifestFile)
	m, err := LoadManifest(manifestPath)
	if err != nil {
		return "", fmt.Errorf("invalid plugin: %w", err)
	}

	dest := filepath.Join(destDir, sanitizeName(m.Name))

	// Remove existing installation.
	os.RemoveAll(dest)

	// Copy plugin directory.
	if err := copyDir(srcPath, dest); err != nil {
		return "", fmt.Errorf("copy plugin: %w", err)
	}

	return dest, nil
}

func sanitizeName(name string) string {
	replacer := strings.NewReplacer(" ", "-", "/", "-", "\\", "-")
	return replacer.Replace(strings.ToLower(name))
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode())
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode())
	})
}