package ui

import (
	"io/fs"
	"strings"
	"testing"
)

func TestEmbeddedDashboardAssets(t *testing.T) {
	index, err := ReadFile("index.html")
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	html := string(index)
	if !strings.Contains(html, `<div id="root"></div>`) {
		t.Fatalf("index.html is missing the React root: %s", html)
	}
	if !strings.Contains(html, "/assets/") {
		t.Fatalf("index.html does not reference built assets: %s", html)
	}
	if !Exists("index.html") {
		t.Fatal("index.html should exist")
	}
	if !Exists("logo-mark.png") {
		t.Fatal("logo-mark.png should exist")
	}
	if Exists("missing.js") {
		t.Fatal("missing.js should not exist")
	}
	if ContentType("index.html") != "text/html; charset=utf-8" {
		t.Fatalf("index content type = %q", ContentType("index.html"))
	}
	if ct := ContentType("app.js"); ct != "text/javascript; charset=utf-8" {
		t.Fatalf("js content type = %q", ct)
	}
	if ContentType("style.css") != "text/css; charset=utf-8" {
		t.Fatalf("css content type = %q", ContentType("style.css"))
	}
	if ContentType("logo-mark.png") == "application/octet-stream" {
		t.Fatal("png content type was not detected")
	}

	assets, err := fs.Glob(FS(), "assets/*")
	if err != nil {
		t.Fatal(err)
	}
	var foundJS, foundCSS bool
	for _, name := range assets {
		data, err := ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if len(data) == 0 {
			t.Fatalf("%s is empty", name)
		}
		if strings.HasSuffix(name, ".js") {
			foundJS = true
		}
		if strings.HasSuffix(name, ".css") {
			foundCSS = true
		}
	}
	if !foundJS || !foundCSS {
		t.Fatalf("built assets missing: js=%v css=%v assets=%v", foundJS, foundCSS, assets)
	}
}

func TestEmbeddedReadRejectsTraversal(t *testing.T) {
	if _, err := ReadFile("../webui.go"); err == nil {
		t.Fatal("expected traversal to fail")
	}
	if Exists("/../webui.go") {
		t.Fatal("expected traversal existence check to fail")
	}
	if _, err := ReadFile(""); err == nil {
		t.Fatal("expected empty name to fail")
	}
}
