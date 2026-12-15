package nestjs

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// VersioningConfig captures the NestJS application versioning settings.
type VersioningConfig struct {
	Enabled        bool
	Type           string
	Prefix         string
	DefaultVersion string
}

// ProjectInfo contains package metadata and selected Nest application config.
type ProjectInfo struct {
	RootDir, PackageName, Version, Description, Homepage, GlobalPrefix string
	Versioning                                                         VersioningConfig
	Port                                                               int
	HasSwagger                                                         bool
}

type packageJSON struct {
	Name             string                     `json:"name"`
	Version          string                     `json:"version"`
	Description      string                     `json:"description"`
	Homepage         string                     `json:"homepage"`
	Dependencies     map[string]json.RawMessage `json:"dependencies"`
	DevDependencies  map[string]json.RawMessage `json:"devDependencies"`
	PeerDependencies map[string]json.RawMessage `json:"peerDependencies"`
}

// DetectProject reports whether rootDir contains a valid NestJS package.json.
func DetectProject(ctx context.Context, rootDir string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	info, err := os.Stat(rootDir)
	if err != nil {
		return false, shared.WrapErr(shared.KindIO, "nestjs.detect", err, "stat project root")
	}
	if !info.IsDir() {
		return false, shared.NewErr(shared.KindInvalidInput, "nestjs.detect", "project root is not a directory: %s", rootDir)
	}
	b, err := os.ReadFile(filepath.Join(rootDir, "package.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, shared.WrapErr(shared.KindIO, "nestjs.detect", err, "read package.json")
	}
	var pkg packageJSON
	if err := json.Unmarshal(b, &pkg); err != nil {
		return false, nil
	}
	return hasPackage(pkg, "@nestjs/core") || hasPackage(pkg, "@nestjs/common"), nil
}

// InspectProject extracts package metadata and common settings from main.ts.
func InspectProject(ctx context.Context, rootDir string) (*ProjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stat, err := os.Stat(rootDir)
	if err != nil {
		return nil, shared.WrapErr(shared.KindIO, "nestjs.inspect", err, "stat project root")
	}
	if !stat.IsDir() {
		return nil, shared.NewErr(shared.KindInvalidInput, "nestjs.inspect", "project root is not a directory: %s", rootDir)
	}
	b, err := os.ReadFile(filepath.Join(rootDir, "package.json"))
	if err != nil {
		return nil, shared.WrapErr(shared.KindIO, "nestjs.inspect", err, "read package.json")
	}
	var pkg packageJSON
	if err := json.Unmarshal(b, &pkg); err != nil {
		return nil, shared.WrapErr(shared.KindInvalidInput, "nestjs.inspect", err, "decode package.json")
	}
	version := pkg.Version
	if version == "" {
		version = shared.DefaultAPIVersion
	}
	info := &ProjectInfo{RootDir: rootDir, PackageName: pkg.Name, Version: version, Description: pkg.Description, Homepage: pkg.Homepage, Port: 3000, HasSwagger: hasPackage(pkg, "@nestjs/swagger")}
	mainPath := filepath.Join(rootDir, "src", "main.ts")
	src, err := os.ReadFile(mainPath)
	if errors.Is(err, os.ErrNotExist) {
		mainPath = filepath.Join(rootDir, "main.ts")
		src, err = os.ReadFile(mainPath)
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return info, nil
		}
		return nil, shared.WrapErr(shared.KindIO, "nestjs.inspect", err, "read main.ts")
	}
	inspectMain(mainPath, src, info)
	return info, nil
}

func hasPackage(pkg packageJSON, name string) bool {
	_, a := pkg.Dependencies[name]
	_, b := pkg.DevDependencies[name]
	_, c := pkg.PeerDependencies[name]
	return a || b || c
}

