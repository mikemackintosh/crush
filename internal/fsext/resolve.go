package fsext

import (
	"os"
	"path/filepath"
)

// maxLinks bounds how many dangling links ResolvePath follows.
const maxLinks = 40

// ResolvePath returns the location that opening path for writing would
// reach: absolute, with every symbolic link followed. Unlike
// [filepath.EvalSymlinks] it accepts a path that does not exist yet, and it
// follows a link whose target is missing, since creating the file goes
// through such a link.
func ResolvePath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return resolvePath(path, maxLinks)
}

func resolvePath(path string, links int) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	dir, base := filepath.Split(path)
	dir = filepath.Clean(dir)
	if dir == path {
		return path
	}
	if target, err := os.Readlink(path); err == nil && links > 0 {
		if !filepath.IsAbs(target) {
			target = filepath.Join(resolvePath(dir, links), target)
		}
		return resolvePath(target, links-1)
	}
	return filepath.Join(resolvePath(dir, links), base)
}

// IsWithin reports whether path is dir or inside it once symbolic links are
// followed.
func IsWithin(path, dir string) bool {
	return dir != "" && HasPrefix(ResolvePath(path), ResolvePath(dir))
}
