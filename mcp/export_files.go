package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math/big"
	"strconv"
	"strings"
	"unicode"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	tekuri "github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/skosovsky/toolsy/internal/jsonschemax"
)

const (
	filesExtension       = "io.modelcontextprotocol/files"
	filesProtocolVersion = "2026-07-28"
)

func fileServerOptions(options *sdk.ServerOptions) *sdk.ServerOptions {
	if options == nil || options.Capabilities == nil {
		return options
	}
	if _, exists := options.Capabilities.Extensions[filesExtension]; !exists {
		return options
	}
	copyOptions := *options
	capabilities := *options.Capabilities
	capabilities.Extensions = maps.Clone(capabilities.Extensions)
	delete(capabilities.Extensions, filesExtension)
	copyOptions.Capabilities = &capabilities
	return &copyOptions
}

func withFilesDiscovery(limit int64, next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		result, err := next(ctx, method, req)
		versioned, ok := req.(interface{ ProtocolVersion() string })
		if err != nil || method != "server/discover" || !ok || versioned.ProtocolVersion() < filesProtocolVersion {
			return result, err
		}
		discovery, ok := result.(*sdk.DiscoverResult)
		if !ok {
			return result, nil
		}
		response := *discovery
		var capabilities sdk.ServerCapabilities
		if discovery.Capabilities != nil {
			capabilities = *discovery.Capabilities
		}
		extensions := make(map[string]any, len(capabilities.Extensions)+1)
		maps.Copy(extensions, capabilities.Extensions)
		extensions[filesExtension] = map[string]int64{"maxInlineBytes": limit}
		capabilities.Extensions = extensions
		response.Capabilities = &capabilities
		return &response, nil
	}
}

func filterFileTools(req sdk.Request, result sdk.Result, fileTools map[string]struct{}) sdk.Result {
	list, ok := result.(*sdk.ListToolsResult)
	if !ok || len(fileTools) == 0 {
		return result
	}
	request, ok := req.(*sdk.ListToolsRequest)
	if !ok {
		return result
	}
	// The catalog varies with per-request capabilities. A cached page must
	// not leak file tools to another client. Preserve the SDK cursor even if
	// every tool on a page is hidden.
	response := *list
	response.TTLMs = 0
	if clientListsFiles(request) {
		return &response
	}
	response.Tools = make([]*sdk.Tool, 0, len(list.Tools))
	for _, tool := range list.Tools {
		if _, marked := fileTools[tool.Name]; !marked {
			response.Tools = append(response.Tools, tool)
		}
	}
	return &response
}

func clientListsFiles(req *sdk.ListToolsRequest) bool {
	if req.ProtocolVersion() < filesProtocolVersion {
		return false
	}
	capabilities := req.ClientCapabilities()
	if capabilities == nil {
		return false
	}
	settings, ok := capabilities.Extensions[filesExtension].(map[string]any)
	if !ok {
		return false
	}
	_, revisionDeclared := settings["revision"]
	return !revisionDeclared
}

const invalidInlineFilesMessage = "invalid inline file arguments"

var errInvalidInlineFiles = errors.New(invalidInlineFilesMessage)

func validInlineFiles(schema *inlineExportSchema, limit int64, req *sdk.CallToolRequest) bool {
	args, err := jsonschemax.Decode(req.Params.Arguments)
	if err != nil || !boundedInlineNumbers(args) || schema.root.Validate(args) != nil {
		return false
	}
	call := inlineFileCall{
		remaining:    limit,
		supported:    req.ProtocolVersion() >= filesProtocolVersion,
		paths:        make(map[string]struct{}),
		ids:          make(map[string]struct{}),
		visited:      make(map[inlineFileNode]struct{}),
		filePaths:    schema.filePaths,
		declarations: make(map[string][]map[string]*tekuri.Schema),
		aliases:      nil,
	}
	return call.walk(schema.root, args, "", true) == nil && call.validAliases()
}

// Avoid expanding an attacker-controlled decimal exponent inside the schema
// validator. This bound also applies to ordinary arguments of file tools.
const maxInlineNumericDigits = 4096

func boundedInlineNumbers(value any) bool {
	switch node := value.(type) {
	case json.Number:
		return boundedInlineNumber(node)
	case []any:
		for _, child := range node {
			if !boundedInlineNumbers(child) {
				return false
			}
		}
	case map[string]any:
		for _, child := range node {
			if !boundedInlineNumbers(child) {
				return false
			}
		}
	}
	return true
}

func boundedInlineNumber(number json.Number) bool {
	text := string(number)
	if len(text) > maxInlineNumericDigits {
		return false
	}
	if split := strings.IndexAny(text, "eE"); split >= 0 {
		exp, err := strconv.Atoi(text[split+1:])
		return err == nil && exp >= -maxInlineNumericDigits && exp <= maxInlineNumericDigits
	}
	return true
}

