package setup

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/alejandro-technology/mcp-anything/skills"
)

// SkillOptions configura la instalación de la skill oficial embebida.
type SkillOptions struct {
	Client       Client // vacío = estándar multi-agente (.agents/skills/mcp-anything/SKILL.md)
	Scope        Scope  // local | global (default: local)
	OverridePath string
	DryRun       bool
	Env          Env
}

// SkillResult describe el resultado de instalar la skill oficial.
type SkillResult struct {
	Client Client `json:"client,omitempty"`
	Scope  Scope  `json:"scope"`
	Path   string `json:"path"`
	Status string `json:"status"` // created | updated | unchanged | would_create | would_update
	DryRun bool   `json:"dryRun"`
	Bytes  int    `json:"bytes"`
}

// InstallSkill escribe la skill oficial embebida en la ubicación local o global.
func InstallSkill(opts SkillOptions) (SkillResult, error) {
	scope := opts.Scope
	if scope == "" {
		scope = ScopeLocal
	}
	targetPath, err := ResolveSkillPath(opts.Client, scope, opts.OverridePath, opts.Env)
	if err != nil {
		return SkillResult{}, err
	}

	content := skills.OfficialSkillMarkdown
	existing, readErr := os.ReadFile(targetPath)
	existed := readErr == nil
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return SkillResult{}, fmt.Errorf("no se pudo leer %s: %w", targetPath, readErr)
	}

	if existed && bytes.Equal(existing, content) {
		return SkillResult{
			Client: opts.Client,
			Scope:  scope,
			Path:   targetPath,
			Status: "unchanged",
			DryRun: opts.DryRun,
			Bytes:  len(content),
		}, nil
	}

	status := "created"
	if existed {
		status = "updated"
	}
	if opts.DryRun {
		if existed {
			status = "would_update"
		} else {
			status = "would_create"
		}
		return SkillResult{
			Client: opts.Client,
			Scope:  scope,
			Path:   targetPath,
			Status: status,
			DryRun: true,
			Bytes:  len(content),
		}, nil
	}

	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return SkillResult{}, fmt.Errorf("no se pudo crear el directorio %s: %w", filepath.Dir(targetPath), err)
	}
	if err := os.WriteFile(targetPath, content, 0o644); err != nil {
		return SkillResult{}, fmt.Errorf("no se pudo escribir %s: %w", targetPath, err)
	}

	return SkillResult{
		Client: opts.Client,
		Scope:  scope,
		Path:   targetPath,
		Status: status,
		DryRun: false,
		Bytes:  len(content),
	}, nil
}
