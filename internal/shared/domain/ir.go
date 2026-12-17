// Package domain contiene el núcleo transversal de Mcp-Anything: las entidades
// del IR canónico (mcp-anything.ir.json, versión 1.0), sus reglas de validación,
// los diagnósticos estructurados y los errores tipados del dominio.
//
// Este paquete no depende de ninguna otra capa ni de librerías externas
// (solo librería estándar). Especificación: docs/03-modelo-de-datos.md.
package domain

import (
	"encoding/json"
	"time"
)

// IRVersion es la versión del esquema IR que este binario produce y acepta.
const IRVersion = "1.0"

// IR es el Intermediate Representation canónico que desacopla ingestors y generadores.
type IR struct {
	IRVersion   string       `json:"irVersion"`
	GeneratedAt string       `json:"generatedAt"` // ISO-8601 / RFC 3339
	Source      SourceInfo   `json:"source"`
	API         APIInfo      `json:"api"`
	Auth        []AuthScheme `json:"auth,omitempty"`
	Tools       []ToolSpec   `json:"tools"`
	Warnings    Diagnostics  `json:"warnings"`
}

// New crea un IR vacío con la versión actual y la marca temporal indicada (UTC).
// El reloj se inyecta para mantener el dominio determinista y testeable.
func New(source SourceInfo, api APIInfo, generatedAt time.Time) *IR {
	return &IR{
		IRVersion:   IRVersion,
		GeneratedAt: generatedAt.UTC().Format(time.RFC3339),
		Source:      source,
		API:         api,
		Tools:       []ToolSpec{},
		Warnings:    Diagnostics{},
	}
}

// AddWarning anexa un diagnóstico no bloqueante al IR.
func (ir *IR) AddWarning(d Diagnostic) { ir.Warnings = append(ir.Warnings, d) }

// FindAuth devuelve el esquema de auth con el id indicado.
func (ir *IR) FindAuth(id string) (AuthScheme, bool) {
	for _, a := range ir.Auth {
		if a.ID == id {
			return a, true
		}
	}
	return AuthScheme{}, false
}

// Groups devuelve los grupos (módulos TS) en orden de primera aparición.
func (ir *IR) Groups() []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range ir.Tools {
		if !seen[t.Group] {
			seen[t.Group] = true
			out = append(out, t.Group)
		}
	}
	return out
}

// ToolsByGroup devuelve las tools pertenecientes a un grupo, en orden.
func (ir *IR) ToolsByGroup(group string) []ToolSpec {
	var out []ToolSpec
	for _, t := range ir.Tools {
		if t.Group == group {
			out = append(out, t)
		}
	}
	return out
}

// MarshalJSON garantiza que `tools` y `warnings` se serialicen como [] y no null.
func (ir IR) MarshalJSON() ([]byte, error) {
	type alias IR
	a := alias(ir)
	if a.Tools == nil {
		a.Tools = []ToolSpec{}
	}
	if a.Warnings == nil {
		a.Warnings = Diagnostics{}
	}
	return json.Marshal(a)
}

// ---------------------------------------------------------------------------
// SourceInfo
// ---------------------------------------------------------------------------

// SourceType identifica el tipo de fuente escaneada.
type SourceType string

const (
	SourceHTTPOpenAPI SourceType = "http-openapi"
	SourceFileOpenAPI SourceType = "file-openapi"
	SourceLocalNestJS SourceType = "local-nestjs"
	SourceLocal       SourceType = "local"
)

// Valid indica si el tipo de fuente es conocido.
func (s SourceType) Valid() bool {
	switch s {
	case SourceHTTPOpenAPI, SourceFileOpenAPI, SourceLocalNestJS, SourceLocal:
		return true
	}
	return false
}

// IsLocal indica si la fuente es análisis estático de código.
func (s SourceType) IsLocal() bool { return s == SourceLocalNestJS || s == SourceLocal }

// SpecFormat identifica el formato del contrato de origen.
type SpecFormat string

const (
	SpecOpenAPI30 SpecFormat = "openapi-3.0"
	SpecOpenAPI31 SpecFormat = "openapi-3.1"
	SpecSwagger20 SpecFormat = "swagger-2.0"
	SpecNestJSAST SpecFormat = "nestjs-ast"
	SpecTSAST     SpecFormat = "ts-ast"
	SpecGoAST     SpecFormat = "go-ast"
	SpecCSharpAST SpecFormat = "csharp-ast"
	SpecJavaAST   SpecFormat = "java-ast"
)

// Valid indica si el formato es conocido.
func (f SpecFormat) Valid() bool {
	switch f {
	case SpecOpenAPI30, SpecOpenAPI31, SpecSwagger20, SpecNestJSAST, SpecTSAST, SpecGoAST, SpecCSharpAST, SpecJavaAST:
		return true
	}
	return false
}

