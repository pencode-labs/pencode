package workbench

import (
	"bytes"
	"io"
	"syscall/js"
	"testing"
)

func TestBrowserFileDragEvents(t *testing.T) {
	target := js.Global().Get("EventTarget")
	window, canvas := target.New(), target.New()
	m := &workspaceModel{}
	s := &Session{active: &Mod{model: m}}
	var x, y float64
	unbind := s.bindBrowserDrop(window, canvas, func(px, py float64) (float64, float64) {
		x, y = px, py
		return px, py
	})
	dispatch := func(name, kind string) js.Value {
		event := js.Global().Get("Event").New(name, map[string]any{"cancelable": true})
		event.Set("clientX", 50)
		event.Set("clientY", 80)
		event.Set("dataTransfer", map[string]any{"types": []any{kind}, "items": []any{}})
		canvas.Call("dispatchEvent", event)
		return event
	}
	if dispatch("dragover", "text/plain").Get("defaultPrevented").Bool() || x != 0 {
		t.Fatal("text drag started a file preview")
	}
	event := dispatch("dragover", "Files")
	if x != 50 || y != 80 || !event.Get("defaultPrevented").Bool() || event.Get("dataTransfer").Get("dropEffect").String() != "copy" {
		t.Fatal("file hover was not forwarded as a copy")
	}
	for _, name := range []string{"dragleave", "blur", "drop"} {
		m.fileDrag.active = true
		if name == "blur" {
			window.Call("dispatchEvent", js.Global().Get("Event").New(name))
		} else {
			dispatch(name, "Files")
		}
		if m.fileDrag.active {
			t.Fatalf("%s left the preview visible", name)
		}
	}
	unbind()
	if dispatch("dragover", "Files").Get("defaultPrevented").Bool() {
		t.Fatal("hover listener survived unbind")
	}
}

func TestBrowserFileReadsBinarySlices(t *testing.T) {
	data := []byte{0, 255, 1, 2, 128}
	array := js.Global().Get("Uint8Array").New(len(data))
	js.CopyBytesToJS(array, data)
	blob := js.Global().Get("Blob").New([]any{array})
	f := browserFile{file: blob}
	var got [5]byte
	if _, err := io.ReadFull(&f, got[:2]); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(&f, got[2:]); err != nil || !bytes.Equal(got[:], data) {
		t.Fatalf("browser slices: %v, %v", got, err)
	}
}
