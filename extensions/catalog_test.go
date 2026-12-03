package extensions

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/pencode-labs/pencode/output"
)

func marketArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	for name, body := range files {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(0o755)
		f, err := writer.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestMarketplaceReleaseAndPlatform(t *testing.T) {
	var downloads atomic.Int32
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/extensions.json":
			io.WriteString(w, `{"extensions":[{"name":"test","displayName":"Test Extension","repository":"https://github.com/pencode-labs/test","description":"Manifest description","publisher":"Pencode"},{"name":"other","repository":"https://github.com/pencode-labs/other"}]}`)
		case "/pencode-labs/test/releases/latest":
			http.Redirect(w, r, "/pencode-labs/test/releases/tag/v1.10.0", http.StatusFound)
		case "/pencode-labs/test/releases/tag/v1.10.0":
			io.WriteString(w, "release page")
		case "/pencode-labs/test/releases/expanded_assets/v1.10.0":
			fmt.Fprintf(w, `<ul><li><a href="/pencode-labs/test/releases/download/v1.10.0/test-v1.10.0-linux-amd64.zip">other platform</a><clipboard-copy value="sha256:%s"></clipboard-copy></li><li><a href="/pencode-labs/test/releases/download/v1.10.0/test-v1.10.0-linux-arm64.zip"><span>package</span></a><clipboard-copy value="sha256:%s"></clipboard-copy></li></ul>`, strings.Repeat("b", 64), strings.Repeat("a", 64))
		case "/pencode-labs/test/releases/download/v1.10.0/test-v1.10.0-linux-arm64.zip":
			downloads.Add(1)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	m := Marketplace{Source: server.URL + "/extensions.json", GitHub: server.URL, Client: server.Client()}
	items, err := m.List(t.Context(), "linux", "arm64")
	if err != nil || len(items) != 2 {
		t.Fatal(items, err)
	}
	if items[0].Version != "1.10.0" || items[0].URL != server.URL+"/pencode-labs/test/releases/download/v1.10.0/test-v1.10.0-linux-arm64.zip" || items[0].Digest != "sha256:"+strings.Repeat("a", 64) || items[0].Problem != "" || items[1].Problem == "" {
		t.Fatal(items)
	}
	if item := items[0]; item.Name != "test" || item.DisplayName != "Test Extension" || item.Description != "Manifest description" || item.Publisher != "Pencode" {
		t.Fatalf("listing did not preserve the catalog display metadata: %+v", item)
	}
	for version, want := range map[string]bool{"1.9.0": true, "v1.10.0": false, "1.11.0": false, "1.10.0-beta.1": true, "invalid": false} {
		if got := items[0].NewerThan(version); got != want {
			t.Errorf("NewerThan(%s) = %v", version, got)
		}
	}
	items, err = m.List(t.Context(), "windows", "arm64")
	if err != nil || items[0].URL != "" || !strings.Contains(items[0].Problem, "windows-arm64") || items[0].DisplayName != "Test Extension" {
		t.Fatal(items, err)
	}
	if downloads.Load() != 0 {
		t.Fatal("checking release metadata downloaded a package")
	}
}

func TestMarketplaceReleaseCheckFailureIsNotDownloadFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/extensions.json" {
			io.WriteString(w, `{"extensions":[{"name":"test","repository":"https://github.com/pencode-labs/test"}]}`)
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	items, err := (Marketplace{Source: server.URL + "/extensions.json", GitHub: server.URL}).List(t.Context(), "linux", "amd64")
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	if !strings.Contains(items[0].Problem, "HTTP 403") || strings.Contains(items[0].Problem, "下载") || items[0].URL != "" {
		t.Fatal(items[0])
	}
}

