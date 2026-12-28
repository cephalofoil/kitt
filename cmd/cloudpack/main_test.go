package main

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

const plugin = "../../plugin"

func TestPackageOfTheRealPlugin(t *testing.T) {
	out := filepath.Join(t.TempDir(), "pkg")
	version, err := run(plugin, out)
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(out + ".zip")
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var got []string
	for _, f := range z.File {
		got = append(got, f.Name)
		if _, err := os.Stat(filepath.Join(out, f.Name)); err != nil {
			t.Error(err)
		}
	}
	// No hooks, no agents, no other skill.
	want := []string{manifestPath, "skills/factory/SKILL.md", "skills/factory/card.md", "skills/factory/marker.json",
		"skills/factory/pictures.mjs", "skills/factory/shoot.mjs"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("files %v, want %v", got, want)
	}

	raw, _ := os.ReadFile(filepath.Join(out, manifestPath))
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["name"] != cloudName || m["version"] != version || !strings.Contains(version, "-cloud.h") {
		t.Errorf("manifest %v, version %s", m, version)
	}
	if m["types"] != nil || m["userConfig"] != nil {
		t.Errorf("the hooks module's keys are in the manifest: %v", m)
	}
}

// A run proves it read the plugin only if the marker is nowhere else in what it was given.
func TestMarkerIsOnlyInItsFile(t *testing.T) {
	raw, err := os.ReadFile(plugin + "/skills/factory/marker.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct{ Marker string }
	if err := json.Unmarshal(raw, &m); err != nil || m.Marker == "" {
		t.Fatalf("no marker: %v", err)
	}
	for _, path := range []string{plugin + "/skills/factory/SKILL.md", "../../docs/cloud-plugin.md", "../../README.md"} {
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(text), m.Marker) {
			t.Errorf("%s gives the marker away", path)
		}
	}
}

func TestVersionFollowsTheContent(t *testing.T) {
	src := func(skill string) fstest.MapFS {
		return fstest.MapFS{
			manifestPath:              {Data: []byte(`{"version":"1.2.3","author":{"name":"a"}}`)},
			"skills/factory/SKILL.md": {Data: []byte(skill)},
		}
	}
	version := func(skill string) string {
		_, v, err := pack(src(skill))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if version("a") != version("a") {
		t.Error("the same content has two versions")
	}
	if version("a") == version("b") {
		t.Error("changed content kept its version")
	}
}

func TestOnlyAnEarlierBuildIsReplaced(t *testing.T) {
	out := filepath.Join(t.TempDir(), "pkg")
	for range 2 {
		if _, err := run(plugin, out); err != nil {
			t.Fatal(err)
		}
	}
	other := t.TempDir()
	keep := filepath.Join(other, "keep.txt")
	if err := os.WriteFile(keep, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(plugin, other); err == nil {
		t.Error("a folder with other files was accepted")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error(err)
	}
}
