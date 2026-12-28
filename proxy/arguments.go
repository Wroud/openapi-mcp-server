package proxy

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

const (
	inputSchemaURL  = "https://schema.invalid/input.json"
	maxRefusalBytes = 4 << 10
)

func checkArguments(inputSchema any, input map[string]any) error {
	encoded, err := json.Marshal(inputSchema)
	if err != nil {
		return err
	}
	schema, err := jsonschema.UnmarshalJSON(bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(inputSchemaURL, schema); err != nil {
		return err
	}
	compiled, err := compiler.Compile(inputSchemaURL)
	if err != nil {
		return err
	}
	var invalid *jsonschema.ValidationError
	if !errors.As(compiled.Validate(input), &invalid) {
		return nil
	}
	found := truncateUTF8(strings.Join(problems(schema, invalid), ".\n"), maxRefusalBytes)
	return errors.New(found + ".\nNothing was sent. Correct this and call the tool again.")
}

func problems(schema any, invalid *jsonschema.ValidationError) []string {
	path := strings.Join(invalid.InstanceLocation, ".")
	_, fragment, _ := strings.Cut(invalid.SchemaURL, "#")
	pointer, _ := url.PathUnescape(fragment)
	node, _ := resolvePointer(schema, pointer)
	found := []string{}
	switch reason := invalid.ErrorKind.(type) {
	case *kind.AdditionalProperties:
		found = unknownFields(node, path, reason.Properties)
	case *kind.Required:
		for _, name := range reason.Missing {
			found = append(found, joinPath(path, name)+" is missing"+fieldList(schemaFields(node)[name]))
		}
	case *kind.Type:
		found = append(found, fmt.Sprintf("%s must be %s, not %s", path, strings.Join(reason.Want, " or "), reason.Got))
	case *kind.AnyOf, *kind.OneOf:
		branches := []string{}
		for _, branch := range invalid.Causes {
			branches = append(branches, strings.Join(problems(schema, branch), " and "))
		}
		found = append(found, strings.Join(branches, ", or "))
	default:
		for _, cause := range invalid.Causes {
			found = append(found, problems(schema, cause)...)
		}
		if len(found) == 0 {
			rules, _ := node.(map[string]any)
			keyword := strings.Join(reason.KeywordPath(), "/")
			rule, _ := json.Marshal(rules[keyword])
			found = append(found, fmt.Sprintf("%s does not match %s %s", path, keyword, rule))
		}
	}
	slices.Sort(found)
	return found
}

func unknownFields(schema any, path string, names []string) []string {
	found, unknown := []string{}, []string{}
	for _, name := range names {
		if places := nearestPlaces(schema, path, name); len(places) > 0 {
			found = append(found, fmt.Sprintf("%s is in the wrong place: this tool takes it as %s", joinPath(path, name), strings.Join(places, " or ")))
		} else {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		found = append(found, cmp.Or(path, "The call")+" has no field "+strings.Join(unknown, ", ")+fieldList(schema))
	}
	return found
}

func nearestPlaces(schema any, path, name string) []string {
	type object struct {
		path   string
		schema any
	}
	places := []string{}
	for level := []object{{path, schema}}; len(level) > 0 && len(places) == 0; {
		below := []object{}
		for _, parent := range level {
			fields := schemaFields(parent.schema)
			if fields[name] != nil {
				places = append(places, joinPath(parent.path, name))
			}
			for _, field := range slices.Sorted(maps.Keys(fields)) {
				below = append(below, object{joinPath(parent.path, field), fields[field]})
			}
		}
		level = below
	}
	return places
}

func fieldList(schema any) string {
	fields := slices.Sorted(maps.Keys(schemaFields(schema)))
	if len(fields) == 0 {
		return ""
	}
	return ". Its fields are: " + strings.Join(fields, ", ")
}

func schemaFields(schema any) map[string]any {
	node, _ := schema.(map[string]any)
	fields, _ := node["properties"].(map[string]any)
	return fields
}

func joinPath(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "." + name
}
