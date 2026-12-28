// cloudpack builds kitt-cloud, the part of the kitt plugin a cloud scheduled task
// needs, from the same plugin/ folder the marketplace installs. It is a plugin of
// its own name: an account that also has kitt would otherwise load only one of them.
//
//	go run ./cmd/cloudpack <folder>
//
// writes the plugin to <folder> and, to upload by hand, to <folder>.zip.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

const (
	cloudName    = "kitt-cloud"
	manifestPath = ".claude-plugin/plugin.json"
	description  = "kitt in a cloud scheduled task: the factory skill takes a ticket number to a pull request with pictures and a test card. Without the hooks, the emulator's agent and the lane skills of the local plugin."
)

// carried is what the package takes from plugin/. The hooks module and the prover
// stay out: a cloud session has no prompt to draw above and no emulator.
var carried = []string{"skills/factory"}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./cmd/cloudpack <folder>   (from the repo's root)")
		os.Exit(2)
	}
	version, err := run("plugin", os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "cloudpack:", err)
		os.Exit(1)
	}
	fmt.Printf("%s %s\n%s\n%s.zip\n", cloudName, version, os.Args[1], filepath.Clean(os.Args[1]))
}

func run(src, out string) (string, error) {
	files, version, err := pack(os.DirFS(src))
	if err != nil {
		return "", err
	}
	if err := clear(out); err != nil {
		return "", err
	}
	for _, name := range names(files) {
		path := filepath.Join(out, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(path, files[name], 0o644); err != nil {
			return "", err
		}
	}
	archive, err := zipped(files)
	if err != nil {
		return "", err
	}
	return version, os.WriteFile(filepath.Clean(out)+".zip", archive, 0o644)
}

// pack returns the package's files by their slash paths, and its version: the
// plugin's own plus a hash of the content, so two builds that differ never share one.
func pack(src fs.FS) (map[string][]byte, string, error) {
	files := map[string][]byte{}
	for _, dir := range carried {
		err := fs.WalkDir(src, dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			files[path], err = fs.ReadFile(src, path)
			return err
		})
		if err != nil {
			return nil, "", err
		}
	}

	raw, err := fs.ReadFile(src, manifestPath)
	if err != nil {
		return nil, "", err
	}
	var from struct {
		Version string          `json:"version"`
		Author  json.RawMessage `json:"author"`
	}
	if err := json.Unmarshal(raw, &from); err != nil {
		return nil, "", fmt.Errorf("%s: %w", manifestPath, err)
	}
	if from.Version == "" || len(from.Author) == 0 {
		return nil, "", fmt.Errorf("%s: version and author are needed", manifestPath)
	}
	version := from.Version + "-cloud.h" + hash(files)
	// `types` and `userConfig` belong to the hooks module and stay behind with it.
	manifest, err := json.MarshalIndent(struct {
		Name        string          `json:"name"`
		Version     string          `json:"version"`
		Description string          `json:"description"`
		Author      json.RawMessage `json:"author"`
	}{cloudName, version, description, from.Author}, "", "  ")
	if err != nil {
		return nil, "", err
	}
	files[manifestPath] = append(manifest, '\n')
	return files, version, nil
}

func hash(files map[string][]byte) string {
	h := sha256.New()
	for _, name := range names(files) {
		fmt.Fprintf(h, "%s %d\n", name, len(files[name]))
		h.Write(files[name])
	}
	return hex.EncodeToString(h.Sum(nil))[:8]
}

func names(files map[string][]byte) []string {
	list := make([]string, 0, len(files))
	for name := range files {
		list = append(list, name)
	}
	sort.Strings(list)
	return list
}

func zipped(files map[string][]byte) ([]byte, error) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, name := range names(files) {
		w, err := z.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(files[name]); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// clear removes an earlier build. A folder with anything else in it is left alone.
func clear(out string) error {
	entries, err := os.ReadDir(out)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && len(entries) == 0) {
		return nil
	}
	if err != nil {
		return err
	}
	var old struct {
		Name string `json:"name"`
	}
	raw, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(manifestPath)))
	if err != nil || json.Unmarshal(raw, &old) != nil || old.Name != cloudName {
		return fmt.Errorf("%s is not empty and holds no %s: name another folder", out, cloudName)
	}
	return os.RemoveAll(out)
}