// IsAST indica si el formato proviene de análisis estático de código fuente local.
func (f SpecFormat) IsAST() bool {
	switch f {
	case SpecNestJSAST, SpecTSAST, SpecGoAST, SpecCSharpAST, SpecJavaAST:
		return true
	}
	return false
}

// SourceInfo describe el origen del IR.
type SourceInfo struct {
	Type       SourceType `json:"type"`
	Location   string     `json:"location"`
	SpecFormat SpecFormat `json:"specFormat"`
	// Framework se rellena en fuentes locales ("nestjs", "express", "fastify", "hono", "go-stdlib", "gin", "echo", "fiber", "chi", "aspnet", "spring", ...).
	Framework string `json:"framework,omitempty"`
}

// ---------------------------------------------------------------------------
// APIInfo
// ---------------------------------------------------------------------------

// InstructionsSource indica quién redactó api.instructions.
type InstructionsSource string

const (
	InstructionsSynthesized InstructionsSource = "synthesized"
	InstructionsCurated     InstructionsSource = "curated"
)

// Valid indica si el origen es conocido.
func (s InstructionsSource) Valid() bool {
	return s == InstructionsSynthesized || s == InstructionsCurated
}

// APIInfo mapea a new McpServer({ name, version, title, description, websiteUrl }, { instructions }).
type APIInfo struct {
	Name               string             `json:"name"` // kebab-case
	Title              string             `json:"title"`
	Version            string             `json:"version"`
	BaseURL            string             `json:"baseUrl"`
	Description        string             `json:"description"`
	WebsiteURL         string             `json:"websiteUrl,omitempty"`
	Instructions       string             `json:"instructions"`
	InstructionsSource InstructionsSource `json:"instructionsSource"`
}

// DefaultAPIVersion se usa cuando la fuente no declara versión.
const DefaultAPIVersion = "1.0.0"

// ---------------------------------------------------------------------------
// AuthScheme
// ---------------------------------------------------------------------------

// AuthType es el tipo de autenticación HTTP soportado por el cliente generado.
type AuthType string

const (
	AuthBearer       AuthType = "bearer"
	AuthAPIKey       AuthType = "apiKey"
	AuthBasic        AuthType = "basic"
	AuthCustomHeader AuthType = "customHeader"
)

// Valid indica si el tipo es conocido.
func (t AuthType) Valid() bool {
	switch t {
	case AuthBearer, AuthAPIKey, AuthBasic, AuthCustomHeader:
		return true
	}
	return false
}

// AuthLocation es la ubicación de la credencial.
type AuthLocation string

const (
	AuthInHeader AuthLocation = "header"
	AuthInQuery  AuthLocation = "query"
)

// Valid indica si la ubicación es conocida.
func (l AuthLocation) Valid() bool { return l == AuthInHeader || l == AuthInQuery }

// AuthScheme describe cómo el MCP generado envía credenciales leídas de variables de entorno.
type AuthScheme struct {
	ID        string       `json:"id"`
	Type      AuthType     `json:"type"`
	In        AuthLocation `json:"in,omitempty"`
	ParamName string       `json:"paramName,omitempty"`
	EnvVar    string       `json:"envVar"`
	Scheme    string       `json:"scheme,omitempty"`
}

// ---------------------------------------------------------------------------
// ToolSpec
// ---------------------------------------------------------------------------

// DescriptionSource indica el origen de la descripción de una tool.
type DescriptionSource string

const (
	DescriptionSpec        DescriptionSource = "spec"
	DescriptionJSDoc       DescriptionSource = "jsdoc"
	DescriptionSynthesized DescriptionSource = "synthesized"
	DescriptionCurated     DescriptionSource = "curated"
)

// Valid indica si el origen es conocido.
func (s DescriptionSource) Valid() bool {
	switch s {
	case DescriptionSpec, DescriptionJSDoc, DescriptionSynthesized, DescriptionCurated:
		return true
	}
	return false
}

// ToolSpec es una operación expuesta como tool MCP dentro del módulo src/modules/<group>/.
type ToolSpec struct {
	Name              string            `json:"name"`
	Group             string            `json:"group"`
	Summary           string            `json:"summary"`
	Description       string            `json:"description"`
	DescriptionSource DescriptionSource `json:"descriptionSource"`
	HTTP              HTTPBinding       `json:"http"`
	InputSchema       SchemaNode        `json:"inputSchema"`
	ParamBindings     []ParamBinding    `json:"paramBindings"`
	AuthIDs           []string          `json:"authIds"`
	Annotations       ToolAnnotations   `json:"annotations"`
	Deprecated        bool              `json:"deprecated"`
}

// MarshalJSON garantiza que `paramBindings` y `authIds` se serialicen como [] y no null.
func (t ToolSpec) MarshalJSON() ([]byte, error) {
	type alias ToolSpec
	a := alias(t)
	if a.ParamBindings == nil {
		a.ParamBindings = []ParamBinding{}
	}
	if a.AuthIDs == nil {
		a.AuthIDs = []string{}
	}
	return json.Marshal(a)
}

