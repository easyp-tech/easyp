package v1

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"sync"

	yamlvalidator "github.com/Yakwilik/go-yamlvalidator"
	"gopkg.in/yaml.v3"

	"github.com/easyp-tech/easyp/internal/config"
)

const lockSemanticsKeyword = "x-easyp-lock-semantics"

var lockSchema = sync.OnceValues(func() (*yamlvalidator.FieldSchema, error) {
	schema, err := compileSchema("protobuf.lock", lockKeyword())
	if err != nil {
		return nil, err
	}
	schema.Required = true
	schema.Validators = append(schema.Validators, lockScalarValidator{})
	return schema, nil
})

// ParseLock reads and validates a v1 protobuf.lock document.
func ParseLock(reader io.Reader) (Lock, error) {
	raw, err := io.ReadAll(reader)
	if err != nil {
		return Lock{}, fmt.Errorf("ReadAll: %w", err)
	}
	lock, issues := decodeLock(raw)
	if err := yamlValidationError(LockFile, issues); err != nil {
		return Lock{}, err
	}
	return lock, nil
}

// ValidateLockYAML reports the same structural, semantic and decoding errors
// as ParseLock. Locks are literal, unlike consumer configuration.
func ValidateLockYAML(raw []byte) []config.ValidationIssue {
	_, issues := decodeLock(raw)
	return issues
}

func decodeLock(raw []byte) (Lock, []config.ValidationIssue) {
	issues := validateLiteralYAML(raw, lockSchema, preferLockDiagnostics)
	if config.HasErrors(issues) {
		return Lock{}, issues
	}
	var lock Lock
	if err := yaml.Unmarshal(raw, &lock); err != nil {
		return Lock{}, append(issues, validationError(LockFile, fmt.Errorf("Unmarshal: %w", err)))
	}
	return lock, issues
}

// lockKeyword adapts JSON Schema's instance model to the domain checks shared
// with Lock.Validate. Each module is decoded independently so an invalid
// module cannot prevent diagnostics for subsequent modules.
func lockKeyword() yamlvalidator.JSONSchemaKeyword {
	return yamlvalidator.JSONSchemaKeyword{
		Name: lockSemanticsKeyword,
		Validate: func(raw, instance any, ctx *yamlvalidator.JSONSchemaKeywordValidationContext) {
			if raw != true {
				return
			}
			object, ok := instance.(map[string]any)
			if !ok {
				return
			}
			entries, ok := object["modules"].([]any)
			if !ok {
				return
			}
			seen := make(map[string]struct{}, len(entries))
			for index, entry := range entries {
				if _, ok := entry.(map[string]any); !ok {
					continue
				}
				prefix := []string{"modules", strconv.Itoa(index)}
				data, err := json.Marshal(entry)
				if err != nil {
					ctx.AddErrorAt(prefix, err.Error())
					continue
				}
				var module LockedModule
				if err := json.Unmarshal(data, &module); err != nil {
					// Invalid instance types are already reported by the schema.
					continue
				}
				if err := validateUniqueSource(seen, module.Source); err != nil {
					ctx.AddErrorAt(append(prefix, "source"), err.Error())
				}
				if path, err := module.validate(); err != nil {
					ctx.AddErrorAt(append(prefix, path...), err.Error())
				}
			}
		},
	}
}

// lockScalarValidator rejects binary scalars: JSON Schema sees their base64
// spelling while yaml.v3 decodes the bytes into strings. The lock must validate
// the same text that will be consumed. Aliases need not be followed because
// their anchors are part of the same document tree.
type lockScalarValidator struct{}

func (v lockScalarValidator) Validate(node *yaml.Node, path string, ctx *yamlvalidator.ValidationContext) {
	if ctx.IsStopped() {
		return
	}
	switch node.Kind {
	case yaml.ScalarNode:
		if node.ShortTag() == "!!binary" {
			ctx.AddError(yamlvalidator.ValidationError{
				Level: yamlvalidator.LevelError, Code: "lock_binary_scalar",
				Path: path, Line: node.Line, Column: node.Column,
				Message: "binary scalars are not allowed in protobuf.lock; use a string",
			})
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, value := node.Content[i], node.Content[i+1]
			childPath := yamlvalidator.AppendPropertyPath(path, key.Value)
			v.Validate(key, childPath, ctx)
			v.Validate(value, childPath, ctx)
		}
	case yaml.SequenceNode:
		for i, child := range node.Content {
			childPath, _ := yamlvalidator.AppendIndexPath(path, i)
			v.Validate(child, childPath, ctx)
		}
	}
}

// preferLockDiagnostics removes duplicate structural and domain diagnostics on
// the same field. Missing properties and wrong types are best explained by
// JSON Schema; domain errors explain invalid values more precisely.
func preferLockDiagnostics(issues []yamlvalidator.ValidationError) []yamlvalidator.ValidationError {
	preferred := make(map[string]string)
	for _, issue := range issues {
		if issue.Level != yamlvalidator.LevelError {
			continue
		}
		switch issue.Code {
		case "required", "type":
			preferred[issue.Path] = issue.Code
		case lockSemanticsKeyword:
			if preferred[issue.Path] == "" {
				preferred[issue.Path] = issue.Code
			}
		}
	}
	return slices.DeleteFunc(issues, func(issue yamlvalidator.ValidationError) bool {
		if issue.Level != yamlvalidator.LevelError {
			return false
		}
		switch issue.Code {
		case lockSemanticsKeyword:
			return preferred[issue.Path] != lockSemanticsKeyword
		case "pattern", "enum", "minLength", "not":
			return preferred[issue.Path] == lockSemanticsKeyword
		default:
			return false
		}
	})
}

func lockDocument() *schema {
	lock := fromType(reflect.TypeFor[Lock]())
	lock.Required = []string{"version"}
	lock.LockSemantics = true
	lock.Properties["version"] = &schema{Type: "string", Const: LockVersion}
	entry := lock.Properties["modules"].Items
	entry.Required = []string{"source", "version", "commit", "hash"}
	entry.Properties["source"].MinLength = 1
	entry.Properties["version"].Pattern = `^(v[0-9]+(\.[0-9]+(\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?)?)?|[0-9a-fA-F]{40}|[0-9a-fA-F]{64})$`
	entry.Properties["commit"].Pattern = `^([0-9a-fA-F]{40}|[0-9a-fA-F]{64})$`
	entry.Properties["hash"].Pattern = `^h1:[A-Za-z0-9+/]{43}=$`
	entry.Properties["roots"].Items.Pattern = PathSelectorPattern
	entry.Properties["roots"].Items.Not = &schema{Pattern: pathSelectorForbiddenPattern}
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

	return document("https://easyp.tech/schemas/protobuf.lock-v1.schema.json", "protobuf.lock v1", lock)
}
