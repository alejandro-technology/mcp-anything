package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// SyncDiff describe de forma determinista los cambios detectados al sincronizar
// un IR recién descubierto contra un IR existente previamente curado.
type SyncDiff struct {
	Added                 []string `json:"added"`
	Updated               []string `json:"updated"`
	Removed               []string `json:"removed"`
	PreservedCurated      []string `json:"preservedCurated"`
	PreservedInstructions bool     `json:"preservedInstructions"`
}

// HasChanges indica si hay herramientas añadidas, actualizadas o eliminadas.
func (d SyncDiff) HasChanges() bool {
	return len(d.Added) > 0 || len(d.Updated) > 0 || len(d.Removed) > 0
}

// MergeIR fusiona el IR recién descubierto (discovered) sobre un IR existente
// (existing), actualizando contratos estructurales (rutas, schemas, bindings,
// auth) mientras preserva curaciones humanas/de agente (descriptionSource ==
// "curated", instructionsSource == "curated", summary/annotations curadas y
// envVars personalizados).
func MergeIR(existing, discovered *shared.IR) (*shared.IR, SyncDiff) {
	diff := SyncDiff{
		Added:            []string{},
		Updated:          []string{},
		Removed:          []string{},
		PreservedCurated: []string{},
	}

	merged := &shared.IR{
		IRVersion:   discovered.IRVersion,
		GeneratedAt: discovered.GeneratedAt,
		Source:      discovered.Source,
		API:         discovered.API,
		Auth:        mergeAuthSchemes(existing.Auth, discovered.Auth),
		Tools:       make([]shared.ToolSpec, 0, len(discovered.Tools)),
		Warnings:    append(shared.Diagnostics{}, discovered.Warnings...),
	}

	// Preservar identidad y curaciones de API.
	if existing.API.Name != "" {
		merged.API.Name = existing.API.Name
	}
	if existing.API.InstructionsSource == shared.InstructionsCurated && strings.TrimSpace(existing.API.Instructions) != "" {
		merged.API.Instructions = existing.API.Instructions
		merged.API.InstructionsSource = shared.InstructionsCurated
		diff.PreservedInstructions = true
		if strings.TrimSpace(existing.API.Title) != "" {
			merged.API.Title = existing.API.Title
		}
		if strings.TrimSpace(existing.API.Description) != "" {
			merged.API.Description = existing.API.Description
		}
		if strings.TrimSpace(existing.API.WebsiteURL) != "" {
			merged.API.WebsiteURL = existing.API.WebsiteURL
		}
	}

	existingByName := make(map[string]int, len(existing.Tools))
	existingByEndpoint := make(map[string]int, len(existing.Tools))
	for i, t := range existing.Tools {
		existingByName[t.Name] = i
		epKey := endpointKey(t.HTTP.Method, t.HTTP.Path)
		if _, exists := existingByEndpoint[epKey]; !exists {
			existingByEndpoint[epKey] = i
		}
	}

	matchedExisting := make(map[int]bool, len(existing.Tools))
	usedMergedNames := make(map[string]bool, len(discovered.Tools))

	for _, fresh := range discovered.Tools {
		matchIdx := -1
		matchedByEndpoint := false

		if idx, ok := existingByName[fresh.Name]; ok && !matchedExisting[idx] {
			matchIdx = idx
		} else if idx, ok := existingByEndpoint[endpointKey(fresh.HTTP.Method, fresh.HTTP.Path)]; ok && !matchedExisting[idx] {
			matchIdx = idx
			matchedByEndpoint = true
		}

		if matchIdx < 0 {
			usedMergedNames[fresh.Name] = true
			merged.Tools = append(merged.Tools, fresh)
			diff.Added = append(diff.Added, fresh.Name)
			continue
		}

		matchedExisting[matchIdx] = true
		prev := existing.Tools[matchIdx]
		out := fresh

		// Si fue emparejado por (method, path) y estaba curado con otro nombre libre, mantener el nombre curado.
		if matchedByEndpoint && prev.DescriptionSource == shared.DescriptionCurated && !usedMergedNames[prev.Name] {
			out.Name = prev.Name
		}
		usedMergedNames[out.Name] = true

		if prev.DescriptionSource == shared.DescriptionCurated {
			out.Description = prev.Description
			out.DescriptionSource = shared.DescriptionCurated
			if strings.TrimSpace(prev.Summary) != "" {
				out.Summary = prev.Summary
			}
			out.Annotations = prev.Annotations
			diff.PreservedCurated = append(diff.PreservedCurated, out.Name)
		} else if prev.HTTP.Method == out.HTTP.Method && prev.Annotations != InferAnnotations(prev.HTTP.Method) {
			// Preservar anotaciones ajustadas manualmente si el método HTTP no cambió.
			out.Annotations = prev.Annotations
		}

		if !toolsEqual(prev, out) {
			diff.Updated = append(diff.Updated, out.Name)
		}
		merged.Tools = append(merged.Tools, out)
	}

	for i, prev := range existing.Tools {
		if !matchedExisting[i] {
			diff.Removed = append(diff.Removed, prev.Name)
		}
	}

	sort.Strings(diff.Added)
	sort.Strings(diff.Updated)
	sort.Strings(diff.Removed)
	sort.Strings(diff.PreservedCurated)
	return merged, diff
}

func mergeAuthSchemes(existing, discovered []shared.AuthScheme) []shared.AuthScheme {
	if len(discovered) == 0 {
		return nil
	}
	prevByID := make(map[string]shared.AuthScheme, len(existing))
	for _, a := range existing {
		prevByID[a.ID] = a
	}
	out := make([]shared.AuthScheme, len(discovered))
	for i, a := range discovered {
		if prev, ok := prevByID[a.ID]; ok && prev.EnvVar != "" {
			a.EnvVar = prev.EnvVar
		}
		out[i] = a
	}
	return out
}

func endpointKey(method shared.HTTPMethod, path string) string {
	return fmt.Sprintf("%s %s", method, path)
}

func toolsEqual(a, b shared.ToolSpec) bool {
	ab, errA := json.Marshal(a)
	bb, errB := json.Marshal(b)
	if errA != nil || errB != nil {
		return false
	}
	return bytes.Equal(ab, bb)
}
