package typescript

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/alejandro-technology/mcp-anything/internal/generation/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// reservedConfigEnv son variables que el propio proyecto generado usa para su configuración;
// un AuthScheme no puede reutilizarlas.
var reservedConfigEnv = map[string]bool{
	"API_BASE_URL": true, "API_TIMEOUT_MS": true, "MCP_TRANSPORT": true, "MCP_HOST": true, "MCP_PORT": true,
}

var pathPlaceholder = regexp.MustCompile(`\{([^{}/]+)\}`)

// sdkReservedToolNames son nombres de tool que el SDK MCP no puede registrar: guarda las tools
// en un objeto plano (`this._registeredTools = {}`) y "constructor" resuelve a Object.prototype.
var sdkReservedToolNames = map[string]bool{"constructor": true}

// project es el modelo de vista de todo el proyecto. Las plantillas solo interpolan estos campos;
// toda la lógica de traducción vive aquí y en zod_mapper.go.
type project struct {
	Name               string
	Title              string
	Version            string
	Description        string
	BaseURL            string
	WebsiteURL         string
	SourceLocation     string
	InstructionsSource string
	InstructionLines   []string
	Transport          domain.TransportMode
	HasStdio           bool
	HasHTTP            bool
	HasTransportEnv    bool
	Auth               []authModel
	AuthEnvVars        []string
	Groups             []groupModel
	ToolCount          int
	ModulesList        string
	RunBlock           string
}

type authModel struct {
	ID         string
	Type       string
	In         string
	ParamName  string
	Scheme     string
	EnvVar     string
	Describe   string
	UsedByText string
	// EnvFirst marca la primera aparición de EnvVar: solo esa entrada emite la línea de .env.example.
	EnvFirst bool
}

type groupModel struct {
	Slug         string
	Pascal       string
	Var          string
	ToolNamesLit string
	Tools        []toolModel
}

type toolModel struct {
	Name          string
	Method        string // nombre del método en use-cases / repositorio / tools
	SchemaVar     string
	InputType     string
	Param         string // "input" si la tool consume su entrada; "_input" si no
	Summary       string
	HasSummary    bool
	Description   string
	SchemaExpr    string
	RequestFields string
	ReadOnly      bool
	Destructive   bool
	Idempotent    bool
	OpenWorld     bool
	HTTPMethod    string
	HTTPPath      string
}

// buildProject valida la combinación IR + opciones y construye el modelo de vista.
func buildProject(ir *shared.IR, opts domain.GenerateOptions) (*project, error) {
	api := ir.API
	p := &project{
		Name:               api.Name,
		Title:              api.Title,
		Version:            api.Version,
		Description:        api.Description,
		BaseURL:            api.BaseURL,
		WebsiteURL:         api.WebsiteURL,
		SourceLocation:     ir.Source.Location,
		InstructionsSource: string(api.InstructionsSource),
		InstructionLines:   splitLines(api.Instructions),
		Transport:          opts.Transport,
		HasStdio:           opts.Transport.IncludesStdio(),
		HasHTTP:            opts.Transport.IncludesHTTP(),
		HasTransportEnv:    opts.Transport == domain.TransportBoth,
		ToolCount:          len(ir.Tools),
	}

	if err := p.buildAuth(ir); err != nil {
		return nil, err
	}
	if err := p.buildGroups(ir); err != nil {
		return nil, err
	}
	p.ModulesList = joinGroupVars(p.Groups)
	p.RunBlock = runBlock(p)
	return p, nil
}

func (p *project) buildAuth(ir *shared.IR) error {
	usedBy := map[string][]string{}
	for _, t := range ir.Tools {
		for _, id := range t.AuthIDs {
			usedBy[id] = append(usedBy[id], t.Name)
		}
	}
	seenEnv := map[string]bool{}
	for _, a := range ir.Auth {
		if reservedConfigEnv[a.EnvVar] {
			return shared.NewErr(shared.KindGeneration, "generation.auth",
				"la variable de auth %q colisiona con la configuración del proyecto", a.EnvVar)
		}
		m := authModel{
			ID:        a.ID,
			Type:      string(a.Type),
			In:        string(a.In),
			ParamName: a.ParamName,
			Scheme:    a.Scheme,
			EnvVar:    a.EnvVar,
			Describe:  describeAuth(a),
		}
		if names := usedBy[a.ID]; len(names) > 0 {
			m.UsedByText = strings.Join(names, ", ")
		} else {
			m.UsedByText = "ninguna tool"
		}
		m.EnvFirst = !seenEnv[a.EnvVar]
		p.Auth = append(p.Auth, m)
		if m.EnvFirst {
			seenEnv[a.EnvVar] = true
			p.AuthEnvVars = append(p.AuthEnvVars, a.EnvVar)
		}
	}
	return nil
}

