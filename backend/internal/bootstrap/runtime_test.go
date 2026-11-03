package bootstrap

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestHeartbeatRejectsUnhealthyOrInvalidFiles(t *testing.T) {
	started, boot, err := processIdentity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		beat  Heartbeat
		valid bool
	}{
		{"healthy", Heartbeat{UpdatedAt: time.Now(), Healthy: true}, true},
		{"unhealthy", Heartbeat{UpdatedAt: time.Now(), Healthy: false}, false},
		{"stale", Heartbeat{UpdatedAt: time.Now().Add(-2 * time.Minute), Healthy: true}, false},
		{"future", Heartbeat{UpdatedAt: time.Now().Add(2 * time.Minute), Healthy: true}, false},
		{"missing_timestamp", Heartbeat{Healthy: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.beat.PID, tc.beat.Started, tc.beat.Boot = os.Getpid(), started, boot
			if err := validateHeartbeat(tc.beat, time.Minute); (err == nil) != tc.valid {
				t.Fatalf("health check valid=%v: %v", tc.valid, err)
			}
		})
	}
	path := filepath.Join(t.TempDir(), "heartbeat.json")
	if err := CheckHeartbeat(path, time.Minute); err == nil {
		t.Fatal("missing heartbeat reported healthy")
	}
	if err := os.WriteFile(path, []byte(`{"healthy":`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CheckHeartbeat(path, time.Minute); err == nil {
		t.Fatal("corrupt heartbeat reported healthy")
	}
}

func TestHeartbeatReplacesStaleFileAndCleansTemporaryFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "heartbeat.json")
	if err := os.WriteFile(path, []byte(`{"healthy":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := writeHeartbeat(path); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var beat Heartbeat
		if err = json.Unmarshal(raw, &beat); err != nil {
			t.Fatal(err)
		}
		if err = validateHeartbeat(beat, time.Minute); err != nil {
			t.Fatal(err)
		}
		if err = CheckHeartbeat(path, time.Minute); err == nil {
			t.Fatal("test process mistaken for worker")
		}
		beat.Started = "0"
		if err = validateHeartbeat(beat, time.Minute); err == nil {
			t.Fatal("reused PID accepted")
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "heartbeat.json" {
		t.Fatal("heartbeat left temporary files", entries)
	}
	// Rename failure must also remove the partial file.
	if err := writeHeartbeat(dir); err == nil {
		t.Fatal("a directory cannot be a heartbeat file")
	}
	entries, err = os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("failed write leaked files: %v, %v", entries, err)
	}
}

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

// These static checks guard the composition root without booting a substitute API.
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
		{"configfile", "../../internal/configfile", func(_ string, dependency string) bool {
			return strings.HasPrefix(dependency, "poncis/")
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
				dependency != "poncis/backend/db" && dependency != "poncis/backend/internal/configfile"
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
				file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
				if err != nil {
					return err
				}
				relative, err := filepath.Rel(boundary.root, path)
				if err != nil {
					return err
				}
				httpName := ""
				for _, imported := range file.Imports {
					dependency, err := strconv.Unquote(imported.Path.Value)
					if err != nil {
						return err
					}
					if boundary.forbidden(relative, dependency) {
						t.Errorf("%s imports %s outside the %s boundary", path, dependency, boundary.name)
					}
					if dependency == "net/http" {
						httpName = "http"
						if imported.Name != nil {
							httpName = imported.Name.Name
						}
					}
				}
				if boundary.name == "business" || boundary.name == "data" {
					ast.Inspect(file, func(node ast.Node) bool {
						switch node := node.(type) {
						case *ast.FuncDecl:
							if node.Name.Name == "ServeHTTP" {
								t.Errorf("%s declares an inbound HTTP handler outside api", path)
							}
						case *ast.SelectorExpr:
							if name, ok := node.X.(*ast.Ident); ok && name.Name == httpName && node.Sel.Name == "ResponseWriter" {
								t.Errorf("%s handles an inbound HTTP response outside api", path)
							}
						}
						return true
					})
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
