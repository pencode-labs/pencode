package workbench

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/pencode-labs/pencode/peb"
)

func extensionOwnsClick(bindings []peb.EditorBinding, ref string) bool {
	for _, binding := range bindings {
		if binding.Ref == ref && binding.Kind == "click" {
			return true
		}
	}
	return false
}

func parseExtensionLink(href string) *url.URL {
	u, err := url.Parse(href)
	if err != nil {
		if colon := strings.LastIndexByte(href, ':'); colon >= 0 {
			if _, numberErr := strconv.Atoi(href[colon+1:]); numberErr == nil {
				u, err = url.Parse("./" + href)
			}
		}
	}
	if err != nil {
		return nil
	}
	if u.Opaque != "" {
		if _, err := strconv.Atoi(strings.ReplaceAll(u.Opaque, ":", "")); err == nil {
			u.Path, u.Scheme, u.Opaque = "./"+u.Scheme+":"+u.Opaque, "", ""
		}
	}
	if u.Scheme == "" && u.Host != "" {
		u.Scheme = "https"
	}
	return u
}

// Host-owned anchors keep navigation out of the extension event queue. Their
// lookup table is rebuilt only when a view changes, including region patches.
func (s *pencodeExtensionSurface) openLink(href string) {
	u := parseExtensionLink(href)
	if u == nil {
		return
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https", "mailto":
		channel := s.model.projectOutput(s.project).Channel("Extension: " + s.owner)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := openExternalCommand(ctx, u.String()).Run(); err != nil {
				fmt.Fprintf(channel, "[ERROR] 无法打开链接：%v\n", err)
			}
		}()
	case "", "file", "pencode-diff":
		if u.Path == "" || u.Host != "" && u.Host != "localhost" {
			return
		}
		name, line := extensionLinkLocation(u)
		if scheme == "pencode-diff" {
			name = path.Clean(u.Path)
		}
		if len(name) > 1 && name[0] == '/' && filepath.VolumeName(filepath.FromSlash(name[1:])) != "" {
			name = name[1:]
		}
		root := s.invocation.context.ProjectPath
		if root == "" {
			root = s.model.projectPath
		}
		if !path.IsAbs(name) && !filepath.IsAbs(filepath.FromSlash(name)) {
			name = path.Join(filepath.ToSlash(root), name)
		}
		name = path.Clean(name)
		key := name
		var project *pencodeProject
		for _, candidate := range s.model.projects {
			if project != nil && len(candidate.Path) <= len(project.Path) {
				continue
			}
			root := filepath.ToSlash(candidate.Path)
			if relative, inside := strings.CutPrefix(name, strings.TrimSuffix(root, "/")+"/"); inside || name == root {
				project, key = candidate, relative
			}
		}
		reveal := project != nil
		if project == nil {
			project = s.project
			if project == nil {
				project = s.model.activeProjectState()
			}
			if scheme == "pencode-diff" || project == nil || !filepath.IsAbs(filepath.FromSlash(name)) {
				s.model.setActiveStatus("链接不在已打开的项目中：" + name)
				return
			}
		}
		if !s.model.canOpenFile(key) {
			return
		}
		s.model.activateProject(project)
		if scheme == "pencode-diff" {
			s.model.sourceAction("sc-diff:" + url.PathEscape(name))
			return
		}
		if err := s.model.requestFileOpen(project, key, false, reveal, &fileNavigation{line: max(1, line)}); err != nil {
			s.model.setProjectStatus(project, err.Error())
		}
		s.model.syncActiveProjectFields()
	}
}

func extensionLinkLocation(u *url.URL) (string, int) {
	name, line := pencodeQuickLocation(u.Path)
	if filename, previous := pencodeQuickLocation(name); previous > 0 {
		name, line = filename, previous // path:line:column
	}
	fragment := strings.TrimPrefix(u.Fragment, "L")
	fragment, _, _ = strings.Cut(fragment, "-")
	fragment, _, _ = strings.Cut(fragment, "C")
	if n, err := strconv.Atoi(fragment); err == nil && n > 0 {
		line = n
	}
	return path.Clean(name), line
}
