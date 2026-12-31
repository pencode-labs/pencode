package workbench

import (
	"errors"
	"io"
	"io/fs"
	"path"
	"syscall/js"

	"github.com/pencode-labs/pencode/client"
	"github.com/pencode-labs/pencode/peb"
)

func (s *Session) bindBrowserDrop(window, canvas js.Value, logicalXY func(float64, float64) (float64, float64)) func() {
	over := js.FuncOf(func(_ js.Value, args []js.Value) any {
		event := args[0]
		transfer := event.Get("dataTransfer")
		if transfer.Truthy() && transfer.Get("types").Call("includes", "Files").Bool() {
			event.Call("preventDefault")
			transfer.Set("dropEffect", "copy")
			x, y := logicalXY(event.Get("clientX").Float(), event.Get("clientY").Float())
			s.HandleFileDrag(x, y, true)
		}
		return nil
	})
	leave := js.FuncOf(func(js.Value, []js.Value) any {
		s.HandleFileDrag(0, 0, false)
		return nil
	})
	canvas.Call("addEventListener", "dragover", over)
	canvas.Call("addEventListener", "dragleave", leave)
	window.Call("addEventListener", "blur", leave)
	drop := js.FuncOf(func(_ js.Value, args []js.Value) any {
		s.HandleFileDrag(0, 0, false)
		s.browserDrop(args[0], logicalXY)
		return nil
	})
	canvas.Call("addEventListener", "drop", drop)
	return func() {
		canvas.Call("removeEventListener", "dragover", over)
		over.Release()
		canvas.Call("removeEventListener", "dragleave", leave)
		window.Call("removeEventListener", "blur", leave)
		leave.Release()
		canvas.Call("removeEventListener", "drop", drop)
		drop.Release()
	}
}

// Onix only reports names on the web. Retain the browser handles during
// the drop event and read them lazily on the file worker, including retries.
func (s *Session) browserDrop(event js.Value, logicalXY func(float64, float64) (float64, float64)) {
	transfer := event.Get("dataTransfer")
	if !transfer.Truthy() {
		return
	}
	event.Call("preventDefault")
	event.Call("stopPropagation")
	x, y := logicalXY(event.Get("clientX").Float(), event.Get("clientY").Float())
	if s.browserAttachments(transfer, x, y, false) {
		return
	}
	items := transfer.Get("items")
	for i := range items.Length() {
		item := items.Index(i)
		if item.Get("kind").String() != "file" {
			continue
		}
		if item.Get("webkitGetAsEntry").Truthy() {
			if entry := item.Call("webkitGetAsEntry"); entry.Truthy() {
				s.queueTreeDrop(x, y, entry.Get("name").String(), browserUpload{directory: entry.Get("isDirectory").Bool(), write: func(u *client.Upload) error {
					return uploadBrowserEntry(u, "", entry)
				}})
				continue
			}
		}
		if file := item.Call("getAsFile"); file.Truthy() {
			s.queueTreeDrop(x, y, file.Get("name").String(), browserUpload{write: func(u *client.Upload) error {
				return uploadBrowserFile(u, "", file)
			}})
		}
	}
}

func (s *Session) browserAttachments(transfer js.Value, x, y float64, paste bool) bool {
	if s.active == nil || !transfer.Truthy() {
		return false
	}
	m := s.active.model
	files := transfer.Get("files")
	if !files.Truthy() || files.Length() == 0 {
		c := &m.fileClipboard
		if paste && c.text != "" && transfer.Call("getData", "text/plain").String() == c.text {
			if target, event := m.extensionFileTarget(0, 0, true); target != nil {
				target.attachProjectFiles(event, c.project, c.paths)
				return true
			}
		}
		return false
	}
	zoom := max(float32(m.settings.Zoom)/100, .01)
	target, event := m.extensionFileTarget(float32(x)/zoom, float32(y)/zoom, paste)
	if target == nil {
		return false
	}
	target.attachBrowserFiles(event, files)
	return true
}

func (s *pencodeExtensionSurface) pickFiles(event peb.EditorEvent) {
	input := js.Global().Get("document").Call("createElement", "input")
	input.Set("type", "file")
	input.Set("multiple", true)
	var done js.Func
	done = js.FuncOf(func(js.Value, []js.Value) any {
		input.Set("onchange", nil)
		input.Set("oncancel", nil)
		done.Release()
		if files := input.Get("files"); files.Length() > 0 && s.live() {
			s.attachBrowserFiles(event, files)
		}
		return nil
	})
	input.Set("onchange", done)
	input.Set("oncancel", done)
	input.Call("click")
}

func (s *pencodeExtensionSurface) attachBrowserFiles(event peb.EditorEvent, files js.Value) {
	names := make([]string, files.Length())
	writers := make([]browserUpload, len(names))
	for i := range names {
		file := files.Index(i)
		names[i] = file.Get("name").String()
		writers[i].write = func(u *client.Upload) error { return uploadBrowserFile(u, "", file) }
	}
	s.attachFiles(event, names, writers)
}

func browserResult(obj js.Value, method string) (js.Value, error) {
	done := make(chan js.Value, 1)
	success := js.FuncOf(func(_ js.Value, args []js.Value) any {
		done <- args[0]
		return nil
	})
	defer success.Release()
	failure := js.FuncOf(func(js.Value, []js.Value) any {
		done <- js.Undefined()
		return nil
	})
	defer failure.Release()
	obj.Call(method, success, failure)
	result := <-done
	if !result.Truthy() {
		return result, errors.New("无法读取文件")
	}
	return result, nil
}

func uploadBrowserEntry(u *client.Upload, name string, entry js.Value) error {
	if !entry.Get("isDirectory").Bool() {
		file, err := browserResult(entry, "file")
		if err != nil {
			return err
		}
		return uploadBrowserFile(u, name, file)
	}
	if err := u.Add(name, fs.ModeDir|0755, 0, nil); err != nil {
		return err
	}
	reader := entry.Call("createReader")
	for {
		children, err := browserResult(reader, "readEntries")
		if err != nil || children.Length() == 0 {
			return err
		}
		for i := range children.Length() {
			child := children.Index(i)
			if err := uploadBrowserEntry(u, path.Join(name, child.Get("name").String()), child); err != nil {
				return err
			}
		}
	}
}

func uploadBrowserFile(u *client.Upload, name string, file js.Value) error {
	return u.Add(name, 0644, int64(file.Get("size").Float()), &browserFile{file: file})
}

type browserFile struct {
	file   js.Value
	offset int64
}

func (f *browserFile) Read(p []byte) (int, error) {
	slice := f.file.Call("slice", float64(f.offset), float64(f.offset+int64(len(p))))
	data, err := browserResult(slice.Call("arrayBuffer"), "then")
	if err != nil {
		return 0, err
	}
	n := js.CopyBytesToGo(p, js.Global().Get("Uint8Array").New(data))
	if n == 0 {
		return 0, io.EOF
	}
	f.offset += int64(n)
	return n, nil
}
