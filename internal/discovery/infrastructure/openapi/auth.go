package openapi

import (
	"fmt"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// authSchemes traduce components.securitySchemes (OAS3) o securityDefinitions
// (Swagger 2) en esquemas AuthScheme del IR.
//
// Devuelve además la tabla nombreDeSpec -> idDeIR para resolver los `security`
// de cada operación. oauth2 y openIdConnect se degradan a bearer: el MCP generado
// no implementa flujos de consentimiento, solo envía credenciales desde env.
func (c *specCtx) authSchemes(doc map[string]any, apiName string) (map[string]string, []shared.AuthScheme) {
	var defs map[string]any
	if c.format == shared.SpecSwagger20 {
		defs = mapAt(doc, "securityDefinitions")
	} else {
		defs = mapAt(mapAt(doc, "components"), "securitySchemes")
	}
	byName := map[string]string{}
	var out []shared.AuthScheme
	if len(defs) == 0 {
		return byName, out
	}

	usedEnv := map[string]bool{}
	usedID := map[string]bool{}

	for _, name := range sortedKeys(defs) {
		scheme, ok := asMap(defs[name])
		if !ok {
			c.warn(shared.CodeInvalidValue, "/securitySchemes/"+name, "definición de auth no objeto: ignorada")
			continue
		}
		id := uniqueName(snakeCase(name), usedID, "auth")
		auth, why, keep := c.authScheme(name, scheme, apiName, usedEnv)
		if !keep {
			c.warn(shared.CodeUnsupportedType, "/securitySchemes/"+name, "esquema de auth %q no soportado: %s", name, why)
			continue
		}
		auth.ID = id
		usedEnv[auth.EnvVar] = true
		byName[name] = id
		out = append(out, auth)
	}
	return byName, out
}

func (c *specCtx) authScheme(name string, scheme map[string]any, apiName string, usedEnv map[string]bool) (shared.AuthScheme, string, bool) {
	envVar := c.envVar(apiName, name, usedEnv)
	kind := strings.ToLower(stringAt(scheme, "type"))

	switch kind {
	case "http":
		switch sub := strings.ToLower(stringAt(scheme, "scheme")); sub {
		case "bearer":
			return shared.AuthScheme{Type: shared.AuthBearer, EnvVar: envVar, Scheme: "bearer"}, "", true
		case "basic":
			return shared.AuthScheme{Type: shared.AuthBasic, EnvVar: envVar, Scheme: "basic"}, "", true
		default:
			return shared.AuthScheme{}, fmt.Sprintf("http scheme %q", sub), false
		}
	case "apikey":
		param := strings.TrimSpace(stringAt(scheme, "name"))
		if param == "" {
			return shared.AuthScheme{}, "apiKey sin name", false
		}
		switch in := strings.ToLower(stringAt(scheme, "in")); in {
		case "header":
			if !shared.HeaderTokenPattern.MatchString(param) {
				return shared.AuthScheme{}, fmt.Sprintf("nombre de header %q inválido", param), false
			}
			return shared.AuthScheme{Type: shared.AuthAPIKey, In: shared.AuthInHeader, ParamName: param, EnvVar: envVar}, "", true
		case "query":
			return shared.AuthScheme{Type: shared.AuthAPIKey, In: shared.AuthInQuery, ParamName: param, EnvVar: envVar}, "", true
		default:
			return shared.AuthScheme{}, fmt.Sprintf("apiKey in %q (solo header|query)", in), false
		}
	case "oauth2", "openidconnect":
		s := shared.AuthScheme{Type: shared.AuthBearer, EnvVar: envVar, Scheme: "bearer"}
		c.warn(shared.CodeUnsupportedType, "/securitySchemes/"+name,
			"%s degradado a bearer: el access token debe obtenerse fuera del MCP", kind)
		return s, "", true
	case "basic":
		// Swagger 2 declara `type: basic` sin subcampo scheme.
		return shared.AuthScheme{Type: shared.AuthBasic, EnvVar: envVar, Scheme: "basic"}, "", true
	default:
		return shared.AuthScheme{}, fmt.Sprintf("type %q", kind), false
	}
}

// envVar deriva un nombre SCREAMING_SNAKE_CASE único a partir de la API y el
// esquema declarado, recortando la palabra que ambos repiten (petstore +
// petstore_auth -> PETSTORE_AUTH, no PETSTORE_PETSTORE_AUTH).
func (c *specCtx) envVar(apiName, scheme string, used map[string]bool) string {
	apiWords := splitWords(apiName)
	schemeWords := splitWords(scheme)
	for len(schemeWords) > 1 && len(apiWords) > 0 && schemeWords[0] == apiWords[len(apiWords)-1] {
		schemeWords = schemeWords[1:]
	}
	joined := append(append([]string{}, apiWords...), schemeWords...)
	base := strings.ToUpper(strings.Join(joined, "_"))
	if base == "" || !shared.EnvVarPattern.MatchString(base) {
		base = "API_" + strings.ToUpper(snakeCase(scheme))
	}
	if len(base) > 64 {
		base = truncateUnderscore(base, 64)
	}
	if !shared.EnvVarPattern.MatchString(base) || base == "API_" {
		base = "MCP_API_KEY"
	}
	candidate := base
	for i := 2; used[candidate]; i++ {
		candidate = truncateUnderscore(base, 60) + "_" + itoa(i)
	}
	return candidate
}

func truncateUnderscore(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return strings.TrimRight(s[:max], "_")
}

// uniqueName evita colisiones de id ante nombres que normalizan igual.
func uniqueName(base string, used map[string]bool, fallback string) string {
	if base == "" {
		base = fallback
	}
	candidate := base
	for i := 2; used[candidate]; i++ {
		candidate = base + "_" + itoa(i)
	}
	used[candidate] = true
	return candidate
}

// operationAuthIDs lista los authIds aplicables a una operación.
//
// `security: []` explícito marca la operación como pública; la ausencia de
// `security` hereda la lista global del documento. Varias alternativas
// ([{a},{b}]) se aplanan a la unión, porque el IR no modela OR de credenciales.
func (c *specCtx) operationAuthIDs(op map[string]any, doc map[string]any, byName map[string]string, where string) []string {
	raw, declared := op["security"]
	requirements, isList := asSlice(raw)
	if !declared || !isList {
		raw, declared = doc["security"]
		requirements, isList = asSlice(raw)
		if !declared || !isList {
			return []string{}
		}
	}
	if len(requirements) == 0 {
		return []string{}
	}
	if len(requirements) > 1 {
		c.warn(shared.CodeUnsupportedType, where+"/security",
			"%d alternativas de seguridad aplanadas a la unión: el cliente enviará todas las credenciales", len(requirements))
	}

	var ids []string
	seen := map[string]bool{}
	for _, entry := range requirements {
		req, ok := asMap(entry)
		if !ok {
			continue
		}
		for _, name := range sortedKeys(req) {
			id, known := byName[name]
			if !known {
				c.warn(shared.CodeUnknownReference, where+"/security",
					"esquema de seguridad %q no está definido en la spec: ignorado", name)
				continue
			}
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids
}
