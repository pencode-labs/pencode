// Package vscodetheme imports user and extension themes into Onix's syntax model.
package vscodetheme

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/onix-engine/onix/html/style"
	"github.com/onix-engine/onix/syntax"
)

type themeFile struct {
	Colors              map[string]string
	Name, Type, Include string
	TokenColors         []tokenRule
}

type tokenRule struct {
	Settings struct {
		FontStyle  *string
		Foreground string
	}
	Scope json.RawMessage
}

func Load(source fs.FS, filename string) (*syntax.Theme, error) {
	var theme syntax.Theme
	if err := loadFile(&theme, source, path.Clean(filename), make(map[string]bool)); err != nil {
		return nil, err
	}
	if theme.Name == "" {
		theme.Name = strings.TrimSuffix(path.Base(filename), path.Ext(filename))
	}
	return &theme, nil
}

func loadFile(theme *syntax.Theme, source fs.FS, filename string, visiting map[string]bool) error {
	if visiting[filename] {
		return fmt.Errorf("theme include cycle at %q", filename)
	}
	visiting[filename] = true
	data, err := fs.ReadFile(source, filename)
	if err != nil {
		return err
	}
	var file themeFile
	if err := decodeJSON(data, &file); err != nil {
		return fmt.Errorf("theme %s: %w", filename, err)
	}
	if file.Include != "" {
		if err := loadFile(theme, source, path.Join(path.Dir(filename), file.Include), visiting); err != nil {
			return err
		}
	}
	if file.Name != "" {
		theme.Name = file.Name
	}
	if file.Type != "" {
		theme.Type = file.Type
	}
	for name, value := range file.Colors {
		color, err := parseColor(value)
		if err != nil {
			return fmt.Errorf("theme %s, %s: %w", filename, name, err)
		}
		if field := colorField(&theme.Colors, name); field != nil {
			*field = &color
		} else {
			theme.Colors.Custom = append(theme.Colors.Custom, syntax.NamedColor{Name: name, Color: color})
		}
		if name == "editor.foreground" {
			theme.BaseForeground = &color
		}
	}
	for _, rule := range file.TokenColors {
		if err := rule.apply(theme); err != nil {
			return fmt.Errorf("theme %s: %w", filename, err)
		}
	}
	return nil
}

func parseColor(value string) (syntax.Color, error) {
	if !strings.HasPrefix(value, "#") || strings.TrimSpace(value) != value {
		return syntax.Color{}, fmt.Errorf("invalid theme color %q", value)
	}
	color, err := style.ParseColor(value)
	return syntax.Color(color), err
}

func (rule *tokenRule) apply(theme *syntax.Theme) error {
	var compiled syntax.ThemeRule
	if rule.Settings.Foreground != "" {
		color, err := parseColor(rule.Settings.Foreground)
		if err != nil {
			return err
		}
		compiled.Foreground = &color
	}
	if rule.Settings.FontStyle != nil {
		var flags syntax.FontStyle
		for flag := range strings.FieldsSeq(*rule.Settings.FontStyle) {
			switch flag {
			case "italic":
				flags |= syntax.Italic
			case "bold":
				flags |= syntax.Bold
			case "underline":
				flags |= syntax.Underline
			case "strikethrough":
				flags |= syntax.Strikethrough
			default:
				return fmt.Errorf("invalid fontStyle %q", flag)
			}
		}
		compiled.FontStyle = &flags
	}
	if len(rule.Scope) == 0 || string(rule.Scope) == "null" {
		if compiled.Foreground != nil {
			theme.BaseForeground = compiled.Foreground
		}
		if compiled.FontStyle != nil {
			theme.BaseFontStyle = *compiled.FontStyle
		}
		return nil
	}
	var scopes []string
	if rule.Scope[0] == '"' {
		var scope string
		if err := json.Unmarshal(rule.Scope, &scope); err != nil {
			return err
		}
		scopes = []string{scope}
	} else if err := json.Unmarshal(rule.Scope, &scopes); err != nil {
		return err
	}
	for _, group := range scopes {
		for selector := range strings.SplitSeq(group, ",") {
			include, exclude, _ := strings.Cut(selector, " - ")
			fields := strings.Fields(include)
			if len(fields) == 0 {
				continue
			}
			compiled.Scope, compiled.Parents = fields[len(fields)-1], fields[:len(fields)-1]
			compiled.Exclude = nil
			for part := range strings.SplitSeq(exclude, " - ") {
				compiled.Exclude = append(compiled.Exclude, strings.Fields(part)...)
			}
			theme.Rules = append(theme.Rules, compiled)
		}
	}
	return nil
}

func ParseDefinitions(data []byte) (*syntax.Definitions, error) {
	var file struct{ Captures, SourceScopes map[string]string }
	if err := decodeJSON(data, &file); err != nil {
		return nil, err
	}
	return &syntax.Definitions{Captures: scopeMappings(file.Captures), SourceScopes: scopeMappings(file.SourceScopes)}, nil
}

func scopeMappings(values map[string]string) []syntax.ScopeMapping {
	scopes := make([]syntax.ScopeMapping, 0, len(values))
	for name, scope := range values {
		scopes = append(scopes, syntax.ScopeMapping{Name: name, Scope: scope})
	}
	return scopes
}
