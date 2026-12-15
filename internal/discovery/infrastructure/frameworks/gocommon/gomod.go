// Package gocommon provides shared pure-Go AST inspection (go/parser, go/ast,
// go/token), go.mod parsing, Go struct-to-SchemaNode resolution, route
// normalization, and canonical IR v1.0 construction for Go framework analyzers
// (net/http stdlib, Gin, Echo, Fiber, Chi).
package gocommon

import (
	"bufio"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// GoModInfo captures module path, Go version, and required dependencies from go.mod.
type GoModInfo struct {
	ModulePath string
	GoVersion  string
	Require    map[string]string
}

// HasDependency reports whether go.mod requires a module matching prefix
// (exact match or versioned/subpackage prefix like "github.com/labstack/echo/v4").
func (m *GoModInfo) HasDependency(modulePrefix string) bool {
	if m == nil {
		return false
	}
	modulePrefix = strings.TrimSuffix(strings.TrimSpace(modulePrefix), "/")
	if modulePrefix == "" {
		return false
	}
	for mod := range m.Require {
		if mod == modulePrefix || strings.HasPrefix(mod, modulePrefix+"/") {
			return true
		}
	}
	return false
}

// HasAnyDependency reports whether any of modulePrefixes is present in go.mod.
func (m *GoModInfo) HasAnyDependency(modulePrefixes ...string) bool {
	for _, p := range modulePrefixes {
		if m.HasDependency(p) {
			return true
		}
	}
	return false
}

// ShortName returns the final path segment of the Go module path (for API naming).
func (m *GoModInfo) ShortName() string {
	if m == nil || strings.TrimSpace(m.ModulePath) == "" {
		return ""
	}
	parts := strings.Split(strings.Trim(m.ModulePath, "/"), "/")
	for i := len(parts) - 1; i >= 0; i-- {
		seg := parts[i]
		// Skip major version suffix like /v2
		if len(seg) >= 2 && seg[0] == 'v' && seg[1] >= '0' && seg[1] <= '9' && i > 0 {
			continue
		}
		if seg != "" {
			return seg
		}
	}
	return parts[len(parts)-1]
}

// ReadGoMod parses rootDir/go.mod without external dependencies.
func ReadGoMod(rootDir string) (*GoModInfo, error) {
	f, err := os.Open(filepath.Join(rootDir, "go.mod"))
	if err != nil {
		return nil, err
	}
	defer f.Close()

	info := &GoModInfo{Require: map[string]string{}}
	inRequireBlock := false

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		if inRequireBlock {
			if line == ")" {
				inRequireBlock = false
				continue
			}
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				info.Require[strings.Trim(fields[0], `"`)] = fields[1]
			}
			continue
		}

		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "module":
			if len(fields) >= 2 {
				info.ModulePath = strings.Trim(fields[1], `"`)
			}
		case "go":
			if len(fields) >= 2 {
				info.GoVersion = fields[1]
			}
		case "require":
			if len(fields) >= 2 && fields[1] == "(" {
				inRequireBlock = true
			} else if len(fields) >= 3 {
				info.Require[strings.Trim(fields[1], `"`)] = fields[2]
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return info, nil
}

// DetectGoDependency checks whether rootDir is a directory containing a go.mod
// that requires any of modulePrefixes.
func DetectGoDependency(ctx context.Context, rootDir, op string, modulePrefixes ...string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	st, err := os.Stat(rootDir)
	if err != nil {
		return false, shared.WrapErr(shared.KindIO, op, err, "stat project root")
	}
	if !st.IsDir() {
		return false, shared.NewErr(shared.KindInvalidInput, op, "project root is not a directory: %s", rootDir)
	}
	mod, err := ReadGoMod(rootDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, shared.WrapErr(shared.KindIO, op, err, "read go.mod")
	}
	return mod.HasAnyDependency(modulePrefixes...), nil
}

// HasGoMod checks whether rootDir is a directory with a readable go.mod file.
func HasGoMod(ctx context.Context, rootDir, op string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	st, err := os.Stat(rootDir)
	if err != nil {
		return false, shared.WrapErr(shared.KindIO, op, err, "stat project root")
	}
	if !st.IsDir() {
		return false, shared.NewErr(shared.KindInvalidInput, op, "project root is not a directory: %s", rootDir)
	}
	_, err = os.Stat(filepath.Join(rootDir, "go.mod"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, shared.WrapErr(shared.KindIO, op, err, "stat go.mod")
	}
	return true, nil
}
