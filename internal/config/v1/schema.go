package v1

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/easyp-tech/easyp/internal/config"
	"github.com/easyp-tech/easyp/internal/core"
	"github.com/easyp-tech/easyp/internal/rules"
)

type schema struct {
	Schema               string             `json:"$schema,omitempty"`
	ID                   string             `json:"$id,omitempty"`
	Title                string             `json:"title,omitempty"`
	Description          string             `json:"description,omitempty"`
	Type                 string             `json:"type,omitempty"`
	Properties           map[string]*schema `json:"properties,omitempty"`
	AdditionalProperties any                `json:"additionalProperties,omitempty"`
	Items                *schema            `json:"items,omitempty"`
	OneOf                []*schema          `json:"oneOf,omitempty"`
	AnyOf                []*schema          `json:"anyOf,omitempty"`
	AllOf                []*schema          `json:"allOf,omitempty"`
	If                   *schema            `json:"if,omitempty"`
	Then                 *schema            `json:"then,omitempty"`
	Not                  *schema            `json:"not,omitempty"`
	Required             []string           `json:"required,omitempty"`
	Enum                 []string           `json:"enum,omitempty"`
	Const                any                `json:"const,omitempty"`
	Pattern              string             `json:"pattern,omitempty"`
	MinLength            int                `json:"minLength,omitempty"`
	MaxItems             *int               `json:"maxItems,omitempty"`
	UniqueItems          bool               `json:"uniqueItems,omitempty"`
}

// policyExtendsPattern accepts a local ./ or ../ policy path, an exact declared
// module identity with an optional # policy fragment, and the RFC form that
// appends a relative policy path to a declared module identity. Whitespace, a
// repeated version and repeated fragments are rejected structurally; the CLI
// additionally resolves the identity against the consumer module graph.
const policyExtendsPattern = `^(|\.\.?|\.\.?/[^\r\n\\@]+|[^\s@#]+/[^\s@#]*(#[^\s@#]*)?)$`

// policyExtendsDescription documents the delivery contract shared by both
// sections. Only inheritable linters fields (including linters.settings) inherit
// from a lint base, and only breaking inherits from a breaking base;
// linters.ignore and linters.exclude_rules are never inherited.
const policyExtendsDescription = "Base policy for this section only, applied before local adjustments. " +
	"Use ./ or ../ for a policy file or directory relative to this file, or a module identity already declared in protobuf.mod and locked in protobuf.lock, optionally with #<policy-file-or-directory>. " +
	"A module reference without # loads that module's easyp.yaml. Versions are not repeated here and no new module or revision is acquired. " +
	"Remote policies are read from the verified module contents of the consuming module; a base's own relative references stay inside its module. " +
	"Only the referenced section (including linters.settings for linters) is inherited: linters.ignore, linters.exclude_rules, generation settings and the other section are not. " +
	"Base breaking.ignore paths and the baseline are applied at this file's location, not in the module cache."

// SchemaJSON returns the JSON Schema used to validate a v1 YAML file.
// schema-gen writes these same bytes to disk.
func SchemaJSON(name string) ([]byte, error) {
	document, ok := documents()[name]
	if !ok {
		return nil, fmt.Errorf("unknown v1 schema %q", name)
	}
	data, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("MarshalIndent: %w", err)
	}
	return append(data, '\n'), nil
}

