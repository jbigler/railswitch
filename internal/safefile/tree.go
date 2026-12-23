package safefile

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"
)

// TreeCopy copies paths out of an untrusted directory (an agent's home)
// into another, within limits shared by every Copy.
type TreeCopy struct {
	Files   int   // most files and directories in all
	Bytes   int64 // most bytes in all
	Skipped []string

	files int
	bytes int64
	links map[string]string // of the running Copy: path to target
}

// Copy copies rel (a slash path) under src to the same path under dst:
// CopyIn with both named by path.
func (c *TreeCopy) Copy(src, rel, dst string) error {
	from, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer to.Close()
	return c.CopyIn(from, rel, to)
}

// CopyIn copies rel (a slash path) under src to the same path under dst.
// Neither root is left, whatever links are in them. Directories and regular
// files are copied, and a symlink below rel that leads to one of the files
// copied with it; any other symlink, a device, socket or FIFO is skipped
// and listed in Skipped. Files are written 0644, or 0755 when their owner
// may execute them, directories 0755 (dst is the caller's to keep private).
// A missing rel copies nothing.
func (c *TreeCopy) CopyIn(src *os.Root, rel string, dst *os.Root) error {
	c.links = map[string]string{}
	if err := c.copy(src, rel, dst, true); err != nil {
		return err
	}
	return c.link(rel, dst)
}

// link makes the symlinks found below rel, then takes back each that leads
// nowhere inside rel, until all that are left do.
func (c *TreeCopy) link(rel string, dst *os.Root) error {
	if len(c.links) == 0 {
		return nil
	}
	tree, err := dst.OpenRoot(rel)
	if err != nil {
		return err
	}
	defer tree.Close()
	in := func(p string) string { return strings.TrimPrefix(p, rel+"/") }
	for p, to := range c.links {
		if err := tree.Symlink(to, in(p)); err != nil {
			return err
		}
	}
	for again := true; again; {
		again = false
		for p := range c.links {
			if _, err := tree.Stat(in(p)); err == nil {
				continue
			}
			if err := tree.Remove(in(p)); err != nil {
				return err
			}
			delete(c.links, p)
			c.Skipped = append(c.Skipped, p)
			again = true
		}
	}
	return nil
}

func (c *TreeCopy) copy(root *os.Root, rel string, dst *os.Root, top bool) error {
	fi, err := root.Lstat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if c.files++; c.files > c.Files {
		return fmt.Errorf("more than %d files: %w", c.Files, ErrRefused)
	}
	switch {
	case fi.IsDir():
		if err := dst.MkdirAll(rel, 0o755); err != nil {
			return err
		}
		f, err := root.Open(rel)
		if err != nil {
			return err
		}
		ents, err := f.ReadDir(-1)
		f.Close()
		if err != nil {
			return err
		}
		for _, e := range ents {
			if err := c.copy(root, path.Join(rel, e.Name()), dst, false); err != nil {
				return err
			}
		}
		return nil
	case fi.Mode()&fs.ModeSymlink != 0 && !top:
		if to, err := root.Readlink(rel); err == nil && !path.IsAbs(to) {
			c.links[rel] = to
			return nil
		}
		c.Skipped = append(c.Skipped, rel)
		return nil
	case !fi.Mode().IsRegular():
		c.Skipped = append(c.Skipped, rel)
		return nil
	}
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if fi, err = f.Stat(); err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		c.Skipped = append(c.Skipped, rel)
		return nil
	}
	if err := dst.MkdirAll(path.Dir(rel), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if fi.Mode()&0o100 != 0 {
		mode = 0o755
	}
	w, err := dst.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, mode)
	if err != nil {
		return err
	}
	n, err := io.Copy(w, io.LimitReader(f, c.Bytes-c.bytes+1))
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if c.bytes += n; c.bytes > c.Bytes {
		return fmt.Errorf("more than %d bytes: %w", c.Bytes, ErrRefused)
	}
	return nil
}