func describeAuth(a shared.AuthScheme) string {
	if a.In != "" && a.ParamName != "" {
		return fmt.Sprintf("%s en %s %q", a.Type, a.In, a.ParamName)
	}
	return string(a.Type)
}

func (p *project) buildGroups(ir *shared.IR) error {
	pascalOwner := map[string]string{}
	for _, slug := range ir.Groups() {
		pascal := PascalCase(slug)
		if pascal == "" {
			return shared.NewErr(shared.KindGeneration, "generation.groups", "el grupo %q no produce un identificador válido", slug)
		}
		if owner, taken := pascalOwner[pascal]; taken {
			return shared.NewErr(shared.KindGeneration, "generation.groups",
				"los grupos %q y %q producen el mismo nombre de clase %s", owner, slug, pascal)
		}
		pascalOwner[pascal] = slug

		g := groupModel{
			Slug:   slug,
			Pascal: pascal,
			Var:    lowerFirst(pascal) + "Module",
		}
		methods := map[string]string{}
		toolNames := make([]string, 0)
		for _, t := range ir.ToolsByGroup(slug) {
			if sdkReservedToolNames[t.Name] {
				return shared.NewErr(shared.KindGeneration, "generation.tools",
					"el nombre de tool %q no es registrable en @modelcontextprotocol/sdk (colisiona con Object.prototype); renómbrala en la spec", t.Name)
			}
			tm, err := buildTool(t)
			if err != nil {
				return err
			}
			if owner, dup := methods[tm.Method]; dup {
				return shared.NewErr(shared.KindGeneration, "generation.tools",
					"las tools %q y %q producen el mismo método %s en el grupo %q", owner, t.Name, tm.Method, slug)
			}
			methods[tm.Method] = t.Name
			g.Tools = append(g.Tools, tm)
			toolNames = append(toolNames, JSString(t.Name))
		}
		g.ToolNamesLit = strings.Join(toolNames, ", ")
		p.Groups = append(p.Groups, g)
	}
	return nil
}

func buildTool(t shared.ToolSpec) (toolModel, error) {
	method := methodName(t.Name)
	schemaExpr, err := ZodInputSchema(&t.InputSchema)
	if err != nil {
		return toolModel{}, fmt.Errorf("tool %q: %w", t.Name, err)
	}
	reqFields, err := requestFields(t)
	if err != nil {
		return toolModel{}, fmt.Errorf("tool %q: %w", t.Name, err)
	}

	param := "_input"
	if len(t.ParamBindings) > 0 {
		param = "input"
	}
	return toolModel{
		Name:          t.Name,
		Method:        method,
		SchemaVar:     SafeIdentifier(method + "Schema"),
		InputType:     upperFirst(method) + "Input",
		Param:         param,
		Summary:       t.Summary,
		HasSummary:    strings.TrimSpace(t.Summary) != "",
		Description:   t.Description,
		SchemaExpr:    schemaExpr,
		RequestFields: reqFields,
		ReadOnly:      t.Annotations.ReadOnlyHint,
		Destructive:   t.Annotations.DestructiveHint,
		Idempotent:    t.Annotations.IdempotentHint,
		OpenWorld:     t.Annotations.OpenWorldHint,
		HTTPMethod:    string(t.HTTP.Method),
		HTTPPath:      t.HTTP.Path,
	}, nil
}

