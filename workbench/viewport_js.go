package workbench

import "syscall/js"

// Onix creates the viewport tag when opening its canvas. Render at logical
// CSS pixels on high-density screens and follow the on-screen keyboard even
// when only the visual viewport is resized.
func (s *Session) BindBrowserViewport(logicalXY func(float64, float64) (float64, float64)) func() {
	window := js.Global()
	doc := window.Get("document")
	doc.Call("querySelector", "meta[name=viewport]").Set("content", "width=device-width, initial-scale=1, viewport-fit=contain, interactive-widget=resizes-content")
	canvas := doc.Call("querySelector", "canvas")
	unbindDrop := s.bindBrowserDrop(window, canvas, logicalXY)
	paste := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if s.browserAttachments(args[0].Get("clipboardData"), 0, 0, true) {
			args[0].Call("preventDefault")
			args[0].Call("stopPropagation")
		}
		return nil
	})
	doc.Call("addEventListener", "paste", paste, true)
	style := canvas.Get("style")
	style.Set("maxWidth", "100vw")
	style.Set("maxHeight", "100vh")
	style.Set("touchAction", "none")
	// Onix handles touch directly. Suppress the synthesized mouse click so a
	// single tap cannot hit a second control after the drawer moves.
	touchEnd := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if args[0].Get("cancelable").Bool() {
			args[0].Call("preventDefault")
		}
		return nil
	})
	canvas.Call("addEventListener", "touchend", touchEnd, map[string]any{"passive": false})
	doc.Call("querySelector", "textarea").Get("style").Set("fontSize", "16px")
	viewport := window.Get("visualViewport")
	s.visualHeight = float32(viewport.Get("height").Float())
	resize := js.FuncOf(func(js.Value, []js.Value) any {
		s.visualHeight = float32(viewport.Get("height").Float())
		if s.active != nil {
			s.active.model.app.RequestRender()
		}
		return nil
	})
	viewport.Call("addEventListener", "resize", resize)
	return func() {
		unbindDrop()
		doc.Call("removeEventListener", "paste", paste, true)
		paste.Release()
		canvas.Call("removeEventListener", "touchend", touchEnd)
		touchEnd.Release()
		viewport.Call("removeEventListener", "resize", resize)
		resize.Release()
	}
}
