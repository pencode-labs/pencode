package main

import (
	"maps"
	"testing"
	"testing/fstest"
)

func TestPackagedIconsMatchSource(t *testing.T) {
	const (
		icon = "resources/workbench/assets/icons/remote.svg"
		logo = "resources/workbench/assets/marketplace/codex.svg"
	)
	source := fstest.MapFS{
		"resources/icons/pencode.svg": {Data: []byte("brand")},
		icon:                          {Data: []byte("current")},
		logo:                          {Data: []byte("offline")},
	}
	packed := maps.Clone(source)
	if err := compareIcons(source, packed); err != nil {
		t.Fatal(err)
	}
	delete(packed, logo)
	if compareIcons(source, packed) == nil {
		t.Fatal("missing offline logo accepted")
	}
	packed[logo] = source[logo]
	packed[icon] = &fstest.MapFile{Data: []byte("retired")}
	if compareIcons(source, packed) == nil {
		t.Fatal("same-size stale icon accepted")
	}
	packed[icon] = source[icon]
	packed["resources/icons/remote.svg"] = source[icon]
	if compareIcons(source, packed) == nil {
		t.Fatal("retired duplicate accepted")
	}
}
