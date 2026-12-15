package workbench

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/onix-engine/onix/font"
	"github.com/onix-engine/onix/html/css"
	"github.com/onix-engine/onix/html/layout"
	"github.com/onix-engine/onix/html/parse"
	"github.com/onix-engine/onix/html/style"
	uinode "github.com/onix-engine/onix/scene/node"
	"github.com/onix-engine/onix/syntax"
	"github.com/pencode-labs/pencode/peb"
)

func TestMarkdownPreviewImagesFitEditor(t *testing.T) {
	previewCSS, err := os.ReadFile("../extensions/markdown-preview/resources/editor.css")
	if err != nil {
		t.Fatal(err)
	}
	root, err := parse.Parse(`<section id="pane"><article class="markdown-preview">
		<p><a href="demo/"><img src="peb:hero" width="1280" height="800"></a></p>
		<table><tr><td><img src="peb:hero" width="1280" height="800"></td><td>Demo</td></tr></table>
		<p><img src="peb:badge" width="64" height="40"></p>
	</article></section>`)
	if err != nil {
		t.Fatal(err)
	}
	sheet, err := css.Parse(string(previewCSS) + `#pane { height: 300px; overflow: auto; }`)
	if err != nil {
		t.Fatal(err)
	}
	computed, err := style.Compute(root, sheet)
	if err != nil {
		t.Fatal(err)
	}
	face, err := font.LoadDefault()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = face.Close() })
	cache := layout.Cache{ReserveScrollbarSpace: true}
	for _, width := range []float64{1440, 480, 960} {
		box, err := cache.Update(root, computed, face, nil, width, 600, nil, nil, false, false)
		if err != nil {
			t.Fatal(err)
		}
		images := 0
		var check func(*layout.Box)
		check = func(b *layout.Box) {
			if b.Node.AttrValue("id") == "pane" && b.ScrollWidth > b.ScrollportBox().Width {
				t.Errorf("editor width %g has horizontal overflow %g", width, b.ScrollWidth-b.ScrollportBox().Width)
			}
			if b.Node.Data == "article" && b.BorderBox().Width != b.Parent.Content.Width {
				t.Errorf("preview width %g, available %g", b.BorderBox().Width, b.Parent.Content.Width)
			}
			for _, image := range b.ImageFragments {
				images++
				intrinsic := 1280.0
				if image.Node.AttrValue("src") == "peb:badge" {
					intrinsic = 64
				}
				want := min(intrinsic, b.Content.Width)
				if want <= 0 || image.Rect.Width != want || math.Abs(image.Rect.Height-want*5/8) > .01 {
					t.Errorf("editor width %g: image %s = %+v, want %g × %g", width, image.Node.AttrValue("src"), image.Rect, want, want*5/8)
				}
			}
			for _, child := range b.Children {
				check(child)
			}
		}
		check(box)
		if images != 3 {
			t.Fatalf("editor width %g: found %d images, want 3", width, images)
		}
	}
}

func TestMarkdownPreviewCodeWhitespaceLayout(t *testing.T) {
	previewCSS, err := os.ReadFile("../extensions/markdown-preview/resources/editor.css")
	if err != nil {
		t.Fatal(err)
	}
	root, err := parse.Parse("<article class=\"markdown-preview\"><pre><code><span class=\"tok-keyword\">a</span>  <span>b</span>\n    <span>c</span>\n\n\t<span>d</span></code></pre><p><code><span>e</span>  <span>f</span></code></p></article>")
	if err != nil {
		t.Fatal(err)
	}
	sheet, err := css.Parse(string(previewCSS))
	if err != nil {
		t.Fatal(err)
	}
	computed, err := style.Compute(root, sheet)
	if err != nil {
		t.Fatal(err)
	}
	face, err := font.LoadDefault()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = face.Close() })
	box, err := layout.BuildWithFonts(root, computed, face, nil, 800, 600)
	if err != nil {
		t.Fatal(err)
	}
	fragments := make(map[string]layout.TextFragment)
	var collect func(*layout.Box)
	collect = func(box *layout.Box) {
		for _, fragment := range box.TextFragments {
			if strings.Contains("abcdef", fragment.Text) && fragment.Text != "" {
				fragments[fragment.Text] = fragment
			}
		}
		for _, child := range box.Children {
			collect(child)
		}
	}
	collect(box)
	if len(fragments) != 6 {
		t.Fatalf("missing code text: %v", fragments)
	}
	a, b, c, d, e, f := fragments["a"], fragments["b"], fragments["c"], fragments["d"], fragments["e"], fragments["f"]
	if gap := b.Rect.X - a.Rect.X - a.Rect.Width; gap <= 0 || math.Abs(c.Rect.X-a.Rect.X-2*gap) > .01 {
		t.Fatalf("consecutive block spaces collapsed: gap=%g", gap)
	}
	if c.Rect.X <= a.Rect.X || d.Rect.X <= c.Rect.X {
		t.Fatalf("space or tab indentation collapsed: a=%v c=%v d=%v", a.Rect, c.Rect, d.Rect)
	}
	lineHeight := c.Rect.Y - a.Rect.Y
	if lineHeight <= 0 || math.Abs(d.Rect.Y-c.Rect.Y-2*lineHeight) > .01 {
		t.Fatalf("code newlines or blank line collapsed: a=%v c=%v d=%v", a.Rect, c.Rect, d.Rect)
	}
	if gap := f.Rect.X - e.Rect.X - e.Rect.Width; gap <= 0 {
		t.Fatalf("consecutive inline spaces collapsed: gap=%g", gap)
	}
}