func inspectMain(file string, src []byte, info *ProjectInfo) {
	tokens := Lex(file, src)
	ports := map[string]int{}
	for i := 0; i+2 < len(tokens); i++ {
		if (tokens[i].Text == "const" || tokens[i].Text == "let" || tokens[i].Text == "var") && tokens[i+1].Kind == TokIdent && tokens[i+2].Kind == TokEquals {
			if n, ok := numericToken(tokens, i+3); ok {
				ports[tokens[i+1].Text] = n
			}
		}
	}
	for i := 0; i < len(tokens); i++ {
		if tokens[i].Text == "setGlobalPrefix" && i+1 < len(tokens) && tokens[i+1].Kind == TokLParen {
			if i+2 < len(tokens) && tokens[i+2].Kind == TokString {
				if value, ok := ParseStringLiteral(tokens[i+2].Text); ok {
					info.GlobalPrefix = strings.Trim(value, "/")
				}
			}
		}
		if tokens[i].Text == "enableVersioning" && i+1 < len(tokens) && tokens[i+1].Kind == TokLParen {
			info.Versioning.Enabled = true
			closeParen := matchingToken(tokens, i+1, TokLParen, TokRParen)
			if objStart := findTokenKindInRange(tokens, i+2, closeParen, TokLBrace); objStart >= 0 {
				if objEnd := matchingToken(tokens, objStart, TokLBrace, TokRBrace); objEnd > objStart && (closeParen < 0 || objEnd < closeParen) {
					raw := string(src[tokens[objStart].start:tokens[objEnd].end])
					opts := ParseObjectLiteral(raw)
					info.Versioning.Type = enumValue(opts["type"])
					if info.Versioning.Type == "" {
						info.Versioning.Type = "URI"
					}
					if strings.TrimSpace(opts["prefix"]) == "false" {
						info.Versioning.Prefix = ""
					} else if v, ok := ParseStringLiteral(opts["prefix"]); ok {
						info.Versioning.Prefix = v
					} else {
						info.Versioning.Prefix = "v"
					}
					if v, ok := ParseStringLiteral(opts["defaultVersion"]); ok {
						info.Versioning.DefaultVersion = v
					} else if values, ok := ParseStringArray(opts["defaultVersion"]); ok && len(values) > 0 {
						info.Versioning.DefaultVersion = values[0]
					}
				}
			} else {
				info.Versioning.Type = "URI"
				info.Versioning.Prefix = "v"
			}
		}
		if tokens[i].Text == "listen" && i+1 < len(tokens) && tokens[i+1].Kind == TokLParen {
			if close := matchingToken(tokens, i+1, TokLParen, TokRParen); close > i+2 {
				if port, ok := resolveListenPort(tokens, i+2, close, ports); ok {
					info.Port = port
				}
			}
		}
	}
}

func findTokenKindInRange(tokens []Token, start, end int, kind TokenKind) int {
	if end < 0 || end > len(tokens) {
		end = len(tokens)
	}
	for i := start; i < end && tokens[i].Kind != TokEOF; i++ {
		if tokens[i].Kind == kind {
			return i
		}
	}
	return -1
}
func matchingToken(tokens []Token, start int, open, close TokenKind) int {
	depth := 0
	for i := start; i < len(tokens); i++ {
		if tokens[i].Kind == open {
			depth++
		}
		if tokens[i].Kind == close {
			depth--
			if depth == 0 {
				return i
			}
		}
		if tokens[i].Kind == TokEOF {
			break
		}
	}
	return -1
}

func enumValue(raw string) string {
	raw = strings.TrimSpace(raw)
	if v, ok := ParseStringLiteral(raw); ok {
		return v
	}
	if dot := strings.LastIndex(raw, "."); dot >= 0 {
		return strings.TrimSpace(raw[dot+1:])
	}
	return raw
}

func resolveListenPort(tokens []Token, start, end int, ports map[string]int) (int, bool) {
	// A named constant may be passed directly, or inside a standard environment fallback.
	for i := start; i < end; i++ {
		if tokens[i].Kind == TokIdent {
			if n, ok := ports[tokens[i].Text]; ok && tokens[i].Text != "process" && tokens[i].Text != "env" && tokens[i].Text != "PORT" && tokens[i].Text != "Number" {
				return n, true
			}
		}
	}
	if n, ok := numericToken(tokens, start); ok {
		return n, true
	}
	// In ?? and || expressions the final numeric literal is the fallback.
	fallback := -1
	for i := start; i < end; i++ {
		if tokens[i].Kind == TokNumber {
			if n, e := strconv.Atoi(tokens[i].Text); e == nil {
				fallback = n
			}
		}
	}
	if fallback >= 0 {
		return fallback, true
	}
	return 0, false
}
func numericToken(tokens []Token, i int) (int, bool) {
	if i >= 0 && i < len(tokens) && tokens[i].Kind == TokNumber {
		n, e := strconv.Atoi(tokens[i].Text)
		return n, e == nil
	}
	return 0, false
}
