package workbench

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/eugenioenko/regexp2/v2"
)

//go:embed vscode_indentation.json
var vscodeIndentation string

type indentPattern struct{ *regexp2.Regexp }

func (pattern *indentPattern) UnmarshalJSON(data []byte) error {
	var spec struct{ Pattern, Flags string }
	if data[0] == '"' {
		if err := json.Unmarshal(data, &spec.Pattern); err != nil {
			return err
		}
	} else if err := json.Unmarshal(data, &spec); err != nil {
		return err
	}
	options := regexp2.ECMAScript
	if strings.Contains(spec.Flags, "i") {
		options |= regexp2.IgnoreCase
	}
	expression, err := regexp2.Compile(spec.Pattern, options)
	if err != nil {
		return err
	}
	expression.MatchTimeout = 5 * time.Millisecond
	pattern.Regexp = expression
	return nil
}

func (pattern indentPattern) matches(line string) bool {
	if pattern.Regexp == nil {
		return false
	}
	ok, _ := pattern.MatchString(line)
	return ok
}

type editorEnterAction struct {
	Indent, AppendText string
	RemoveText         int
}

type editorEnterRule struct {
	BeforeText, AfterText, PreviousLineText indentPattern
	Action                                  editorEnterAction
}

type editorIndentRules struct {
	IncreaseIndentPattern, DecreaseIndentPattern indentPattern
	IndentNextLinePattern, UnIndentedLinePattern indentPattern
}

type editorLanguageIndent struct {
	IndentationRules *editorIndentRules
	Brackets         [][2]string
	OnEnterRules     []editorEnterRule
}

var defaultLanguageIndent = editorLanguageIndent{Brackets: [][2]string{{"(", ")"}, {"{", "}"}, {"[", "]"}}}

func (language *editorLanguageIndent) enterAction(previous, before, after string) editorEnterAction {
	for _, rule := range language.OnEnterRules {
		if rule.BeforeText.matches(before) &&
			(rule.AfterText.Regexp == nil || rule.AfterText.matches(after)) &&
			(rule.PreviousLineText.Regexp == nil || rule.PreviousLineText.matches(previous)) {
			return rule.Action
		}
	}
	before = strings.TrimRightFunc(before, unicode.IsSpace)
	after = strings.TrimLeftFunc(after, unicode.IsSpace)
	var action editorEnterAction
	for _, pair := range language.Brackets {
		if pair[0] != "" && strings.HasSuffix(before, pair[0]) {
			if pair[1] != "" && strings.HasPrefix(after, pair[1]) {
				return editorEnterAction{Indent: "indentOutdent"}
			}
			action.Indent = "indent"
		}
	}
	return action
}

type editorIndentCatalog struct {
	names, extensions map[string]func() *editorLanguageIndent
}

var editorIndentLanguages = sync.OnceValue(func() editorIndentCatalog {
	var data struct {
		Languages map[string]json.RawMessage
	}
	if err := json.Unmarshal([]byte(vscodeIndentation), &data); err != nil {
		panic(fmt.Errorf("read built-in indentation rules: %w", err))
	}
	catalog := editorIndentCatalog{
		names:      make(map[string]func() *editorLanguageIndent),
		extensions: make(map[string]func() *editorLanguageIndent),
	}
	ids := make([]string, 0, len(data.Languages))
	for id := range data.Languages {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		config := data.Languages[id]
		var files struct{ Filenames, Extensions []string }
		if err := json.Unmarshal(config, &files); err != nil {
			panic(fmt.Errorf("read indentation rules for %s: %w", id, err))
		}
		load := sync.OnceValue(func() *editorLanguageIndent {
			rules := defaultLanguageIndent
			// Decode into an empty slice so JSON cannot overwrite shared bracket pairs.
			rules.Brackets = nil
			if err := json.Unmarshal(config, &rules); err != nil {
				panic(fmt.Errorf("compile indentation rules for %s: %w", id, err))
			}
			if rules.Brackets == nil {
				rules.Brackets = defaultLanguageIndent.Brackets
			}
			return &rules
		})
		for _, name := range files.Filenames {
			catalog.names[strings.ToLower(name)] = load
		}
		for _, extension := range files.Extensions {
			catalog.extensions[strings.ToLower(extension)] = load
		}
	}
	return catalog
})

func editorIndentLanguage(path string) *editorLanguageIndent {
	catalog := editorIndentLanguages()
	name := strings.ToLower(filepath.Base(path))
	if rules := catalog.names[name]; rules != nil {
		return rules()
	}
	for dot := strings.IndexByte(name, '.'); dot >= 0; dot = strings.IndexByte(name, '.') {
		if rules := catalog.extensions[name[dot:]]; rules != nil {
			return rules()
		}
		name = name[dot+1:]
	}
	return &defaultLanguageIndent
}