func TestMarkdownPreviewStylesFollowWorkbenchTheme(t *testing.T) {
	workbenchCSS, err := os.ReadFile("../resources/workbench/assets/ui/pencode.css")
	if err != nil {
		t.Fatal(err)
	}
	previewCSS, err := os.ReadFile("../extensions/markdown-preview/resources/editor.css")
	if err != nil {
		t.Fatal(err)
	}
	model := &workspaceModel{}
	document := &pencodeCustomDocument{model: model}
	view := &peb.EditorView{HTML: `<article class="markdown-preview" data-ref="preview">
		<h1 data-ref="first-heading">Pencode</h1><a data-ref="link" href="https://example.com">Link</a><table data-ref="table"><thead><tr><th data-ref="header">Title</th></tr></thead><tbody><tr><td data-ref="cell"><a href="shot.webp"><img data-ref="screenshot" src="peb:shot" width="400" height="250"></a></td></tr></tbody></table><pre><code><span data-ref="syntax-keyword" class="tok-keyword">return</span> <span data-ref="syntax-string" class="tok-string">value</span> <span data-ref="syntax-number" class="tok-number">42</span><span data-ref="syntax-comment" class="tok-comment">comment</span><span data-ref="syntax-type" class="tok-type">Type</span><span data-ref="syntax-function" class="tok-function">fn</span><span data-ref="syntax-operator" class="tok-operator">+</span></code></pre><div class="mermaid"><div class="diagram" style="width:200px;height:100px"><div class="diagram-node" data-ref="diagram-node" style="left:10px;top:10px;width:80px;height:42px"></div><div class="diagram-node diagram-decision" data-ref="diagram-decision" style="left:110px;top:10px;width:80px;height:42px"></div><span class="diagram-label diagram-edge-label" data-ref="diagram-edge" style="left:100px;top:70px">是</span><span class="diagram-label" data-ref="diagram-label" style="left:100px;top:50px;transform:translateX(-50%);">中文标签</span></div></div></article>`, CSS: string(previewCSS)}
	headingScales := [...]float64{2, 1.75, 1.5, 1.25, 1.125, 1}
	for i := range headingScales {
		view.HTML = strings.Replace(view.HTML, "</article>", fmt.Sprintf(`<h%d data-ref="heading-%d">标题 <span data-ref="heading-%d-text">文字</span></h%d></article>`, i+1, i+1, i+1, i+1), 1)
	}
	syntaxScopes := map[string]string{
		"syntax-keyword": "keyword", "syntax-string": "string", "syntax-number": "constant.numeric",
		"syntax-comment": "comment", "syntax-type": "entity.name.type", "syntax-function": "entity.name.function", "syntax-operator": "keyword.operator",
	}
	for _, id := range []string{"dark-plus", "light-plus", "monokai"} {
		t.Run(id, func(t *testing.T) {
			theme, err := syntax.BuiltinTheme(id)
			if err != nil {
				t.Fatal(err)
			}
			prepared, err := preparePencodeTheme(id, theme, string(workbenchCSS))
			if err != nil {
				t.Fatal(err)
			}
			model.workbenchTheme = &prepared
			if document.view == nil {
				err = document.setView(view)
			} else {
				err = document.syncTheme()
			}
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(document.definition.CSS, "var(") {
				t.Fatal("unresolved preview theme colors", document.definition.CSS)
			}
			root, err := parse.Parse(view.HTML)
			if err != nil {
				t.Fatal(err)
			}
			// Mounting a scoped component adds this class to every element.
			scope := regexp.MustCompile(`onix-scope-[0-9a-f]+`).FindString(document.definition.CSS)
			if scope == "" {
				t.Fatal("preview stylesheet is not scoped")
			}
			var addScope func(*uinode.Node)
			addScope = func(node *uinode.Node) {
				if node.Type == uinode.ElementNode {
					node.SetAttr("class", node.AttrValue("class")+" "+scope)
				}
				for _, child := range node.Children {
					addScope(child)
				}
			}
			addScope(root)
			sheet, err := css.Parse(document.definition.CSS)
			if err != nil {
				t.Fatal(err)
			}
			computed, err := style.ComputeFresh(root, sheet, style.Viewport{Width: 800, Height: 600}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			for node, value := range computed {
				ref, _ := node.Attr("data-ref")
				if strings.HasPrefix(ref, "heading-") {
					level := int(ref[len("heading-")] - '1')
					wantSize := style.LengthPx(16 * headingScales[level])
					if value.FontSize != wantSize || value.FontWeight != style.Number(700) {
						t.Errorf("%s font = %v/%v, want %v/bold", ref, value.FontSize, value.FontWeight, wantSize)
					}
					if node.Data != "span" && value.Margin.Top != style.LengthPx(24) {
						t.Errorf("%s top margin = %v, want 24px", ref, value.Margin.Top)
					}
				}
				if scope := syntaxScopes[ref]; scope != "" {
					want := style.ColorValue(style.Color(theme.Resolve(scope).Foreground))
					if value.Color != want {
						t.Fatalf("%s color = %v, want editor syntax color %v", ref, value.Color, want)
					}
				}
				switch ref {
				case "preview":
					if value.Padding.Top != style.LengthPx(12) {
						t.Errorf("preview top padding = %v, want 12px", value.Padding.Top)
					}
				case "first-heading":
					if value.Margin.Top != style.LengthPx(0) {
						t.Errorf("first heading top margin = %v, want 0px", value.Margin.Top)
					}
				case "diagram-label":
					want, err := style.ParseColor(fmt.Sprintf("color-mix(in srgb, %s 65%%, %s)", theme.Colors.TextLinkForeground.Hex(), theme.EditorForeground().Hex()))
					if err != nil || value.Color != style.ColorValue(want) || value.FontWeight.Number != 600 {
						t.Fatalf("diagram label does not follow theme: %v, %v", value.Color, err)
					}
				case "diagram-decision":
					if value.BorderWidth.Top != style.LengthPx(0) || value.BackgroundColor.Color.A != 0 {
						t.Fatal("native decision surface hides the rasterized dashed outline")
					}
				case "diagram-node", "diagram-edge":
					if value.BorderWidth.Top != style.LengthPx(1) || value.BorderStyle.Top != style.Keyword("solid") || value.BorderRadius.TopLeft != (style.Radius{Horizontal: style.LengthPx(16), Vertical: style.LengthPx(16)}) {
						t.Fatalf("%s lost its rounded border: %v %v %v", ref, value.BorderWidth.Top, value.BorderStyle.Top, value.BorderRadius.TopLeft)
					}
					background := style.Color(theme.EditorBackground())
					if ref == "diagram-node" {
						var err error
						background, err = style.ParseColor(fmt.Sprintf("color-mix(in srgb, %s 22%%, %s)", theme.Colors.ButtonBackground.Hex(), theme.EditorBackground().Hex()))
						if err != nil {
							t.Fatal(err)
						}
					}
					if value.BackgroundColor != style.ColorValue(background) {
						t.Fatalf("%s background does not follow theme: %v, want %v", ref, value.BackgroundColor, background)
					}
				case "screenshot":
					hovered, err := style.ComputeFresh(root, sheet, style.Viewport{Width: 800, Height: 600}, &css.State{Hovered: node}, nil)
					if err != nil {
						t.Fatal(err)
					}
					link := hovered[node.Parent]
					if background := link.BackgroundColor.Color; background.A != 0 {
						t.Errorf("hovering the linked screenshot paints a background over it: %v", background)
					}
					if link.Color == computed[node.Parent].Color {
						t.Error("the preview link has no hover color feedback")
					}
				case "link":
					linkColor := style.ColorValue(style.Color(*theme.Colors.TextLinkForeground))
					if value.Color != linkColor || value.FontWeight.Number != 600 || value.BorderWidth.Bottom != style.LengthPx(1) || value.BorderStyle.Bottom != style.Keyword("solid") || value.BorderColor.Bottom != linkColor {
						t.Fatalf("link has no visible click styling: color=%v weight=%v underline=%v", value.Color, value.FontWeight, value.BorderColor.Bottom)
					}
				case "table", "header", "cell":
					widths, borders, colors := [2]style.Value{value.BorderWidth.Right, value.BorderWidth.Bottom}, [2]style.Value{value.BorderStyle.Right, value.BorderStyle.Bottom}, [2]style.Value{value.BorderColor.Right, value.BorderColor.Bottom}
					if ref == "table" {
						widths, borders, colors = [2]style.Value{value.BorderWidth.Top, value.BorderWidth.Left}, [2]style.Value{value.BorderStyle.Top, value.BorderStyle.Left}, [2]style.Value{value.BorderColor.Top, value.BorderColor.Left}
					}
					for i := range widths {
						if widths[i] != style.LengthPx(1) || borders[i] != style.Keyword("solid") || colors[i] != style.ColorValue(style.Color(*theme.Colors.EditorWidgetBorder)) {
							t.Fatalf("%s border %d is not visible: %v %v %v", ref, i, widths[i], borders[i], colors[i])
						}
					}
				}
			}
		})
	}
}
