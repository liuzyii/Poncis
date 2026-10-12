package importer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// Archive preserves the entire snapshot, including deliberately discarded fields and collections.
// The destination must be new, preventing accidental replacement of a reviewed archive.
func Archive(input, manifest, destination string) error {
	if e := os.Mkdir(destination, 0700); e != nil {
		return fmt.Errorf("create new archive directory: %w", e)
	}
	rawDir := filepath.Join(destination, "raw")
	if e := os.Mkdir(rawDir, 0700); e != nil {
		return e
	}
	entries, e := os.ReadDir(input)
	if e != nil {
		return e
	}
	checksums := map[string]string{}
	copyFile := func(src, name string) error {
		in, e := os.Open(src)
		if e != nil {
			return e
		}
		defer in.Close()
		info, e := in.Stat()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("snapshot must contain regular files")
		}
		out, e := os.OpenFile(filepath.Join(rawDir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		defer out.Close()
		h := sha256.New()
		if _, e = io.Copy(io.MultiWriter(out, h), in); e != nil {
			return e
		}
		checksums[name] = hex.EncodeToString(h.Sum(nil))
		return out.Sync()
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("snapshot must contain regular files")
		}
		// A reused archive already carries this generated file. The explicitly
		// supplied manifest describes this import; it is copied below exactly once.
		if entry.Name() == "migration-manifest.json" {
			continue
		}
		if e = copyFile(filepath.Join(input, entry.Name()), entry.Name()); e != nil {
			return e
		}
	}
	if e = copyFile(manifest, "migration-manifest.json"); e != nil {
		return e
	}
	raw, e := json.MarshalIndent(checksums, "", "  ")
	if e != nil {
		return e
	}
	return os.WriteFile(filepath.Join(destination, "checksums.json"), raw, 0600)
}
func (p *Plan) Blocked() bool { return p.hasBlocking() }