// requestFields emite las líneas del objeto `request({...})` del repositorio HTTP,
// indentadas a 6 espacios (dentro de `const res = await this.http.request({`).
func requestFields(t shared.ToolSpec) (string, error) {
	const indent = "      "
	var lines []string
	add := func(key, value string) {
		lines = append(lines, indent+key+": "+value+",")
	}

	add("method", JSString(string(t.HTTP.Method)))

	pathExpr, err := pathExpression(t)
	if err != nil {
		return "", err
	}
	add("path", pathExpr)

	if q := bindingEntries(t, shared.ParamInQuery); q != "" {
		add("query", q)
	}
	if h := bindingEntries(t, shared.ParamInHeader); h != "" {
		add("headers", h)
	}
	if body, ok := t.BodyBinding(); ok {
		add("body", MemberAccess("input", body.ArgName))
	}
	if t.HTTP.ContentType != "" {
		add("contentType", JSString(t.HTTP.ContentType))
	}
	if t.HTTP.Accept != "" {
		add("accept", JSString(t.HTTP.Accept))
	}
	if len(t.AuthIDs) > 0 {
		ids := make([]string, len(t.AuthIDs))
		for i, id := range t.AuthIDs {
			ids[i] = JSString(id)
		}
		add("auth", "["+strings.Join(ids, ", ")+"]")
	}
	return strings.Join(lines, "\n"), nil
}

// bindingEntries devuelve `{ wire: input.arg, ... }` para los bindings de una ubicación, o "".
func bindingEntries(t shared.ToolSpec, loc shared.ParamLocation) string {
	var entries []string
	for _, b := range t.ParamBindings {
		if b.In != loc {
			continue
		}
		entries = append(entries, PropKey(b.WireName)+": "+MemberAccess("input", b.ArgName))
	}
	if len(entries) == 0 {
		return ""
	}
	return "{ " + strings.Join(entries, ", ") + " }"
}

// pathExpression interpola los parámetros de ruta con encodeURIComponent(String(...)).
func pathExpression(t shared.ToolSpec) (string, error) {
	argByWire := map[string]string{}
	for _, b := range t.ParamBindings {
		if b.In == shared.ParamInPath {
			argByWire[b.WireName] = b.ArgName
		}
	}

	matches := pathPlaceholder.FindAllStringSubmatchIndex(t.HTTP.Path, -1)
	if len(matches) == 0 {
		return JSString(t.HTTP.Path), nil
	}

	var b strings.Builder
	b.WriteByte('`')
	last := 0
	for _, m := range matches {
		b.WriteString(TemplateLiteralText(t.HTTP.Path[last:m[0]]))
		wire := t.HTTP.Path[m[2]:m[3]]
		arg, ok := argByWire[wire]
		if !ok {
			return "", fmt.Errorf("el placeholder {%s} de %q no tiene binding in: path", wire, t.HTTP.Path)
		}
		b.WriteString("${encodeURIComponent(String(" + MemberAccess("input", arg) + "))}")
		last = m[1]
	}
	b.WriteString(TemplateLiteralText(t.HTTP.Path[last:]))
	b.WriteByte('`')
	return b.String(), nil
}

// runBlock genera el cuerpo final de main() según los transportes incluidos.
func runBlock(p *project) string {
	var lines []string
	httpRun := func(indent string) []string {
		return []string{
			indent + "const running = await startHttpServer(buildServer, {",
			indent + "  host: config.mcpHost,",
			indent + "  port: config.mcpPort,",
			indent + "});",
			indent + "const shutdown = () => {",
			indent + "  void running.close().finally(() => process.exit(0));",
			indent + "};",
			indent + "process.once('SIGINT', shutdown);",
			indent + "process.once('SIGTERM', shutdown);",
		}
	}

	switch {
	case p.HasHTTP && p.HasStdio:
		lines = append(lines, "  if (config.mcpTransport === 'http') {")
		lines = append(lines, httpRun("    ")...)
		lines = append(lines, "    return;", "  }", "", "  await startStdioServer(buildServer);")
	case p.HasHTTP:
		lines = append(lines, httpRun("  ")...)
	default:
		lines = append(lines, "  await startStdioServer(buildServer);")
	}
	return strings.Join(lines, "\n")
}

func joinGroupVars(groups []groupModel) string {
	vars := make([]string, len(groups))
	for i, g := range groups {
		vars[i] = g.Var
	}
	return strings.Join(vars, ", ")
}

func splitLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