// BodyBinding devuelve el binding de body, si existe.
func (t ToolSpec) BodyBinding() (ParamBinding, bool) {
	for _, b := range t.ParamBindings {
		if b.In == ParamInBody {
			return b, true
		}
	}
	return ParamBinding{}, false
}

// HTTPMethod es un verbo HTTP soportado.
type HTTPMethod string

const (
	MethodGet     HTTPMethod = "GET"
	MethodPost    HTTPMethod = "POST"
	MethodPut     HTTPMethod = "PUT"
	MethodPatch   HTTPMethod = "PATCH"
	MethodDelete  HTTPMethod = "DELETE"
	MethodHead    HTTPMethod = "HEAD"
	MethodOptions HTTPMethod = "OPTIONS"
)

// Valid indica si el método es soportado.
func (m HTTPMethod) Valid() bool {
	switch m {
	case MethodGet, MethodPost, MethodPut, MethodPatch, MethodDelete, MethodHead, MethodOptions:
		return true
	}
	return false
}

// IsSafe indica si el método es de solo lectura (GET / HEAD / OPTIONS).
func (m HTTPMethod) IsSafe() bool {
	return m == MethodGet || m == MethodHead || m == MethodOptions
}

// Content types admitidos para el body.
const (
	ContentTypeNone           = ""
	ContentTypeJSON           = "application/json"
	ContentTypeMultipart      = "multipart/form-data"
	ContentTypeFormURLEncoded = "application/x-www-form-urlencoded"
)

// HTTPBinding contiene las instrucciones exactas para construir la petición HTTP.
type HTTPBinding struct {
	Method      HTTPMethod `json:"method"`
	Path        string     `json:"path"` // plantilla con llaves: /users/{id}
	ContentType string     `json:"contentType"`
	Accept      string     `json:"accept"`
}

// ParamLocation indica dónde viaja un argumento en la petición HTTP.
type ParamLocation string

const (
	ParamInPath   ParamLocation = "path"
	ParamInQuery  ParamLocation = "query"
	ParamInHeader ParamLocation = "header"
	ParamInBody   ParamLocation = "body"
)

// Valid indica si la ubicación es conocida.
func (l ParamLocation) Valid() bool {
	switch l {
	case ParamInPath, ParamInQuery, ParamInHeader, ParamInBody:
		return true
	}
	return false
}

// ParamBinding mapea una propiedad del inputSchema a su ubicación HTTP.
type ParamBinding struct {
	ArgName  string        `json:"argName"`
	In       ParamLocation `json:"in"`
	WireName string        `json:"wireName"` // vacío para in: body
}

// ToolAnnotations son los hints MCP estándar.
type ToolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

// ---------------------------------------------------------------------------
// SchemaNode
// ---------------------------------------------------------------------------

// SchemaType es el tipo de un SchemaNode (subconjunto portable de JSON Schema).
type SchemaType string

const (
	TypeString  SchemaType = "string"
	TypeNumber  SchemaType = "number"
	TypeInteger SchemaType = "integer"
	TypeBoolean SchemaType = "boolean"
	TypeArray   SchemaType = "array"
	TypeObject  SchemaType = "object"
	TypeAny     SchemaType = "any"
)

// Valid indica si el tipo es conocido.
func (t SchemaType) Valid() bool {
	switch t {
	case TypeString, TypeNumber, TypeInteger, TypeBoolean, TypeArray, TypeObject, TypeAny:
		return true
	}
	return false
}

// SchemaNode es la estructura recursiva usada para inputSchema y para emitir Zod.
//
// Properties es un map: encoding/json serializa las claves ordenadas, lo que
// hace la salida determinista.
type SchemaNode struct {
	Type                 SchemaType             `json:"type"`
	Description          string                 `json:"description,omitempty"`
	Format               string                 `json:"format,omitempty"`
	Enum                 []any                  `json:"enum,omitempty"`
	Nullable             bool                   `json:"nullable,omitempty"`
	Default              any                    `json:"default,omitempty"`
	MinLength            *int                   `json:"minLength,omitempty"`
	MaxLength            *int                   `json:"maxLength,omitempty"`
	Minimum              *float64               `json:"minimum,omitempty"`
	Maximum              *float64               `json:"maximum,omitempty"`
	Items                *SchemaNode            `json:"items,omitempty"`
	AnyOf                []*SchemaNode          `json:"anyOf,omitempty"`
	Properties           map[string]*SchemaNode `json:"properties,omitempty"`
	Required             []string               `json:"required,omitempty"`
	AdditionalProperties *bool                  `json:"additionalProperties,omitempty"`
}

// IsRequired indica si la propiedad figura en Required.
func (s *SchemaNode) IsRequired(prop string) bool {
	for _, r := range s.Required {
		if r == prop {
			return true
		}
	}
	return false
}

// Ptr es un helper genérico para rellenar campos opcionales (MinLength, Minimum...).
func Ptr[T any](v T) *T { return &v }
