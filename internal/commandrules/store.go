package commandrules

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/charmbracelet/crush/internal/config"
)

var mu sync.Mutex

// storePath is among the user's own files, not the project's. A repository
// could otherwise bring its own permission to use sudo.
func storePath() string {
	return filepath.Join(filepath.Dir(config.GlobalConfigData()), "command_rules.json")
}

func load() (map[string][]Rule, error) {
	projects := map[string][]Rule{}
	data, err := os.ReadFile(storePath())
	if errors.Is(err, os.ErrNotExist) {
		return projects, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &projects); err != nil {
		return nil, fmt.Errorf("read %s: %w", storePath(), err)
	}
	return projects, nil
}

// List returns the rules of a project.
func List(project string) ([]Rule, error) {
	mu.Lock()
	defer mu.Unlock()
	projects, err := load()
	if err != nil {
		return nil, err
	}
	return projects[filepath.Clean(project)], nil
}

// Allowed reports whether the project has every one of the rules. It reads the
// file each time, so that removing a rule takes effect in a running session.
func Allowed(project string, rules []Rule) bool {
	if len(rules) == 0 {
		return false
	}
	saved, err := List(project)
	if err != nil {
		slog.Error("Failed to read command rules", "error", err)
		return false
	}
	return !slices.ContainsFunc(rules, func(r Rule) bool { return !slices.Contains(saved, r) })
}

// Add remembers rules for a project.
func Add(project string, rules []Rule) error {
	return update(project, func(saved []Rule) []Rule { return unique(append(saved, rules...)) })
}

// Remove forgets rules of a project.
func Remove(project string, rules []Rule) error {
	return update(project, func(saved []Rule) []Rule {
		return slices.DeleteFunc(saved, func(r Rule) bool { return slices.Contains(rules, r) })
	})
}

func update(project string, change func([]Rule) []Rule) error {
	mu.Lock()
	defer mu.Unlock()
	projects, err := load()
	if err != nil {
		return err
	}
	project = filepath.Clean(project)
	projects[project] = change(projects[project])
	if len(projects[project]) == 0 {
		delete(projects, project)
	}
	data, err := json.MarshalIndent(projects, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(storePath())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Replace the file in one step: other sessions may be reading it.
	tmp, err := os.CreateTemp(dir, "command_rules-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), storePath())
}
