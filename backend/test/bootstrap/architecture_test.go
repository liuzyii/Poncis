package bootstrap_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Query text belongs to Ent's builders. The initialization DDL is embedded from
// db, while LISTEN is a fixed PostgreSQL subscription command, not a data query.
func TestDataQueriesUseEntBuilders(t *testing.T) {
	statement := regexp.MustCompile(`(?i)^(SELECT\s|INSERT\s+INTO\s|UPDATE\s|DELETE\s+FROM\s|WITH\s+\w+\s+AS\s*\(|FROM\s|WHERE\s|ORDER\s+BY\s|GROUP\s+BY\s|FOR\s+UPDATE\b|SET\s+TRANSACTION\b)`)
	err := filepath.WalkDir("../../internal/data", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if entry.Name() == "ent" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		positions := token.NewFileSet()
		file, err := parser.ParseFile(positions, path, nil, 0)
		if err != nil {
			return err
		}
		builderNames := map[string]bool{}
		for _, imported := range file.Imports {
			dependency, err := strconv.Unquote(imported.Path.Value)
			if err != nil {
				return err
			}
			if dependency == "entgo.io/ent/dialect/sql" {
				name := "sql"
				if imported.Name != nil {
					name = imported.Name.Name
				}
				builderNames[name] = true
			}
		}
		expressions := filepath.ToSlash(path) == "../../internal/data/postgres/query.go"
		ast.Inspect(file, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.BasicLit:
				if node.Kind == token.STRING {
					value, err := strconv.Unquote(node.Value)
					if err == nil && statement.MatchString(strings.TrimSpace(value)) {
						t.Errorf("%s contains handwritten query text", positions.Position(node.Pos()))
					}
				}
			case *ast.CallExpr:
				selector, ok := node.Fun.(*ast.SelectorExpr)
				if !ok {
					break
				}
				if name, ok := selector.X.(*ast.Ident); ok && builderNames[name.Name] {
					switch selector.Sel.Name {
					case "Raw", "Expr", "ExprP":
						t.Errorf("%s uses a free-form SQL expression", positions.Position(node.Pos()))
					}
				}
				if !expressions && len(builderNames) > 0 && selector.Sel.Name == "WriteString" {
					t.Errorf("%s assembles SQL tokens outside the restricted expression builder", positions.Position(node.Pos()))
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Keep dependency boundaries together; each has its own allowed imports.
func TestArchitectureDependencyBoundaries(t *testing.T) {
	const business = "poncis/backend/internal/biz"
	for _, boundary := range []struct {
		name, root string
		forbidden  func(path, dependency string) bool
	}{
		{"http", "../../internal/api", func(_ string, dependency string) bool {
			if strings.HasPrefix(dependency, "poncis/") {
				return dependency != business && !strings.HasPrefix(dependency, business+"/")
			}
			for _, prefix := range []string{"database/", "entgo.io/", "github.com/jackc/", "github.com/riverqueue/", "github.com/redis/", "github.com/aliyun/"} {
				if strings.HasPrefix(dependency, prefix) {
					return true
				}
			}
			return false
		}},
		{"business", "../../internal/biz", func(path, dependency string) bool {
			if dependency == business || strings.HasPrefix(dependency, business+"/") {
				consumer := strings.Split(filepath.ToSlash(path), "/")[0]
				if consumer == "editing" || consumer == "terminology" || consumer == "delivery" {
					return dependency == business+"/automation" || strings.HasPrefix(dependency, business+"/automation/")
				}
				return false
			}
			return strings.HasPrefix(dependency, "poncis/") || strings.Contains(dependency, ".") ||
				dependency == "net/http" || strings.HasPrefix(dependency, "database/") ||
				dependency == "os" || strings.HasPrefix(dependency, "os/") || dependency == "path/filepath"
		}},
		{"configuration", "../../internal/conf", func(_ string, dependency string) bool {
			return strings.HasPrefix(dependency, "poncis/") || strings.Contains(dependency, ".")
		}},
		{"data", "../../internal/data", func(path string, dependency string) bool {
			consumer := strings.Split(filepath.ToSlash(path), "/")[0]
			if consumer == "redis" && strings.HasPrefix(dependency, "poncis/backend/internal/data/") && dependency != "poncis/backend/internal/data/redis" {
				return true
			}
			if consumer == "queue" && strings.HasPrefix(dependency, "poncis/backend/internal/data/postgres/") &&
				dependency != "poncis/backend/internal/data/postgres/ent" && !strings.HasPrefix(dependency, "poncis/backend/internal/data/postgres/ent/") {
				return true
			}
			if !strings.HasPrefix(dependency, "poncis/") {
				return false
			}
			return dependency != business && !strings.HasPrefix(dependency, business+"/") &&
				dependency != "poncis/backend/internal/data" && !strings.HasPrefix(dependency, "poncis/backend/internal/data/") &&
				dependency != "poncis/backend/db"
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
