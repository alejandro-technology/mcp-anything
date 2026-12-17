// Package skills expone la skill oficial de mcp-anything embebida en el binario.
package skills

import _ "embed"

// OfficialSkillMarkdown contiene el contenido completo de skills/mcp-anything/SKILL.md.
//
//go:embed mcp-anything/SKILL.md
var OfficialSkillMarkdown []byte