func inlineInt64(value json.Number) (int64, bool) {
	if integer, err := value.Int64(); err == nil {
		return integer, true
	}
	if !boundedInlineNumber(value) {
		return 0, false
	}
	number, ok := new(big.Rat).SetString(string(value))
	if !ok || !number.IsInt() || !number.Num().IsInt64() {
		return 0, false
	}
	return number.Num().Int64(), true
}

type inlineFileNode struct {
	schema *tekuri.Schema
	path   string
	active bool
}

type inlineFileCall struct {
	remaining    int64
	supported    bool
	paths        map[string]struct{}
	ids          map[string]struct{}
	visited      map[inlineFileNode]struct{}
	filePaths    map[*tekuri.Schema]struct{}
	declarations map[string][]map[string]*tekuri.Schema
	aliases      []inlinePropertyAlias
}

type inlinePropertyAlias struct {
	path string
	key  string
}

func (c *inlineFileCall) validAliases() bool {
	for _, alias := range c.aliases {
		if !c.declaredExactly(alias.path, alias.key) {
			return false
		}
	}
	return true
}

func (c *inlineFileCall) declaredExactly(path, key string) bool {
	for _, properties := range c.declarations[path] {
		if _, exact := properties[key]; exact {
			return true
		}
	}
	return false
}

func appendInlinePropertyPath(path, key string) string {
	escaped := strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
	return path + "/" + escaped
}

