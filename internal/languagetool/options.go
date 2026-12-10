package languagetool

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

type Options struct {
	Args                  []string
	InitializationOptions json.RawMessage
	Configuration         json.RawMessage
	Launch                json.RawMessage
	Attach                json.RawMessage
}

// ParseOptions validates a tool's project configuration while leaving protocol payloads
// opaque. Their accepted keys and values depend on the installed tool version.
func ParseOptions(data json.RawMessage, debug bool) (Options, error) {
	var options Options
	if len(data) == 0 {
		return options, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return options, err
	}
	if fields == nil {
		return options, fmt.Errorf("expected a JSON object")
	}
	for key, value := range fields {
		switch {
		case key == "args":
			var args []*string
			if json.Unmarshal(value, &args) != nil || args == nil || len(args) > 4096 {
				return Options{}, fmt.Errorf("args must be an array of at most 4096 strings")
			}
			options.Args = make([]string, 0, len(args))
			for _, arg := range args {
				if arg == nil || strings.ContainsRune(*arg, 0) {
					return Options{}, fmt.Errorf("args must contain only strings without NUL characters")
				}
				options.Args = append(options.Args, *arg)
			}
		case !debug && key == "initializationOptions":
			options.InitializationOptions = value
		case !debug && key == "configuration":
			options.Configuration = value
		case debug && (key == "launch" || key == "attach"):
			if value[0] != '{' {
				return Options{}, fmt.Errorf("%s must be a JSON object", key)
			}
			if key == "launch" {
				options.Launch = value
			} else {
				options.Attach = value
			}
		default:
			return Options{}, fmt.Errorf("unknown setting %q", key)
		}
	}
	return options, nil
}

// MergeOptions overlays JSON objects recursively. Arrays, scalars, and null
// replace the value at their key. Both inputs have already been validated.
func MergeOptions(defaults, overrides json.RawMessage) json.RawMessage {
	switch {
	case len(overrides) == 0:
		return defaults
	case len(defaults) == 0 || defaults[0] != '{' || overrides[0] != '{':
		return overrides
	}
	base, changes := decodeObject(defaults), decodeObject(overrides)
	mergeObjects(base, changes)
	merged, _ := json.Marshal(base)
	return merged
}

func decodeObject(data json.RawMessage) map[string]any {
	var object map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	_ = decoder.Decode(&object)
	return object
}

func mergeObjects(base, changes map[string]any) {
	for key, value := range changes {
		parent, parentOK := base[key].(map[string]any)
		child, childOK := value.(map[string]any)
		if parentOK && childOK {
			mergeObjects(parent, child)
		} else {
			base[key] = value
		}
	}
}
