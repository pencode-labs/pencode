package workbench

import (
	"math"
	"os"
	"strings"
	"testing"

	"github.com/onix-engine/onix/font"
	"github.com/onix-engine/onix/html/css"
	"github.com/onix-engine/onix/html/layout"
	"github.com/onix-engine/onix/html/parse"
	"github.com/onix-engine/onix/html/style"
)

func codexChatLayoutResources(t *testing.T) (*css.Stylesheet, *font.Face) {
	t.Helper()
	chatCSS, err := os.ReadFile("../extensions/codex/resources/chat.css")
	if err != nil {
		t.Fatal(err)
	}
	sheet, err := css.Parse(string(chatCSS))
	if err != nil {
		t.Fatal(err)
	}
	face, err := font.LoadDefault()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = face.Close() })
	return sheet, face
}

func TestCodexTableInlineCodeWrapsOnlyWhenNeeded(t *testing.T) {
	sheet, face := codexChatLayoutResources(t)
	root, err := parse.Parse(`<article class="codex-chat"><section class="codex-message">
		<table id="table"><thead><tr><th>对象字段</th><th style="text-align:right">实例数</th><th style="text-align:right">内存占用</th></tr></thead>
		<tbody><tr><td><code id="field">SutraMethodGradeConf-&gt;upgradeCost</code></td><td style="text-align:right">10,343</td><td style="text-align:right">6.543 MiB</td></tr></tbody></table>
	</section></article>`)
	if err != nil {
		t.Fatal(err)
	}
	tableNode := root.FindByID("table")
	fieldNode := tableNode.FindByID("field")
	var cache layout.Cache
	for _, width := range []float64{860, 520, 320} {
		computed, err := style.ComputeFresh(root, sheet, style.Viewport{Width: width, Height: 600}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cache.Update(root, computed, face, nil, width, 600, nil, nil, false, true); err != nil {
			t.Fatal(err)
		}
		message := cache.BoxForNode(tableNode.Parent)
		table := cache.BoxForNode(tableNode)
		field := cache.BoxForNode(fieldNode)
		if message == nil || table == nil || field == nil || len(field.TextFragments) == 0 {
			t.Fatal("missing table or inline field layout")
		}
		if math.Abs(table.Content.Width-message.Content.Width) > .01 {
			t.Errorf("viewport %g: table width %g, want message width %g", width, table.Content.Width, message.Content.Width)
		}
		if lines := field.TextFragments[len(field.TextFragments)-1].Line + 1; (lines > 1) != (width == 320) {
			t.Errorf("viewport %g: unexpected field wrapping across %d lines", width, lines)
		}
	}
}

func TestCodexInlineCodeSpacingAndWrapping(t *testing.T) {
	sheet, face := codexChatLayoutResources(t)
	for _, text := range []string{"conf_wi", "<strong>conf_wi</strong>", strings.Repeat("game-common/app/", 8)} {
		t.Run(text, func(t *testing.T) {
			root, err := parse.Parse(`<article class="codex-chat"><p id="paragraph" style="width:240px"><span id="before">当前使用</span><code id="code">` + text + `</code><span id="after">分支</span></p></article>`)
			if err != nil {
				t.Fatal(err)
			}
			computed, err := style.Compute(root, sheet)
			if err != nil {
				t.Fatal(err)
			}
			box, err := layout.BuildWithFonts(root, computed, face, nil, 720, 600)
			if err != nil {
				t.Fatal(err)
			}
			var paragraph, code *layout.Box
			var before, after layout.TextFragment
			var visit func(*layout.Box)
			visit = func(box *layout.Box) {
				switch box.Node.AttrValue("id") {
				case "paragraph":
					paragraph = box
				case "code":
					code = box
				}
				for _, fragment := range box.TextFragments {
					switch fragment.Node.Parent.AttrValue("id") {
					case "before":
						before = fragment
					case "after":
						if after.Node == nil {
							after = fragment
						}
					}
				}
				for _, child := range box.Children {
					visit(child)
				}
			}
			visit(box)
			if paragraph == nil || code == nil || len(code.TextFragments) == 0 {
				t.Fatal("missing padded inline code layout")
			}
			bounds := code.BorderBox()
			if strings.HasPrefix(text, "game-common/") {
				if len(code.TextFragments) < 2 || code.TextFragments[len(code.TextFragments)-1].Line == 0 {
					t.Fatal("long inline code did not wrap")
				}
				if bounds.X-4 < paragraph.Content.X-.01 || bounds.X+bounds.Width+4 > paragraph.Content.X+paragraph.Content.Width+.01 {
					t.Fatalf("inline code margins overflow paragraph: code=%+v paragraph=%+v", bounds, paragraph.Content)
				}
				return
			}
			first := code.TextFragments[0]
			last := code.TextFragments[len(code.TextFragments)-1]
			for name, gap := range map[string]float64{
				"left margin":   bounds.X - before.Rect.X - before.Rect.Width,
				"right margin":  after.Rect.X - bounds.X - bounds.Width,
				"left padding":  first.Rect.X - bounds.X,
				"right padding": bounds.X + bounds.Width - last.Rect.X - last.Rect.Width,
			} {
				want := 4.0
				if strings.HasSuffix(name, "padding") {
					want = 6
				}
				if math.Abs(gap-want) > .01 {
					t.Errorf("%s = %g, want %g", name, gap, want)
				}
			}
			if math.Abs(first.Glyphs[0].Y-before.Glyphs[0].Y) > .01 || math.Abs(first.Glyphs[0].Y-after.Glyphs[0].Y) > .01 {
				t.Fatal("inline code no longer shares the surrounding text baseline")
			}
		})
	}
}
