// Package safefile reads files from untrusted locations (worktrees):
// regular files only, never blocking, bounded size. A symlink as the final
// path component is refused; symlinks in parent directories are followed.
package safefile

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"unicode"
)

// Limit is the default maximum size of a hostile file (1 MiB).
const Limit = 1 << 20

// ErrRefused reports a file that is not a regular file or exceeds the limit.
var ErrRefused = errors.New("refused")

// Read returns the contents of path if it is a regular file (not a symlink)
// of at most limit bytes. Otherwise it returns an error wrapping ErrRefused.
// A missing file gives an error satisfying errors.Is(err, fs.ErrNotExist).
func Read(path string, limit int64) ([]byte, error) {
	return read(path, limit, os.Lstat, os.OpenFile)
}

// ReadIn is Read of path in root, which no link leads out of.
func ReadIn(root *os.Root, path string, limit int64) ([]byte, error) {
	return read(path, limit, root.Lstat, root.OpenFile)
}

func read(path string, limit int64, lstat func(string) (fs.FileInfo, error), open func(string, int, fs.FileMode) (*os.File, error)) ([]byte, error) {
	fi, err := lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file: %w", path, ErrRefused)
	}
	f, err := open(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, fmt.Errorf("%s: symlink: %w", path, ErrRefused)
		}
		return nil, err
	}
	defer f.Close()
	fi, err = f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file: %w", path, ErrRefused)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s: larger than %d bytes: %w", path, limit, ErrRefused)
	}
	return data, nil
}

// Printable is s with each control character replaced by a space: text a
// container wrote (a status message, a branch in a worktree's git files)
// made safe to print on a terminal, with no escapes and no line breaks.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// Invisible reports whether a reader wouldn't see r, or would see the text
// around it in another order, while a model reads it as it is. Joiners and
// U+FE0F, which emoji and some scripts need, are not.
func Invisible(r rune) bool {
	return unicode.In(r, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) && !strings.ContainsRune("\u200c\u200d\ufe0f", r)
}

// Spelled is s with each Invisible character spelled out, as <U+E0072>, for
// text a person reviews before a model reads it.
func Spelled(s string) string {
	if strings.IndexFunc(s, Invisible) < 0 {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if Invisible(r) {
			fmt.Fprintf(&b, "<%U>", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