func TestMarketplaceReleasePagesValidation(t *testing.T) {
	const asset = "/pencode-labs/test/releases/download/v1.0.0/test-v1.0.0-linux-amd64.zip"
	for _, test := range []struct {
		name, tag, body, problem string
	}{
		{name: "missing redirect", problem: "无效的发布版本"},
		{name: "invalid version", tag: "nightly", problem: "无效的发布版本"},
		{name: "missing platform", tag: "v1.0.0", body: `<li><a href="/other.zip">other</a></li>`, problem: "linux-amd64"},
		{name: "external asset", tag: "v1.0.0", body: `<li><a href="https://example.com` + asset + `">package</a></li>`, problem: "linux-amd64"},
		{name: "invalid digest", tag: "v1.0.0", body: `<li><a href="` + asset + `">package</a><clipboard-copy value="sha256:invalid"></clipboard-copy></li>`, problem: "SHA-256"},
		{name: "oversized metadata", tag: "v1.0.0", body: strings.Repeat(" ", (2<<20)+1), problem: "2 MiB"},
		{name: "no digest", tag: "v1.0.0", body: `<li><a href="` + asset + `">package</a></li>`},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/pencode-labs/test/releases/latest":
					if test.tag != "" {
						http.Redirect(w, r, "/pencode-labs/test/releases/tag/"+test.tag, http.StatusFound)
					}
				case "/pencode-labs/test/releases/tag/" + test.tag:
					io.WriteString(w, "release page")
				case "/pencode-labs/test/releases/expanded_assets/" + test.tag:
					io.WriteString(w, test.body)
				default:
					t.Errorf("unexpected request: %s", r.URL)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			listing := Listing{Name: "test", Repository: "https://github.com/pencode-labs/test"}
			err := (Marketplace{GitHub: server.URL}).release(t.Context(), &listing, "linux", "amd64")
			if test.problem != "" {
				if err == nil || !strings.Contains(err.Error(), test.problem) || listing.URL != "" {
					t.Fatal(listing, err)
				}
			} else if err != nil || listing.URL != server.URL+asset || listing.Digest != "" {
				t.Fatal(listing, err)
			}
		})
	}
}

func TestMarketplaceHTTPDiagnostics(t *testing.T) {
	for _, test := range []struct {
		name, body, message string
		status              int
	}{
		{name: "success", body: "package contents", status: http.StatusOK},
		{name: "rate limit", body: `{"message":"API rate limit exceeded"}`, message: "API rate limit exceeded", status: http.StatusForbidden},
		{name: "proxy denial", body: "Blocked by proxy", status: http.StatusForbidden},
		{name: "secondary limit", body: `{"message":"You have exceeded a secondary rate limit"}`, message: "You have exceeded a secondary rate limit", status: http.StatusTooManyRequests},
		{name: "large body", body: strings.Repeat("x", 8<<10) + "body-tail", status: http.StatusBadGateway},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.UserAgent() != "Pencode-Extensions" {
					t.Error("missing marketplace user agent")
				}
				w.Header().Set("X-GitHub-Request-Id", "request-id")
				w.Header().Set("X-RateLimit-Limit", "60")
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", "1794642007")
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(test.status)
				io.WriteString(w, test.body)
			}))
			defer server.Close()
			var store output.Store
			response, err := (Marketplace{}).get(output.WithStore(t.Context(), &store), server.URL)
			logs, _ := store.Channel(MarketplaceOutputChannelName).Snapshot()
			if !strings.Contains(logs, "GET "+server.URL) || !strings.Contains(logs, fmt.Sprintf("HTTP %d", test.status)) {
				t.Fatal("missing request diagnostics", logs)
			}
			if test.status == http.StatusOK {
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				body, err := io.ReadAll(response.Body)
				if err != nil || string(body) != test.body || strings.Contains(logs, test.body) {
					t.Fatal("successful response was consumed or logged", string(body), err, logs)
				}
				return
			}
			if response != nil || err == nil || !strings.Contains(err.Error(), test.message) {
				t.Fatal(response, err)
			}
			for _, detail := range [...]string{"X-Github-Request-Id: request-id", "X-RateLimit-Limit: 60", "X-RateLimit-Remaining: 0", "X-RateLimit-Reset: 1794642007", "Retry-After: 60", "Response body:"} {
				if !strings.Contains(strings.ToLower(logs), strings.ToLower(detail)) {
					t.Errorf("missing %q in %s", detail, logs)
				}
			}
			if len(test.body) > 4<<10 {
				if !strings.Contains(logs, "truncated at 4 KiB") || strings.Contains(logs, "body-tail") || len(logs) > 5<<10 {
					t.Fatal("error body logging was not bounded", len(logs))
				}
			} else if !strings.Contains(logs, fmt.Sprintf("%q", []byte(test.body))) {
				t.Fatal("missing response body", logs)
			}
		})
	}
}

