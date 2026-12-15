package workbench

import (
	"slices"
	"strings"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/graphics"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/syntax"
	"github.com/onix-engine/onix/text/piecetree"
	engineui "github.com/onix-engine/onix/ui"
)

// Entries follow source order; Pair indexes the matching entry, or is -1.
type pencodeBracket struct {
	Offset, Pair int
}

type pencodeBracketIndex struct {
	source piecetree.Snapshot
	items  []pencodeBracket
	spans  []scene.TextSpan2D
	paint  pencodeOverlayKey
	match  [2]int
}

// A paint revision is required as reusable span buffers can change in place.
type pencodeOverlayKey struct {
	base               *scene.TextSpan2D
	theme              *pencodeTheme
	source             piecetree.Snapshot
	count              int
	paint, semantic    uint64
	diagnostics        uint64
	start, end         int
	linkStart, linkEnd int
	unusedForeground   graphics.ColorRGBA
	linked             bool
}

func pencodeOverlayPaintKey[V piecetree.Value](model *workspaceModel, inputSource V, base []scene.TextSpan2D, start, end int) pencodeOverlayKey {
	source := piecetree.Text(inputSource)
	key := pencodeOverlayKey{source: source, count: len(base), paint: model.highlightPaintRevision, semantic: model.semanticPaintRevision, theme: model.workbenchTheme, start: start, end: end}
	hover := &model.languageUI.hover
	if hover.link && hover.file == model.activeFile() && hover.content == source {
		key.linked, key.linkStart, key.linkEnd = true, hover.start, hover.end
	}
	if len(base) > 0 {
		key.base = &base[0]
	}
	return key
}

func (index *pencodeBracketIndex) set[V piecetree.Value](source V, items []pencodeBracket) {
	index.source = piecetree.Text(source)
	index.items = append(index.items[:0], items...)
	index.paint = pencodeOverlayKey{}
	index.match = [2]int{}
}

func (index *pencodeBracketIndex) search(offset int) (int, bool) {
	return slices.BinarySearchFunc(index.items, offset, func(bracket pencodeBracket, offset int) int {
		return bracket.Offset - offset
	})
}

func (index *pencodeBracketIndex) codeBracket(source piecetree.Snapshot, offset int) bool {
	// A newly typed brace can precede the asynchronous syntax update.
	if index.source != source {
		return true
	}
	_, found := index.search(offset)
	return found
}

func pencodeBracketMate(character byte) byte {
	switch character {
	case '(':
		return ')'
	case '[':
		return ']'
	case '{':
		return '}'
	}
	return 0
}

func pencodeBracketIgnored(capture string) bool {
	return capture == "escape" || strings.HasPrefix(capture, "escape.") ||
		capture == "character" || strings.HasPrefix(capture, "character.") ||
		capture == "string" || strings.HasPrefix(capture, "string.") ||
		capture == "comment" || strings.HasPrefix(capture, "comment.")
}

// The syntax tokens and source are consumed together, so brackets in strings,
// character literals and comments never affect code nesting.
type pencodeBracketBuilder struct {
	items []pencodeBracket
	stack []int
	token int
}

func (builder *pencodeBracketBuilder) add[V piecetree.Value](value V, tokens syntax.TokenSet, offset int, character rune) {
	source := piecetree.Text(value)
	if character != '(' && character != ')' && character != '[' && character != ']' && character != '{' && character != '}' {
		return
	}
	for builder.token < len(tokens.Ranges) && int(tokens.Ranges[builder.token].End) <= offset {
		builder.token++
	}
	if builder.token < len(tokens.Ranges) && int(tokens.Ranges[builder.token].Start) <= offset && pencodeBracketIgnored(tokens.Kinds[tokens.Ranges[builder.token].Kind].Capture) {
		return
	}
	current := len(builder.items)
	builder.items = append(builder.items, pencodeBracket{Offset: offset, Pair: -1})
	if pencodeBracketMate(byte(character)) != 0 {
		builder.stack = append(builder.stack, current)
		return
	}
	if len(builder.stack) == 0 {
		return
	}
	last := builder.stack[len(builder.stack)-1]
	if pencodeBracketMate(source.ByteAt(builder.items[last].Offset)) != byte(character) {
		// Do not create crossing pairs in incomplete or malformed code.
		builder.stack = builder.stack[:0]
		return
	}
	builder.stack = builder.stack[:len(builder.stack)-1]
	builder.items[last].Pair, builder.items[current].Pair = current, last
}

