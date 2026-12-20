// Package extension carries the railswitch browser extension (D255,
// docs/extension.md): its files, embedded so a railswitch built from source
// can hand the browser the extension that matches its dashboard.
package extension

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
)

//go:embed files
var files embed.FS

// Files is the extension's folder: manifest.json at its root.
func Files() fs.FS {
	sub, err := fs.Sub(files, "files")
	if err != nil {
		panic(err)
	}
	return sub
}

// Write puts the extension's files in dir (0755, each file 0644),
// replacing any file of the same name; other files are left.
func Write(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return fs.WalkDir(Files(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return err
		}
		dst := filepath.Join(dir, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		data, err := fs.ReadFile(Files(), p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
}