func TestMarketplaceArchiveInstallAndUpdate(t *testing.T) {
	files := map[string]string{
		"test/resources/extension.json": `{"id":"test","version":"1.0.0","entry":"bin/test","disabled":true}`,
		"test/bin/test":                 "disabled fixture",
	}
	archive := marketArchive(t, files)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(archive) }))
	defer server.Close()
	m := Marketplace{Client: server.Client()}
	listing := Listing{Name: "test", Version: "1.0.0", URL: server.URL}
	digest := sha256.Sum256(archive)
	listing.Digest = "sha256:" + hex.EncodeToString(digest[:])
	target := t.TempDir()
	backend := extensionBackend(t, target)
	item, bundle, err := m.Install(t.Context(), backend, listing, false)
	if err != nil || bundle != nil || item.Version != "1.0.0" || !item.Disabled {
		t.Fatal(item, err)
	}
	files["test/resources/extension.json"] = `{"id":"test","version":"1.1.0","entry":"bin/test","custom":"preserved"}`
	archive = marketArchive(t, files)
	listing.Version, listing.Digest = "1.1.0", ""
	item, bundle, err = m.Install(t.Context(), backend, listing, true)
	if err != nil || bundle != nil || item.Version != "1.1.0" || !item.Disabled {
		t.Fatal(item, err)
	}
	data, err := os.ReadFile(filepath.Join(item.Path, "resources/extension.json"))
	if err != nil || !bytes.Contains(data, []byte(`"custom": "preserved"`)) {
		t.Fatal(string(data), err)
	}
	entries, err := os.ReadDir(target)
	if err != nil || len(entries) != 1 || entries[0].Name() != "test" {
		t.Fatal(entries, err)
	}
	info, err := os.Stat(filepath.Join(item.Path, "bin/test"))
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		t.Fatal(info, err)
	}
}

func TestMarketplaceRejectsInvalidArchives(t *testing.T) {
	manifest := `{"id":"test","version":"1.0.0","entry":"bin/test","disabled":true}`
	for _, test := range []struct{ name, path, body, digest string }{
		{name: "traversal", path: "test/../../escape", body: "bad"},
		{name: "absolute", path: "/escape", body: "bad"},
		{name: "backslash", path: `test/..\escape`, body: "bad"},
		{name: "wrong-root", path: "other/file", body: "bad"},
		{name: "wrong-id", path: "test/resources/extension.json", body: `{"id":"other","version":"1.0.0"}`},
		{name: "wrong-version", path: "test/resources/extension.json", body: `{"id":"test","version":"0.9.0"}`},
		{name: "checksum", digest: "sha256:wrong"},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := map[string]string{"test/resources/extension.json": manifest}
			if test.path != "" {
				files[test.path] = test.body
			}
			archive := marketArchive(t, files)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(archive) }))
			defer server.Close()
			m := Marketplace{Client: server.Client()}
			_, err := m.download(t.Context(), t.TempDir(), Listing{Name: "test", Version: "1.0.0", URL: server.URL, Digest: test.digest})
			if err == nil {
				t.Fatal("accepted invalid archive")
			}
		})
	}
	t.Run("symlink", func(t *testing.T) {
		var data bytes.Buffer
		writer := zip.NewWriter(&data)
		h := &zip.FileHeader{Name: "test/link"}
		h.SetMode(fs.ModeSymlink | 0o777)
		f, err := writer.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(f, "../../escape")
		writer.Close()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(data.Bytes()) }))
		defer server.Close()
		if _, err := (Marketplace{}).download(t.Context(), t.TempDir(), Listing{Name: "test", Version: "1.0.0", URL: server.URL}); err == nil {
			t.Fatal("accepted symlink")
		}
	})
}

func TestMarketplaceRejectsInvalidCatalog(t *testing.T) {
	for _, names := range [][]string{{"../bad"}, {"duplicate", "duplicate"}} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			items := make([]Listing, len(names))
			for i, name := range names {
				items[i].Name = name
			}
			json.NewEncoder(w).Encode(map[string]any{"extensions": items})
		}))
		_, err := (Marketplace{Source: server.URL}).List(t.Context(), "linux", "amd64")
		server.Close()
		if err == nil {
			t.Fatal("accepted invalid catalog", names)
		}
	}
}
