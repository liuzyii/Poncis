package bootstrap

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Keep the four dependency boundaries together; each has its own allowed imports.
func TestArchitectureDependencyBoundaries(t *testing.T) {
	const business = "poncis/backend/internal/biz"
	for _, boundary := range []struct {
		name, root string
		forbidden  func(path, dependency string) bool
	}{
		{"http", "../api", func(_ string, dependency string) bool {
			if strings.HasPrefix(dependency, "poncis/") {
				return dependency != business && !strings.HasPrefix(dependency, business+"/")
			}
			for _, prefix := range []string{"database/", "entgo.io/", "github.com/jackc/", "github.com/riverqueue/", "github.com/aliyun/"} {
				if strings.HasPrefix(dependency, prefix) {
					return true
				}
			}
			return false
		}},
		{"business", "../biz", func(path, dependency string) bool {
			if dependency == business || strings.HasPrefix(dependency, business+"/") {
				consumer := strings.Split(filepath.ToSlash(path), "/")[0]
				if consumer == "editing" || consumer == "terminology" || consumer == "delivery" {
					return dependency == business+"/automation" || strings.HasPrefix(dependency, business+"/automation/")
				}
				return false
			}
			// This in-process synchronization primitive performs no infrastructure I/O.
			if dependency == "golang.org/x/sync/singleflight" {
				return false
			}
			return strings.HasPrefix(dependency, "poncis/") || strings.Contains(dependency, ".") ||
				dependency == "net/http" || strings.HasPrefix(dependency, "database/") ||
				dependency == "os" || strings.HasPrefix(dependency, "os/") || dependency == "path/filepath"
		}},
		{"configuration", "../conf", func(_ string, dependency string) bool {
			return strings.HasPrefix(dependency, "poncis/") || strings.Contains(dependency, ".")
		}},
		{"entrypoint", "../../cmd", func(_ string, dependency string) bool {
			for _, prefix := range []string{"poncis/backend/internal/data", "poncis/backend/internal/api", "github.com/", "entgo.io/", "database/"} {
				if strings.HasPrefix(dependency, prefix) {
					return true
				}
			}
			return false
		}},
	} {
		t.Run(boundary.name, func(t *testing.T) {
			err := filepath.WalkDir(boundary.root, func(path string, entry fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
					return nil
				}
				file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
				if err != nil {
					return err
				}
				relative, err := filepath.Rel(boundary.root, path)
				if err != nil {
					return err
				}
				for _, imported := range file.Imports {
					dependency, err := strconv.Unquote(imported.Path.Value)
					if err != nil {
						return err
					}
					if boundary.forbidden(relative, dependency) {
						t.Errorf("%s imports %s outside the %s boundary", path, dependency, boundary.name)
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
