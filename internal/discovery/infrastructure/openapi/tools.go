package openapi

import (
	"fmt"
	"regexp"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// methodOrder fija el orden de verbos dentro de un path: la salida del parser es
// determinista con independencia del orden de claves del documento.
var methodOrder = []shared.HTTPMethod{
	shared.MethodGet,
	shared.MethodPost,
	shared.MethodPut,
	shared.MethodPatch,
	shared.MethodDelete,
	shared.MethodHead,
	shared.MethodOptions,
}

// bodyStartDepth es la profundidad base desde la que se convierten schemas de
// request/param: deja margen por debajo de maxSchemaDepth.
const bodyStartDepth = 4

var (
	pathPlaceholder = regexp.MustCompile(`\{([^{}/]+)\}`)
	toolNameOK      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	groupNameOK     = regexp.MustCompile(`^[a-z][a-z0-9]*(?:[-_][a-z0-9]+)*$`)
)

// tools recorre paths ordenados y genera un ToolSpec por operación.
func (c *specCtx) tools(doc map[string]any, authByName map[string]string) []shared.ToolSpec {
	out := []shared.ToolSpec{}
	paths := mapAt(doc, "paths")
	if len(paths) == 0 {
		c.warn(shared.CodeNoTools, "/paths", "la spec no declara paths: el MCP no expondrá ninguna tool")
		return out
	}

	names := map[string]bool{}
	for _, path := range sortedKeys(paths) {
		pathItem := c.pathItem(paths, path)
		if len(pathItem) == 0 {
			continue
		}
		sharedParams := sliceAt(pathItem, "parameters")

		for _, method := range methodOrder {
			verb := strings.ToLower(string(method))
			op := mapAt(pathItem, verb)
			if op == nil {
				continue
			}
			if _, ok := op["$ref"]; ok {
				c.warn(shared.CodeUnresolvedRef, "/paths"+path+"/"+verb,
					"$ref en la operación no soportado: operación omitida")
				continue
			}
			out = append(out, c.tool(doc, path, method, op, sharedParams, authByName, names))
		}
	}
	return out
}

// pathItem resuelve un posible pathItem `$ref` local y fusiona (lo local manda).
func (c *specCtx) pathItem(paths map[string]any, path string) map[string]any {
	local, ok := asMap(paths[path])
	if !ok {
		if paths[path] != nil {
			c.warn(shared.CodeInvalidValue, "/paths/"+escapePointerSegment(path), "path item no objeto: ignorado")
		}
		return nil
	}
	ref := stringAt(local, "$ref")
	if ref == "" || !isLocalRef(ref) {
		return local
	}
	target, found := c.resolver.lookup(ref)
	if !found {
		c.warn(shared.CodeUnresolvedRef, "/paths/"+escapePointerSegment(path), "path item $ref %q no resuelto", ref)
		return local
	}
	base, ok := asMap(target)
	if !ok {
		return local
	}
	merged := make(map[string]any, len(base)+len(local))
	for k, v := range base {
		merged[k] = v
	}
	for k, v := range local {
		if k != "$ref" {
			merged[k] = v
		}
	}
	return merged
}

// tool construye un ToolSpec completo a partir de una operación.
func (c *specCtx) tool(doc map[string]any, path string, method shared.HTTPMethod, op map[string]any, sharedParams []any, authByName map[string]string, names map[string]bool) shared.ToolSpec {
	verb := strings.ToLower(string(method))
	opPath := "/paths/" + escapePointerSegment(path) + "/" + verb

	params := mergeParams(sharedParams, sliceAt(op, "parameters"), opPath, c)
	body, bodyArg := c.requestBody(doc, op, params, opPath)

	desc, summary, fromSpec := operationText(op, method, path)

	props := map[string]*shared.SchemaNode{}
	var (
		required []string
		bindings []shared.ParamBinding
	)
	usedArgs := map[string]bool{}
	usedWire := map[string]bool{}

	for _, p := range params {
		binding, isTransport := p.binding()
		if !isTransport {
			continue // body/formData/cookie se resuelven aparte
		}
		if !validWireName(binding, opPath, c) {
			continue
		}
		key := wireKey(binding)
		if usedWire[key] {
			c.warn(shared.CodeDuplicate, opPath+"/parameters",
				"parámetro %s %q duplicado tras normalizar: descartado", binding.In, binding.WireName)
			continue
		}
		arg := uniqueArg(p.argBase(), usedArgs, string(binding.In))
		node := c.schema(p.schemaNode(), bodyStartDepth, opPath+"/parameters/"+escapePointerSegment(p.name))
		if node.Description == "" && p.description != "" {
			node.Description = p.description
		}
		props[arg] = &node
		usedWire[key] = true
		if p.required || binding.In == shared.ParamInPath {
			required = append(required, arg)
		}
		bindings = append(bindings, withArg(binding, arg))
	}

	bindings, required = c.bindPathPlaceholders(path, bindings, props, required, usedArgs, usedWire, opPath)

	if body != nil {
		arg := uniqueArg(bodyArg, usedArgs, "body")
		node := c.schema(body.schema, bodyStartDepth, opPath+"/requestBody")
		if node.Description == "" && body.description != "" {
			node.Description = body.description
		}
		props[arg] = &node
		if body.required {
			required = append(required, arg)
		}
		bindings = append(bindings, shared.ParamBinding{ArgName: arg, In: shared.ParamInBody})
	}

	input := shared.SchemaNode{Type: shared.TypeObject, Properties: props, Required: dedupeStrings(required)}
	normalizeSchema(&input)

	return shared.ToolSpec{
		Name:              toolName(op, method, path, names),
		Group:             groupName(op, path),
		Summary:           summary,
		Description:       desc,
		DescriptionSource: descSource(fromSpec),
		HTTP: shared.HTTPBinding{
			Method:      method,
			Path:        path,
			ContentType: contentTypeFor(body),
			Accept:      acceptFor(c.format, doc, op),
		},
		InputSchema:   input,
		ParamBindings: bindings,
		AuthIDs:       c.operationAuthIDs(op, doc, authByName, opPath),
		Annotations:   annotations(method, op),
		Deprecated:    boolAt(op, "deprecated") || boolAt(op, "x-deprecated"),
	}
}

func descSource(fromSpec bool) shared.DescriptionSource {
	if fromSpec {
		return shared.DescriptionSpec
	}
	return shared.DescriptionSynthesized
}

// bindPathPlaceholders garantiza que todo {param} del path tenga binding in: path,
// sintetizando la propiedad cuando la spec no lo declaró (regla de Validate()).
func (c *specCtx) bindPathPlaceholders(
	path string,
	bindings []shared.ParamBinding,
	props map[string]*shared.SchemaNode,
	required []string,
	usedArgs, usedWire map[string]bool,
	opPath string,
) ([]shared.ParamBinding, []string) {
	bound := map[string]bool{}
	for _, b := range bindings {
		if b.In == shared.ParamInPath {
			bound[b.WireName] = true
		}
	}
	for _, m := range pathPlaceholder.FindAllStringSubmatch(path, -1) {
		name := m[1]
		key := "path:" + name
		if bound[name] || usedWire[key] {
			continue
		}
		arg := uniqueArg(snakeCase(name), usedArgs, "path")
		usedWire[key] = true
		node := shared.SchemaNode{
			Type:        shared.TypeString,
			Description: fmt.Sprintf("Path parameter %s.", name),
		}
		props[arg] = &node
		required = append(required, arg)
		bindings = append(bindings, shared.ParamBinding{ArgName: arg, In: shared.ParamInPath, WireName: name})
		c.warn(shared.CodePartialDTO, opPath+"/parameters",
			"el placeholder {%s} no está declarado en parameters: sintetizado como string obligatorio", name)
	}
	return bindings, required
}

// ---------------------------------------------------------------------------
// parámetros
// ---------------------------------------------------------------------------

type paramInfo struct {
	name        string
	in          string
	required    bool
	description string
	schema      any
	hasSchema   bool
}

// mergeParams combina los parameters del path item con los de la operación; la
// operación gana sobre (in, name) repetidos conservando la posición original.
func mergeParams(sharedParams, opParams []any, opPath string, c *specCtx) []paramInfo {
	var out []paramInfo
	index := map[string]int{}

	add := func(raw any) {
		node, ok := asMap(raw)
		if !ok {
			if raw != nil {
				c.warn(shared.CodeInvalidValue, opPath+"/parameters", "parámetro no objeto: ignorado")
			}
			return
		}
		if ref := stringAt(node, "$ref"); ref != "" {
			target, found := c.resolver.lookup(ref)
			m, isMap := asMap(target)
			if !found || !isLocalRef(ref) || !isMap {
				c.warn(shared.CodeUnresolvedRef, opPath+"/parameters", "$ref de parámetro %q no resuelto: ignorado", ref)
				return
			}
			node = m
		}
		p := c.param(node)
		if p == nil {
			return
		}
		key := p.in + ":" + strings.ToLower(p.name)
		if at, exists := index[key]; exists {
			out[at] = *p
			return
		}
		index[key] = len(out)
		out = append(out, *p)
	}

	for _, raw := range sharedParams {
		add(raw)
	}
	for _, raw := range opParams {
		add(raw)
	}
	return out
}

// param traduce un objeto Parameter del contrato a la forma interna.
func (c *specCtx) param(node map[string]any) *paramInfo {
	name := strings.TrimSpace(stringAt(node, "name"))
	in := strings.ToLower(stringAt(node, "in"))
	if name == "" || in == "" {
		c.warn(shared.CodeRequired, "/parameters", "parámetro sin name o in: ignorado")
		return nil
	}
	switch in {
	case "path", "query", "header", "body", "formdata":
	case "cookie":
		c.warn(shared.CodeUnsupportedType, "/parameters/"+name,
			"parámetro cookie no representable en el IR: ignorado")
		return nil
	default:
		c.warn(shared.CodeInvalidValue, "/parameters/"+name, "ubicación %q desconocida: parámetro ignorado", in)
		return nil
	}

	p := &paramInfo{
		name:        name,
		in:          in,
		required:    boolAt(node, "required"),
		description: strings.TrimSpace(stringAt(node, "description")),
	}
	if schema, present := node["schema"]; present {
		p.schema, p.hasSchema = schema, true
	}
	if content := mapAt(node, "content"); len(content) > 0 {
		if mt, media := pickBodyMediaType(content, "/parameters/"+name, c); mt != "" {
			if s, present := media["schema"]; present {
				p.schema, p.hasSchema = s, true
			}
		}
	}
	if !p.hasSchema {
		// Swagger 2 define el schema inline en el propio parámetro.
		p.schema, p.hasSchema = node, true
	}
	if in == "path" {
		p.required = true // OpenAPI lo exige siempre
	}
	return p
}

func (p paramInfo) argBase() string {
	if base := snakeCase(p.name); base != "" {
		return base
	}
	return p.in + "_arg"
}

func (p paramInfo) schemaNode() any {
	if p.hasSchema {
		return p.schema
	}
	return nil
}

// binding devuelve el enlace HTTP del parámetro. El segundo valor indica que viaja
// como parámetro de transporte (path/query/header) y por tanto necesita binding.
func (p paramInfo) binding() (shared.ParamBinding, bool) {
	switch p.in {
	case "path":
		return shared.ParamBinding{In: shared.ParamInPath, WireName: p.name}, true
	case "query":
		return shared.ParamBinding{In: shared.ParamInQuery, WireName: p.name}, true
	case "header":
		return shared.ParamBinding{In: shared.ParamInHeader, WireName: p.name}, true
	default:
		return shared.ParamBinding{}, false
	}
}

func withArg(b shared.ParamBinding, arg string) shared.ParamBinding {
	b.ArgName = arg
	return b
}

func wireKey(b shared.ParamBinding) string {
	if b.In == shared.ParamInHeader {
		return "header:" + strings.ToLower(b.WireName)
	}
	return string(b.In) + ":" + b.WireName
}

// validWireName descarta lo que Validate() rechazaría (headers no RFC 9110).
func validWireName(b shared.ParamBinding, opPath string, c *specCtx) bool {
	if strings.TrimSpace(b.WireName) == "" {
		c.warn(shared.CodeRequired, opPath, "parámetro sin wireName: descartado")
		return false
	}
	if b.In == shared.ParamInHeader && !shared.HeaderTokenPattern.MatchString(b.WireName) {
		c.warn(shared.CodeInvalidFormat, opPath, "nombre de header %q no cumple RFC 9110: parámetro descartado", b.WireName)
		return false
	}
	return true
}

func uniqueArg(base string, used map[string]bool, location string) string {
	candidate := strings.Trim(truncate(base, 56), "_-")
	if candidate == "" {
		candidate = location + "_arg"
	}
	out := candidate
	for i := 2; used[out]; i++ {
		out = truncate(candidate, 52) + "_" + itoa(i)
	}
	used[out] = true
	return out
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func escapePointerSegment(s string) string {
	s = strings.ReplaceAll(s, "~", "~0")
	return strings.ReplaceAll(s, "/", "~1")
}

// ---------------------------------------------------------------------------
// body
// ---------------------------------------------------------------------------

type bodyInfo struct {
	schema      any
	required    bool
	description string
	contentType string
}

// requestBody resuelve el body de una operación: OAS3 requestBody o, en
// Swagger 2, los parámetros in: body / in: formData.
func (c *specCtx) requestBody(doc, op map[string]any, params []paramInfo, opPath string) (*bodyInfo, string) {
	argBase := bodyNameHint(op)

	if c.format == shared.SpecSwagger20 {
		return c.swagger2Body(doc, op, params, opPath, argBase)
	}

	rb := mapAt(op, "requestBody")
	if rb == nil {
		return nil, argBase
	}
	content := mapAt(rb, "content")
	if len(content) == 0 {
		c.warn(shared.CodeInvalidValue, opPath+"/requestBody", "requestBody sin content: body ignorado")
		return nil, argBase
	}
	mt, media := pickBodyMediaType(content, opPath, c)
	if mt == "" {
		return nil, argBase
	}
	info := &bodyInfo{
		contentType: mt,
		required:    boolAt(rb, "required"),
		description: strings.TrimSpace(stringAt(rb, "description")),
	}
	if s, present := media["schema"]; present {
		info.schema = s
	}
	return info, argBase
}

func (c *specCtx) swagger2Body(doc, op map[string]any, params []paramInfo, opPath, argBase string) (*bodyInfo, string) {
	contentTypes := declaredConsumes(doc, op)

	var formData []paramInfo
	for _, p := range params {
		switch p.in {
		case "body":
			mt, ok := pickPreferredType(contentTypes, opPath+"/consumes", c)
			if !ok {
				return nil, argBase
			}
			return &bodyInfo{
				schema:      p.schema,
				required:    p.required,
				description: p.description,
				contentType: mt,
			}, argBase
		case "formdata":
			formData = append(formData, p)
		}
	}
	if len(formData) == 0 {
		return nil, argBase
	}

	mt := shared.ContentTypeFormURLEncoded
	for _, ct := range contentTypes {
		if strings.EqualFold(ct, shared.ContentTypeMultipart) {
			mt = shared.ContentTypeMultipart
			break
		}
	}
	props := map[string]any{}
	var req []any
	for _, p := range formData {
		schema := map[string]any{}
		if m, ok := asMap(p.schema); ok {
			for k, v := range m {
				schema[k] = v
			}
		}
		if p.description != "" && stringAt(schema, "description") == "" {
			schema["description"] = p.description
		}
		props[p.name] = schema
		if p.required {
			req = append(req, p.name)
		}
	}
	return &bodyInfo{
		schema:      map[string]any{"type": "object", "properties": props, "required": req},
		contentType: mt,
	}, argBase
}

func declaredConsumes(doc, op map[string]any) []string {
	if list := stringSliceAt(op, "consumes"); len(list) > 0 {
		return list
	}
	return stringSliceAt(doc, "consumes")
}

func bodyNameHint(op map[string]any) string {
	if n := strings.TrimSpace(stringAt(op, "x-codegen-request-body-name")); n != "" {
		return orDefault(snakeCase(n), "body")
	}
	return "body"
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

// suffixJSON marca los media type estructurados que son JSON (p. ej. merge-patch+json).
const suffixJSON = "+json"

// pickBodyMediaType elige el media type representable de un objeto content.
// Solo se admiten los tipos que el IR puede modelar; si ninguno lo es, la tool
// queda sin body y se emite un warning (nunca se emite un contentType inválido).
func pickBodyMediaType(content map[string]any, where string, c *specCtx) (string, map[string]any) {
	keys := sortedKeys(content)
	// application/json exacto > variantes +json >表单 urlencoded > multipart.
	for _, prefer := range []string{shared.ContentTypeJSON, suffixJSON, shared.ContentTypeFormURLEncoded, shared.ContentTypeMultipart} {
		for _, k := range keys {
			lower := strings.ToLower(k)
			if prefer == suffixJSON {
				if !strings.HasSuffix(lower, suffixJSON) {
					continue
				}
			} else if lower != prefer {
				continue
			}
			if media, ok := asMap(content[k]); ok {
				if prefer == suffixJSON {
					return lower, media
				}
				return prefer, media
			}
		}
	}
	c.warn(shared.CodeUnsupportedType, where+"/content",
		"ningún media type soportado en body (%s): la tool se expone sin body", strings.Join(keys, ", "))
	return "", nil
}

func pickPreferredType(types []string, where string, c *specCtx) (string, bool) {
	if len(types) == 0 {
		return shared.ContentTypeJSON, true
	}
	for _, prefer := range []string{shared.ContentTypeJSON, shared.ContentTypeFormURLEncoded, shared.ContentTypeMultipart} {
		for _, t := range types {
			lower := strings.ToLower(t)
			if lower == prefer || (prefer == shared.ContentTypeJSON && strings.HasSuffix(lower, suffixJSON)) {
				return prefer, true
			}
		}
	}
	c.warn(shared.CodeUnsupportedType, where, "consumes %v no soportado: body ignorado", types)
	return "", false
}

func contentTypeFor(body *bodyInfo) string {
	if body == nil {
		return shared.ContentTypeNone
	}
	switch mt := strings.ToLower(body.contentType); {
	case mt == shared.ContentTypeJSON || strings.HasSuffix(mt, suffixJSON):
		return shared.ContentTypeJSON
	case mt == shared.ContentTypeFormURLEncoded:
		return shared.ContentTypeFormURLEncoded
	case mt == shared.ContentTypeMultipart:
		return shared.ContentTypeMultipart
	default:
		return shared.ContentTypeNone
	}
}

// acceptFor deduce el header Accept de una operación.
func acceptFor(format shared.SpecFormat, doc, op map[string]any) string {
	if format == shared.SpecSwagger20 {
		produces := stringSliceAt(op, "produces")
		if len(produces) == 0 {
			produces = stringSliceAt(doc, "produces")
		}
		for _, p := range produces {
			if strings.EqualFold(p, shared.ContentTypeJSON) {
				return shared.ContentTypeJSON
			}
		}
		if len(produces) > 0 {
			return produces[0]
		}
		return shared.ContentTypeJSON
	}

	alternatives := map[string]bool{}
	for _, raw := range sliceAt(op, "responses") {
		resp, ok := asMap(raw)
		if !ok {
			continue
		}
		for key := range mapAt(resp, "content") {
			alternatives[strings.ToLower(key)] = true
		}
	}
	if alternatives[shared.ContentTypeJSON] || hasSuffixKey(alternatives, suffixJSON) {
		return shared.ContentTypeJSON
	}
	for _, key := range sortedKeys(alternatives) {
		if strings.Contains(key, "yaml") {
			return "application/yaml"
		}
		return key
	}
	return shared.ContentTypeJSON
}

func hasSuffixKey(keys map[string]bool, suffix string) bool {
	for k := range keys {
		if strings.HasSuffix(k, suffix) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// nombres y textos
// ---------------------------------------------------------------------------

// toolName normaliza operationId a snake_case válido y único.
func toolName(op map[string]any, method shared.HTTPMethod, path string, used map[string]bool) string {
	base := ""
	if id := strings.TrimSpace(stringAt(op, "operationId")); id != "" {
		base = snakeCase(id)
	}
	if base == "" || !toolNameOK.MatchString(base) {
		base = snakeCase(string(method) + " " + path)
	}
	base = ensureLeadingLetter(truncate(base, 60), "t")
	if !toolNameOK.MatchString(base) {
		base = strings.Trim(underscoreSafe(base), "_")
		base = ensureLeadingLetter(truncate(base, 58), "t")
	}
	if !toolNameOK.MatchString(base) {
		base = "tool"
	}
	candidate := base
	for i := 2; used[candidate]; i++ {
		candidate = truncate(base, 58) + "_" + itoa(i)
	}
	used[candidate] = true
	return candidate
}

func underscoreSafe(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + ('a' - 'A'))
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// groupName deriva el módulo TS del primer tag o del primer segmento estático
// del path, siempre compatible con GroupPattern.
func groupName(op map[string]any, path string) string {
	candidates := stringSliceAt(op, "tags")
	raw := ""
	if len(candidates) > 0 {
		raw = candidates[0]
	}
	if raw == "" {
		for _, seg := range strings.Split(strings.Trim(path, "/"), "/") {
			if seg != "" && !strings.HasPrefix(seg, "{") {
				raw = seg
				break
			}
		}
	}
	group := truncate(kebabCase(raw), 40)
	if groupNameOK.MatchString(group) {
		return group
	}
	if prefixed := "g-" + strings.TrimLeft(group, "-_"); groupNameOK.MatchString(prefixed) {
		return prefixed
	}
	return "default"
}

// operationText produce (description, summary, declaradaEnSpec).
func operationText(op map[string]any, method shared.HTTPMethod, path string) (string, string, bool) {
	summary := oneLine(stringAt(op, "summary"))
	description := oneLine(stringAt(op, "description"))
	fromSpec := summary != "" || description != ""

	head := summary
	if head == "" {
		head = description
	}
	if head == "" {
		head = synthesizedDescription(method, path)
	}
	short := ensurePeriod(firstSentence(head, 120))

	var full string
	switch {
	case summary != "" && description != "" && description != summary:
		full = ensurePeriod(summary) + " " + ensurePeriod(description)
	case description != "":
		full = ensurePeriod(description)
	case summary != "":
		full = ensurePeriod(summary)
	default:
		full = synthesizedDescription(method, path)
	}
	full = truncateRunes(full, 900)

	return fmt.Sprintf("%s %s — %s", method, path, full), short, fromSpec
}

// methodVerb traduce el verbo HTTP a una frase útil para el LLM cuando la spec
// no describe la operación.
var methodVerb = map[shared.HTTPMethod]string{
	shared.MethodGet:     "Obtiene",
	shared.MethodPost:    "Crea",
	shared.MethodPut:     "Reemplaza",
	shared.MethodPatch:   "Actualiza parcialmente",
	shared.MethodDelete:  "Elimina",
	shared.MethodHead:    "Consulta los metadatos de",
	shared.MethodOptions: "Consulta las opciones de",
}

func synthesizedDescription(method shared.HTTPMethod, path string) string {
	verb, ok := methodVerb[method]
	if !ok {
		verb = "Ejecuta"
	}
	return ensurePeriod(fmt.Sprintf("%s %s en %s", verb, humanizePath(path), path))
}

func humanizePath(path string) string {
	words := splitWords(strings.NewReplacer("{", " ", "}", " ", "-", " ", "_", " ").Replace(path))
	if len(words) == 0 {
		return "recurso"
	}
	return strings.Join(words, " ")
}

func ensurePeriod(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "…") {
		return s
	}
	return s + "."
}

func truncateRunes(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return strings.TrimRight(string(r[:max]), " ,.;:-") + "…"
	}
	return s
}

func annotations(method shared.HTTPMethod, op map[string]any) shared.ToolAnnotations {
	return shared.ToolAnnotations{
		ReadOnlyHint:    method.IsSafe() || boolAt(op, "readOnly"),
		DestructiveHint: method == shared.MethodDelete,
		IdempotentHint:  method.IsSafe() || method == shared.MethodPut || method == shared.MethodDelete,
		OpenWorldHint:   true,
	}
}
