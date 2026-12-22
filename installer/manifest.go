package main

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type Manifest struct {
	Schema        int           `json:"schema"`
	Status        string        `json:"status"`
	Target        Target        `json:"target"`
	Release       Release       `json:"release"`
	ExtrasRelease ExtrasRelease `json:"extras_release"`
	Extras        []ExtraDef    `json:"extras"`
}

type Target struct {
	Compatible   string `json:"compatible"`
	Model        string `json:"model"`
	ShortModel   string `json:"short_model"`
	StockVersion string `json:"stock_version"`
}

type Release struct {
	Name    string            `json:"name"`
	Version string            `json:"version"`
	Kernel  string            `json:"kernel"`
	Notes   string            `json:"notes"`
	Asset   string            `json:"asset"`
	URL     any               `json:"url"`
	SHA256  string            `json:"sha256"`
	Size    int64             `json:"size"`
	Members map[string]Member `json:"members"`
}

type Member struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type ExtrasRelease struct {
	Tag        string            `json:"tag"`
	URL        string            `json:"url"`
	SHA256Sums string            `json:"sha256sums"`
	Assets     map[string]string `json:"assets"`
}

type ExtraDef struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Packages    []string `json:"packages"`
	InImage     []string `json:"in_image"`
	Removable   []string `json:"removable"`
	Default     bool     `json:"default"`
	Installable *bool    `json:"installable"`
	Community   bool     `json:"community"`
}

type ExtraOption struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Missing     []string `json:"missing"`
	Removable   []string `json:"removable"`
	Status      string   `json:"status"`
	Default     bool     `json:"default"`
	Installable bool     `json:"installable"`
}

func loadManifest() (*Manifest, error) {
	data, err := fs.ReadFile(embeddedFS, "images/manifest.json")
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

func sha256Bytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func isRegularType(t byte) bool {
	return t == tar.TypeReg || t == tar.TypeRegA || t == 0
}

// verifyImage checks the full sysupgrade archive and its kernel/root members.
// It returns the image state map used by the UI.
func verifyImage(path string, m *Manifest) (map[string]any, error) {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return nil, fmt.Errorf("Image file not found: %s", path)
	}
	rel := m.Release
	if st.Size() != rel.Size {
		return nil, fmt.Errorf("Unexpected image size: %d, expected %d", st.Size(), rel.Size)
	}
	digest, err := sha256File(path)
	if err != nil {
		return nil, fmt.Errorf("Cannot read image: %v", err)
	}
	if digest != rel.SHA256 {
		return nil, fmt.Errorf("Image SHA-256 mismatch: %s, expected %s", digest, rel.SHA256)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	tr := tar.NewReader(f)
	members := map[string]any{}
	found := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("Cannot read image archive: %v", err)
		}
		for _, key := range []string{"kernel", "root"} {
			expected, ok := rel.Members[key]
			if !ok || hdr.Name != expected.Name || found[key] {
				continue
			}
			if !isRegularType(hdr.Typeflag) {
				return nil, fmt.Errorf("Image member is not a regular file: %s", expected.Name)
			}
			if hdr.Size != expected.Size {
				return nil, fmt.Errorf("Unexpected size for %s: %d, expected %d", expected.Name, hdr.Size, expected.Size)
			}
			h := sha256.New()
			n, err := io.Copy(h, tr)
			if err != nil {
				return nil, fmt.Errorf("Unexpected end of image member %s", expected.Name)
			}
			actual := hex.EncodeToString(h.Sum(nil))
			if n != expected.Size {
				return nil, fmt.Errorf("Unexpected size for %s: %d, expected %d", expected.Name, n, expected.Size)
			}
			if actual != expected.SHA256 {
				return nil, fmt.Errorf("Hash mismatch for %s: %s, expected %s", expected.Name, actual, expected.SHA256)
			}
			members[key] = map[string]any{
				"name":   expected.Name,
				"size":   expected.Size,
				"sha256": actual,
			}
			found[key] = true
		}
	}
	for _, key := range []string{"kernel", "root"} {
		if !found[key] {
			return nil, fmt.Errorf("Image is missing member %s", rel.Members[key].Name)
		}
	}
	return map[string]any{
		"ready":    true,
		"filename": filepath.Base(path),
		"path":     path,
		"sha256":   digest,
		"size":     st.Size(),
		"members":  members,
		"release": map[string]any{
			"name":    rel.Name,
			"version": rel.Version,
			"kernel":  rel.Kernel,
			"notes":   rel.Notes,
		},
	}, nil
}

// extractMembers verifies the image, then writes safe fixed-name kernel and root files.
func extractMembers(path string, m *Manifest, outDir string) error {
	if _, err := verifyImage(path, m); err != nil {
		return err
	}
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return err
	}
	rel := m.Release
	targets := map[string]struct {
		member string
		target string
	}{
		"kernel": {rel.Members["kernel"].Name, filepath.Join(outDir, "ow_kernel.itb")},
		"root":   {rel.Members["root"].Name, filepath.Join(outDir, "ow_root.sqfs")},
	}
	done := map[string]bool{}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	tr := tar.NewReader(f)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("Cannot read image archive: %v", err)
		}
		for key, t := range targets {
			if hdr.Name != t.member || done[key] {
				continue
			}
			expected := rel.Members[key]
			out, err := os.OpenFile(t.target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if err != nil {
				return err
			}
			h := sha256.New()
			n, copyErr := io.Copy(io.MultiWriter(out, h), tr)
			closeErr := out.Close()
			if copyErr != nil {
				return fmt.Errorf("Unexpected end of image member %s", t.member)
			}
			if closeErr != nil {
				return closeErr
			}
			if n != expected.Size || hex.EncodeToString(h.Sum(nil)) != expected.SHA256 {
				if n != expected.Size {
					return fmt.Errorf("Unexpected size for %s: %d, expected %d", t.member, n, expected.Size)
				}
				return fmt.Errorf("Extracted %s hash mismatch", key)
			}
			_ = os.Chmod(t.target, 0o600)
			done[key] = true
		}
	}
	for _, key := range []string{"kernel", "root"} {
		if !done[key] {
			return fmt.Errorf("Cannot read image member %s", targets[key].member)
		}
	}
	return nil
}

func findDefaultImage(m *Manifest, explicit string) string {
	if explicit != "" && fileExists(explicit) {
		return explicit
	}
	asset := m.Release.Asset
	candidates := []string{}
	if d := exeDir(); d != "" {
		candidates = append(candidates, filepath.Join(d, "images", asset))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, "images", asset))
		candidates = append(candidates, filepath.Join(wd, "installer", "images", asset))
	}
	for _, candidate := range candidates {
		if fileExists(candidate) {
			return candidate
		}
	}
	return ""
}

// platformLabel matches Python platform.system() for the state meta block.
func platformLabel() string {
	switch strings.ToLower(osName()) {
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	case "darwin":
		return "Darwin"
	}
	return osName()
}