func (index *pencodeBracketIndex) highlight(field engineui.TextField, model *workspaceModel, base []scene.TextSpan2D) []scene.TextSpan2D {
	index.match = [2]int{}
	if !field.Focused || field.Caret != field.Anchor || field.Composition != "" || index.source != field.Text() || len(index.items) == 0 || model.workbenchTheme == nil {
		return base
	}
	file := model.activeFile()
	if file == nil {
		return base
	}
	offset := file.snapshotBuffer().ByteOffset(field.Caret)
	item, found := index.search(offset)
	if !found {
		item--
		if item < 0 || index.items[item].Offset+1 != offset {
			return base
		}
	}
	pair := index.items[item].Pair
	if pair < 0 {
		return base
	}
	start, end := index.items[item].Offset, index.items[pair].Offset
	if start > end {
		start, end = end, start
	}
	index.match = [2]int{start, end}
	color := model.workbenchTheme.bracket
	key := pencodeOverlayPaintKey(model, field.Text(), base, start, end)
	if key == index.paint {
		return index.spans
	}
	overlay := [...]scene.TextSpan2D{{Start: start, End: start + 1, Color: color}, {Start: end, End: end + 1, Color: color}}
	index.spans = overlayLanguageSpans(index.spans[:0], base, overlay[:])
	index.paint = key
	return index.spans
}

type pencodeBracketBackground struct {
	layout              pencodeGutterLayoutKey
	entity              ecs.Entity
	match               [2]int
	spacing, lineHeight float32
}

func (editor *pencodeEditor) syncBracketBackground(world *module.Content, model *workspaceModel, text *scene.Text2D) {
	background := &editor.bracketBackground
	match := editor.brackets.match
	theme := model.workbenchTheme
	if match[0] == match[1] || model.settingsOpen || !model.textEditorActive() || theme == nil || theme.bracketBackground.A <= 0 || text == nil || text.Font == nil {
		world.SetIfChanged(background.entity, scene.Visibility{})
		background.layout = pencodeGutterLayoutKey{}
		return
	}
	stack, _ := world.Get[scene.UIStackIndex](editor.text)
	fill := scene.NewUIShape2D[scene.UIBackground](scene.RoundedRectShape2D(theme.bracketBackground, 0))
	if !world.IsAlive(background.entity) {
		bundle := ecs.NewBundle(8)
		bundle.Put(scene.UITransformFromXY(0, 0))
		bundle.Put(scene.UIGlobalTransform{})
		bundle.Put(scene.Parent{Entity: editor.text})
		bundle.Put(scene.AnchorTopLeft)
		bundle.Put(scene.Visibility{})
		bundle.Put(stack - 1)
		bundle.Put(fill)
		bundle.Put(make(scene.UIVisualRects2D, 0, len(match)))
		*background = pencodeBracketBackground{entity: world.Spawn(bundle)}
	}
	// Sharing the text entity's transform keeps the rectangles aligned and clipped during scrolling.
	world.SetIfChanged(background.entity, scene.Parent{Entity: editor.text})
	world.SetIfChanged(background.entity, stack-1)
	world.SetIfChanged(background.entity, fill)
	layout := gutterLayoutKey(text)
	if layout != background.layout || match != background.match || text.LetterSpacing != background.spacing || text.LineHeight != background.lineHeight {
		rects := world.Mut[scene.UIVisualRects2D](background.entity)
		*rects = (*rects)[:0]
		buffer := model.activeFile().snapshotBuffer()
		for _, offset := range match {
			start := buffer.RuneOffset(offset)
			for rect := range scene.TextSelectionRects2D(text, layout.value, start, start+1, 0, 0) {
				*rects = append(*rects, rect)
			}
		}
		background.layout, background.match = layout, match
		background.spacing, background.lineHeight = text.LetterSpacing, text.LineHeight
	}
	world.SetIfChanged(background.entity, scene.Visibility{Visible: true})
}
