package cli

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/jbigler/railswitch/internal/extension"
	"github.com/jbigler/railswitch/internal/machine"
)

const extensionUsage = "usage: railswitch [--json] extension path"

// railswitch extension path: writes this railswitch's browser extension
// (D255, docs/extension.md) to <data>/extension/ and prints the folder, to
// load unpacked: Chrome's Load unpacked, or Firefox's about:debugging.
func cmdExtension(_ context.Context, e *env, args []string) int {
	if len(args) == 0 || args[0] != "path" {
		return e.usageErr("%s", extensionUsage)
	}
	fs := e.flags("extension path")
	if code, ok := parse(fs, args[1:]); !ok {
		return code
	}
	if fs.NArg() != 0 {
		return e.usageErr("%s", extensionUsage)
	}
	dirs, err := machine.DefaultDirs()
	if err != nil {
		return e.fail(err)
	}
	dir := filepath.Join(dirs.Data, "extension")
	if err := extension.Write(dir); err != nil {
		return e.fail(fmt.Errorf("writing the extension: %w", err))
	}
	if e.json {
		return e.writeJSON(struct {
			Path string `json:"path"`
		}{dir})
	}
	fmt.Fprintln(e.stdout, dir)
	return 0
}
