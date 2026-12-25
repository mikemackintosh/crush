package prompt

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/charmbracelet/crush/internal/fsext"
	"github.com/charmbracelet/crush/internal/home"
)

const (
	// maxImportDepth limits how deep imports nest.
	maxImportDepth = 4
	// maxImportBytes limits what one context file may import in total. A few
	// lines that import each other repeatedly would otherwise fill memory.
	maxImportBytes = 256 << 10
)

// importPattern matches a line holding nothing but an @reference.
var importPattern = regexp.MustCompile(`(?m)^([ \t]*)@([^\s@]+)[ \t]*$`)

// ExpandImports replaces each line of content that reads @path/to/file with
// that file. Paths are relative to the file they appear in, which for content
// is basePath.
//
// With a root, only files inside it can be imported, symbolic links
// followed. Context files come with the repository, and what they import is
// sent to the model provider, so a cloned project must not be able to name
// the user's other files. An empty root means no limit.
//
// A reference that cannot be imported is left as it is.
func ExpandImports(content, basePath, root string) string {
	im := importer{root: root, budget: maxImportBytes, warned: map[string]bool{}}
	return im.expand(content, basePath, nil)
}

type importer struct {
	root   string
	budget int64
	warned map[string]bool // References already logged.
}

// expand handles one file. parents are the files being expanded around it.
func (im *importer) expand(content, path string, parents []string) string {
	if len(parents) >= maxImportDepth {
		return content
	}
	parents = append(slices.Clone(parents), fsext.ResolvePath(path))

	return importPattern.ReplaceAllStringFunc(content, func(match string) string {
		groups := importPattern.FindStringSubmatch(match)
		indent, ref := groups[1], home.Long(groups[2])
		if !filepath.IsAbs(ref) {
			ref = filepath.Join(filepath.Dir(path), ref)
		}
		imported, err := im.read(ref, parents)
		if err != nil {
			// Many a line starting with @ was never meant as an import.
			if !errors.Is(err, os.ErrNotExist) && !im.warned[ref] {
				im.warned[ref] = true
				slog.Warn("Skipped import in context file", "file", path, "import", groups[2], "error", err)
			}
			return match
		}

		lines := strings.Split(strings.TrimSpace(im.expand(imported, ref, parents)), "\n")
		for i, line := range lines {
			if line != "" {
				lines[i] = indent + line
			}
		}
		return strings.Join(lines, "\n")
	})
}

func (im *importer) read(path string, parents []string) (string, error) {
	real := fsext.ResolvePath(path)
	if im.root != "" && !fsext.IsWithin(real, im.root) {
		return "", errors.New("outside the project")
	}
	if slices.Contains(parents, real) {
		return "", errors.New("imports itself")
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("not a regular file")
	}
	if info.Size() > im.budget {
		return "", fmt.Errorf("imports exceed %d bytes", maxImportBytes)
	}
	data, err := os.ReadFile(real)
	if err != nil {
		return "", err
	}
	// Charge something for empty files too, so their number is bounded.
	im.budget -= max(int64(len(data)), 1)
	return string(data), nil
}