func documents() map[string]*schema {
	policy := fromType(reflect.TypeFor[Policy]())
	policy.Properties["version"] = &schema{Type: "string", Const: "v1"}
	for _, field := range []string{"enable", "disable"} {
		policy.Properties["linters"].Properties[field].Items.Enum = rules.AllV1LintUseValues()
	}
	policy.Properties["linters"].Properties["exclude_rules"].Items.Properties["linters"].Items.Enum = rules.AllV1LintUseValues()
	policy.Properties["linters"].Properties["default"] = &schema{Type: "string", Enum: []string{"NONE", "MINIMAL", "BASIC", "STANDARD", "COMMENTS"}}
	policy.Properties["linters"].Properties["settings"] = &schema{
		Type: "object",
		Properties: map[string]*schema{
			"ENUM_ZERO_VALUE_SUFFIX": suffixSettings(),
			"SERVICE_SUFFIX":         suffixSettings(),
		},
		AdditionalProperties: false,
	}
	policy.Properties["linters"].Properties["ignore"].Items.MinLength = 1
	policy.Properties["linters"].Properties["ignore"].Description = "Relative to the policy providing this linters section. Files, directories, or globs completely ignored by all linters; supports *, ?, character classes and ** directory segments, and a literal directory includes its subtree."
	baseline := policy.Properties["breaking"].Properties["baseline"]
	baseline.Pattern = "^(|[^ \\t\\r\\n:]+|git:[^ \\t\\r\\n]+)$"
	baseline.Description = "Git branch, tag, commit SHA, or revision (optionally prefixed with git:); an explicit --against overrides it."
	breakingIgnore := policy.Properties["breaking"].Properties["ignore"]
	breakingIgnore.Items.MinLength = 1
	breakingIgnore.Description = "Relative to the policy providing this breaking section. Files, directories, or globs excluded from breaking comparison; supports *, ?, character classes and ** directory segments, and a literal directory includes its subtree."
	policy.Properties["breaking"].Properties["categories"].Items.Enum = config.BreakingProfileNames()
	policy.Properties["breaking"].Properties["categories"].Description = "Selects FILE, PACKAGE, WIRE_JSON, and/or WIRE compatibility profiles. Multiple profiles apply their union; omitted or empty defaults to FILE."

	for _, section := range []string{"linters", "breaking"} {
		extends := policy.Properties[section].Properties["extends"]
		extends.Const = nil
		extends.Pattern = policyExtendsPattern
		extends.Description = policyExtendsDescription
	}
	policy.Properties["linters"].Properties["exclude_rules"].Items.Properties["path"].Description = "Relative to the policy providing this linters section. Supports *, ?, character classes and ** directory segments; a literal directory includes its subtree."
	policy.Properties["breaking"].Properties["ignore_unstable"].Description = "Ignore declarations in packages with unstable version suffixes; stable package checks remain enabled."

	generate := fromType(reflect.TypeFor[Generate]())
	generate.Properties["version"] = &schema{Type: "string", Const: "v1"}
	module := fromType(reflect.TypeFor[GenerateModule]())
	module.Required = []string{"module"}
	module.Properties["module"].MinLength = 1
	module.Properties["module"].Description = "Module identity, workspace-relative module directory, or declared dependency selected through the consumer manifest and lock."
	module.Properties["packages"].Description = "Exact protobuf packages generated from this module, intersected with its paths and the project's global paths/packages. Omitted or empty means all packages. Each selector must match a resulting source in this module."
	module.Properties["packages"].Items.Pattern = PackageSelectorPattern
	pathDescription := "Literal files or directory subtrees relative to the selected module directory, not its protobuf import roots or the generator file. Empty or omitted means all module sources; . selects the whole module. Paths are intersected with inputs.packages and module-local filters, must be canonical portable relative names, and never change import roots or required imports. Distinct from plugins.opts.paths, which controls plugin output layout."
	module.Properties["paths"].Description = pathDescription + " Each selector must match a resulting source in this module."
	module.Properties["paths"].Items.Pattern = PathSelectorPattern
	module.Properties["paths"].Items.Not = &schema{Pattern: pathSelectorForbiddenPattern}
	inputs := generate.Properties["inputs"]
	inputs.Properties["modules"].Items = &schema{OneOf: []*schema{{Type: "string", MinLength: 1}, module}}
	inputs.Properties["modules"].Description = "Modules selected for generation. A string selects all sources; a module object adds its own paths/packages, intersected with global filters. Omitted selects the module containing this generator. Identical repeated selections are idempotent; conflicting filters for one module are rejected."
	inputs.Properties["packages"].Description = "Exact protobuf packages among selected modules, intersected with global paths and each module's paths/packages. Omitted or empty means all packages. Each selector must match a resulting source in at least one selected module. Imports remain available for compilation; with_imports separately controls dependency generation."
	inputs.Properties["packages"].Items.Pattern = PackageSelectorPattern
	inputs.Properties["paths"].Description = pathDescription + " Each selector must match a resulting source across selected modules; module-local filters apply too. These filters can be used without inputs.modules."
	inputs.Properties["paths"].Items.Pattern = PathSelectorPattern
	// Some schema validators allow a final newline before the regex end anchor.
	// Reject forbidden characters independently so they agree with CLI parsing.
	inputs.Properties["paths"].Items.Not = &schema{Pattern: pathSelectorForbiddenPattern}
	plugin := generate.Properties["plugins"].Items
	plugin.Required = []string{"out"}
	plugin.Properties["with_imports"].Description = "Generate code for transitive imports with this plugin only; defaults to false. Independent from descriptor --include_imports."
	policy.Properties["linters"].Properties["allow_comment_ignores"].Description = "Enable scoped easyp:disable, nolint and buf:lint:ignore comments; defaults to true. State is local to each effective lint policy."
	plugin.OneOf = []*schema{
		{Required: []string{"name"}},
		{Required: []string{"path"}},
		{Required: []string{"command"}},
		{Required: []string{"remote"}},
	}
	plugin.AllOf = append(plugin.AllOf,
		&schema{
			If:   &schema{Required: []string{"remote"}},
			Then: &schema{Required: []string{"version"}},
		},
		&schema{
			If:   &schema{Not: &schema{Required: []string{"remote"}}},
			Then: &schema{Not: &schema{Required: []string{"version"}}},
		},
	)
	plugin.Properties["opts"] = &schema{OneOf: []*schema{
		{Type: "array", Items: &schema{Type: "string"}},
		{Type: "object", AdditionalProperties: &schema{OneOf: []*schema{
			{Type: "string"}, {Type: "number"}, {Type: "boolean"},
			{Type: "array", Items: &schema{OneOf: []*schema{{Type: "string"}, {Type: "number"}, {Type: "boolean"}}}},
		}}},
	}}
	managed := generate.Properties["managed"]
	managed.Properties["enabled"].Description = "Enable full managed mode defaults and field options. When omitted, defaults to true if override is non-empty (or if disable is non-empty without go.package_prefix); set false to explicitly disable managed rules."
	managed.Properties["go"].Properties["package_prefix"].Description = "Optional Go prefix. Omitted allows inheritance from ancestor easyp.gen.yaml files; explicit empty blocks inheritance. A nonempty value computes go_package from protobuf packages without enabling managed defaults for other languages unless managed.enabled is active."
	disable := managed.Properties["disable"].Items
	disable.AnyOf = requiredAnyOf("module", "package", "path", "file_option", "field_option", "field")
	for _, selector := range disable.AnyOf {
		selector.Properties = map[string]*schema{selector.Required[0]: {MinLength: 1}}
	}
	disable.Not = &schema{Required: []string{"file_option", "field_option"}}
	override := managed.Properties["override"].Items
	override.OneOf = requiredAnyOf("file_option", "field_option")
	override.Required = []string{"value"}
	for _, rule := range []*schema{disable, override} {
		rule.AllOf = append(rule.AllOf, &schema{
			If:   &schema{Required: []string{"field"}, Properties: map[string]*schema{"field": {MinLength: 1}}},
			Then: &schema{Required: []string{"field_option"}},
		})
	}
	for _, options := range []struct {
		field    string
		metadata []core.ManagedOptionMetadata
	}{
		{field: "file_option", metadata: core.ManagedFileOptionMetadata()},
		{field: "field_option", metadata: core.ManagedFieldOptionMetadata()},
	} {
		for _, option := range options.metadata {
			disable.Properties[options.field].Enum = append(disable.Properties[options.field].Enum, option.Name)
			override.Properties[options.field].Enum = append(override.Properties[options.field].Enum, option.Name)
			override.AllOf = append(override.AllOf, &schema{
				If: &schema{Required: []string{options.field}, Properties: map[string]*schema{
					options.field: {Const: option.Name},
				}},
				Then: &schema{Properties: map[string]*schema{
					"value": {Type: option.ValueType, Enum: option.Enum},
				}},
			})
		}
	}

	lock := fromType(reflect.TypeFor[Lock]())
	lock.Required = []string{"version"}
	lock.Properties["version"] = &schema{Type: "string", Const: "v1"}
	entry := lock.Properties["modules"].Items
	entry.Required = []string{"source", "version", "commit", "hash"}
	entry.Properties["source"].MinLength = 1
	entry.Properties["version"].Pattern = `^(v[0-9]+\.[0-9]+\.[0-9]+([+-][0-9A-Za-z.-]+)?|[0-9a-fA-F]{40}|[0-9a-fA-F]{64})$`
	entry.Properties["commit"].Pattern = `^([0-9a-fA-F]{40}|[0-9a-fA-F]{64})$`
	entry.Properties["hash"].Pattern = `^h1:[A-Za-z0-9+/]{43}=$`
	entry.Properties["roots"].Items.Pattern = PathSelectorPattern
	entry.Properties["roots"].UniqueItems = true
	entry.Properties["roots"].Description = "Canonical portable directories relative to the pinned repository, used when source metadata does not declare roots. A single dot selects the repository root. Frozen commands replay the recorded roots; authoritative native, Buf, or EasyP roots cannot be overridden."
	entry.Properties["bsr"].Description = "BSR requests and their pinned Git targets, recorded on the requiring Git module. Frozen commands replay these bindings without consulting a resolver. compatibility_snapshot does not guarantee BSR revision equivalence or verify the BSR digest; unresolved records an unmapped BSR dependency skipped during resolution (imports from it must remain unused or be provided by an explicit Git module)."
	binding := entry.Properties["bsr"].Items
	binding.Required = []string{"dependency", "resolution"}
	binding.Properties["resolution"].Enum = []string{BSRCompatibilitySnapshot, BSRExactRevision, BSRUnresolved}
	binding.AllOf = []*schema{
		{
			If:   &schema{Required: []string{"resolution"}, Properties: map[string]*schema{"resolution": {Const: BSRUnresolved}}},
			Then: &schema{Not: &schema{Required: []string{"git"}}},
		},
		{
			If:   &schema{Required: []string{"resolution"}, Properties: map[string]*schema{"resolution": {Enum: []string{BSRCompatibilitySnapshot, BSRExactRevision}}}},
			Then: &schema{Required: []string{"git"}},
		},
	}
	dependency := binding.Properties["dependency"]
	dependency.Required = []string{"module", "config"}
	dependency.Properties["module"].Pattern = bsrModulePattern
	dependency.Properties["reference"].Pattern = `^[^:\s]*$`
	dependency.Properties["commit"].Pattern = `^[0-9a-fA-F]{32}$`
	dependency.Properties["digest"].Pattern = bsrDigestPattern
	dependency.Properties["config"].MinLength = 1
	dependency.Properties["config"].Description = "Declaring buf.yaml path relative to the verified Git checkout."
	git := binding.Properties["git"]
	git.Required = []string{"module", "version"}
	git.Properties["module"].MinLength = 1
	git.Properties["version"].Pattern = entry.Properties["version"].Pattern

	return map[string]*schema{
		"easyp":         document("https://easyp.tech/schemas/easyp-v1.schema.json", "easyp.yaml v1", policy),
		"easyp.gen":     document("https://easyp.tech/schemas/easyp.gen-v1.schema.json", "easyp.gen.yaml v1", generate),
		"protobuf.lock": document("https://easyp.tech/schemas/protobuf.lock-v1.schema.json", "protobuf.lock v1", lock),
	}
}