func (c *inlineFileCall) walk(schema *tekuri.Schema, value any, path string, active bool) error {
	if schema == nil {
		return nil
	}
	node := inlineFileNode{schema: schema, path: path, active: active}
	if _, seen := c.visited[node]; seen {
		return nil
	}
	c.visited[node] = struct{}{}
	if active {
		if err := c.acceptInlineMarkers(schema, value, path); err != nil {
			return err
		}
	}
	if err := c.walkBranches(schema, value, path, active); err != nil {
		return err
	}
	switch instance := value.(type) {
	case map[string]any:
		return c.walkProperties(schema, instance, path, active)
	case []any:
		for index, child := range instance {
			if item := inlineItemSchema(schema, index); item != nil {
				if err := c.walk(item, child, path+"/"+strconv.Itoa(index), active); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (c *inlineFileCall) walkProperties(
	schema *tekuri.Schema,
	instance map[string]any,
	path string,
	active bool,
) error {
	if active && len(schema.Properties) != 0 {
		c.declarations[path] = append(c.declarations[path], schema.Properties)
	}
	c.observeAliases(schema.Properties, instance, path)
	for key, property := range schema.Properties {
		if child, ok := instance[key]; ok {
			if err := c.walk(property, child, appendInlinePropertyPath(path, key), active); err != nil {
				return err
			}
		}
	}
	return nil
}

// Record only aliases of a schema path that can carry a file. An exact
// declaration in any applicable branch takes precedence over a folded alias.
func (c *inlineFileCall) observeAliases(properties map[string]*tekuri.Schema, instance map[string]any, path string) {
	var fileNames map[string]struct{}
	for key, property := range properties {
		if _, canCarryFiles := c.filePaths[property]; canCarryFiles {
			if fileNames == nil {
				fileNames = make(map[string]struct{})
			}
			fileNames[foldInlineProperty(key)] = struct{}{}
		}
	}
	if fileNames == nil {
		return
	}
	for key := range instance {
		if _, exact := properties[key]; !exact {
			if _, alias := fileNames[foldInlineProperty(key)]; alias {
				c.aliases = append(c.aliases, inlinePropertyAlias{path: path, key: key})
			}
		}
	}
}

// JSON Schema property names are case-sensitive. Go's encoding/json also
// accepts folded names for struct fields, so an alias could deliver file bytes
// to a BYOT handler at a path the schema did not evaluate.
func hasInlinePropertyAlias[T any](declared map[string]T, instance map[string]any) bool {
	if len(declared) == 0 {
		return false
	}
	names := make(map[string]struct{}, len(declared))
	for key := range declared {
		names[foldInlineProperty(key)] = struct{}{}
	}
	for key := range instance {
		if _, exact := declared[key]; !exact {
			if _, alias := names[foldInlineProperty(key)]; alias {
				return true
			}
		}
	}
	return false
}

// Fold each rune into the same equivalence class used by encoding/json.
func foldInlineProperty(key string) string {
	return strings.Map(func(r rune) rune {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				return next
			}
			r = next
		}
	}, key)
}

func (c *inlineFileCall) walkBranches(schema *tekuri.Schema, value any, path string, active bool) error {
	if err := c.walk(schema.Ref, value, path, active); err != nil {
		return err
	}
	for _, child := range schema.AllOf {
		if err := c.walk(child, value, path, active); err != nil {
			return err
		}
	}
	for _, branches := range [][]*tekuri.Schema{schema.AnyOf, schema.OneOf} {
		for _, child := range branches {
			// Even an inactive branch can identify an alias that Go's
			// decoder would treat as the file field after validation.
			if err := c.walk(child, value, path, active && child.Validate(value) == nil); err != nil {
				return err
			}
		}
	}
	if schema.If != nil {
		match := active && schema.If.Validate(value) == nil
		if err := c.walk(schema.Then, value, path, match); err != nil {
			return err
		}
		return c.walk(schema.Else, value, path, active && !match)
	}
	return nil
}

func (c *inlineFileCall) acceptInlineMarkers(schema *tekuri.Schema, value any, path string) error {
	for _, extension := range schema.Extensions {
		if file, ok := extension.(inlineFileDescriptor); ok {
			if err := c.accept(file, value, path); err != nil {
				return err
			}
		}
	}
	return nil
}

func inlineItemSchema(schema *tekuri.Schema, index int) *tekuri.Schema {
	if index < len(schema.PrefixItems) {
		return schema.PrefixItems[index]
	}
	return schema.Items2020
}

func (c *inlineFileCall) accept(descriptor inlineFileDescriptor, value any, path string) error {
	file, ok := value.(map[string]any)
	if !c.supported || path == "" || !ok || !validInlineFileMembers(file) {
		return errInvalidInlineFiles
	}
	size, ok := file["size"].(json.Number)
	if !ok {
		return errInvalidInlineFiles
	}
	declared, representable := inlineInt64(size)
	if !representable || declared < 0 || (descriptor.maxSize != nil && declared > *descriptor.maxSize) {
		return errInvalidInlineFiles
	}
	if _, seen := c.paths[path]; seen {
		// Several applicable schemas can annotate one instance. Enforce each
		// limit without counting the same instance or ID more than once.
		return nil
	}
	id, ok := file["id"].(string)
	if !ok || declared > c.remaining {
		return errInvalidInlineFiles
	}
	if _, exists := c.ids[id]; exists {
		return errInvalidInlineFiles
	}
	if !verifyInlineFile(file, declared) {
		return errInvalidInlineFiles
	}
	c.paths[path] = struct{}{}
	c.ids[id] = struct{}{}
	c.remaining -= declared
	return nil
}

// Check the canonical wire members even when the surrounding application
// schema evaluates optional fields indirectly.
func validInlineFileMembers(file map[string]any) bool {
	fields := map[string]struct{}{
		"id":            {},
		fileFieldMIME:   {},
		fileFieldName:   {},
		fileFieldData:   {},
		"size":          {},
		fileFieldDigest: {},
	}
	if hasInlinePropertyAlias(fields, file) {
		return false
	}
	for _, key := range []string{"id", fileFieldMIME} {
		if _, ok := file[key].(string); !ok {
			return false
		}
	}
	for _, key := range []string{fileFieldName, fileFieldData} {
		if value, present := file[key]; present {
			if _, ok := value.(string); !ok {
				return false
			}
		}
	}
	if value, present := file[fileFieldDigest]; present {
		digest, ok := value.(map[string]any)
		if !ok || digest["algorithm"] != "sha-256" ||
			hasInlinePropertyAlias(map[string]struct{}{"algorithm": {}, "value": {}}, digest) {
			return false
		}
		if _, ok := digest["value"].(string); !ok {
			return false
		}
	}
	return true
}

func verifyInlineFile(file map[string]any, size int64) bool {
	data, _ := file[fileFieldData].(string) // An absent member represents an empty file.
	const encodedQuantum, decodedQuantum = 4, 3
	if strings.ContainsAny(data, "\r\n") || len(data)%encodedQuantum != 0 {
		return false
	}
	// Checking the encoded length first also rejects a forged small size
	// before the decoder reads it. Compute the bound without size*4 overflow.
	decoded := int64(len(data)/encodedQuantum) * decodedQuantum
	if strings.HasSuffix(data, "=") {
		decoded--
	}
	if strings.HasSuffix(data, "==") {
		decoded--
	}
	if decoded != size {
		return false
	}
	reader := io.LimitReader(base64.NewDecoder(base64.StdEncoding.Strict(), strings.NewReader(data)), size+1)
	digest, present := file[fileFieldDigest].(map[string]any)
	if !present {
		read, err := io.Copy(io.Discard, reader)
		return err == nil && read == size
	}
	hasher := sha256.New()
	read, err := io.Copy(hasher, reader)
	return err == nil && read == size && digest["value"] == base64.RawURLEncoding.EncodeToString(hasher.Sum(nil))
}