func requiredAnyOf(fields ...string) []*schema {
	conditions := make([]*schema, 0, len(fields))
	for _, field := range fields {
		conditions = append(conditions, &schema{Required: []string{field}})
	}
	return conditions
}

func suffixSettings() *schema {
	return &schema{Type: "object", Properties: map[string]*schema{"suffix": {Type: "string"}}, AdditionalProperties: false}
}

func document(id, title string, body *schema) *schema {
	body.Schema = "https://json-schema.org/draft/2020-12/schema"
	body.ID = id
	body.Title = title
	body.Description = "Structural v1 YAML schema. EasyP CLI validation applies additional semantic checks."
	return body
}

func fromType(typ reflect.Type) *schema {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	switch typ.Kind() {
	case reflect.Struct:
		result := &schema{Type: "object", Properties: make(map[string]*schema), AdditionalProperties: false}
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			name := strings.Split(field.Tag.Get("yaml"), ",")[0]
			if name == "-" || !field.IsExported() {
				continue
			}
			if name == "" {
				name = strings.ToLower(field.Name)
			}
			result.Properties[name] = fromType(field.Type)
		}
		return result
	case reflect.Slice, reflect.Array:
		return &schema{Type: "array", Items: fromType(typ.Elem())}
	case reflect.Map:
		return &schema{Type: "object", AdditionalProperties: fromType(typ.Elem())}
	case reflect.String:
		return &schema{Type: "string"}
	case reflect.Bool:
		return &schema{Type: "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return &schema{Type: "integer"}
	case reflect.Float32, reflect.Float64:
		return &schema{Type: "number"}
	default:
		return &schema{}
	}
}
