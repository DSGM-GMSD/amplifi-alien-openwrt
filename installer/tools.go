package main

// Bundled iperf3 for the stock 4.0.8 root step.
// The first install from stock needs iperf3 on the computer; packaged builds
// embed the binary for the target platform so the user does not install it.

import (
	"embed"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
)

//go:embed all:tools/iperf3
var bundledToolsFS embed.FS

const bundledIperf3Root = "tools/iperf3"

type bundledTool struct {
	once sync.Once
	dir  string
	path string
	err  error
}

var bundledIperf3 bundledTool

func bundledIperf3Dir() string {
	return bundledIperf3Root + "/" + runtime.GOOS + "-" + runtime.GOARCH
}

func bundledIperf3Name() string {
	if runtime.GOOS == "windows" {
		return "iperf3.exe"
	}
	return "iperf3"
}

func hasBundledIperf3() bool {
	_, err := fs.Stat(bundledToolsFS, bundledIperf3Dir()+"/"+bundledIperf3Name())
	return err == nil
}

func (b *bundledTool) extract() (string, error) {
	b.once.Do(func() {
		dir := bundledIperf3Dir()
		entries, err := fs.ReadDir(bundledToolsFS, dir)
		if err != nil {
			return
		}
		exe := bundledIperf3Name()
		foundExe := false
		for _, e := range entries {
			if !e.IsDir() && e.Name() == exe {
				foundExe = true
			}
		}
		if !foundExe {
			return
		}
		tmp, err := os.MkdirTemp("", "alienwrt-iperf3-")
		if err != nil {
			b.err = err
			return
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			data, err := bundledToolsFS.ReadFile(dir + "/" + e.Name())
			if err != nil {
				b.err = err
				_ = os.RemoveAll(tmp)
				return
			}
			mode := os.FileMode(0o644)
			if e.Name() == exe && runtime.GOOS != "windows" {
				mode = 0o755
			}
			if err := os.WriteFile(filepath.Join(tmp, e.Name()), data, mode); err != nil {
				b.err = err
				_ = os.RemoveAll(tmp)
				return
			}
		}
		b.dir = tmp
		b.path = filepath.Join(tmp, exe)
	})
	return b.path, b.err
}

// resolveIperf3 returns the iperf3 command and its source ("bundled" or "PATH").
func resolveIperf3() (string, string, error) {
	if hasBundledIperf3() {
		path, err := bundledIperf3.extract()
		if err != nil {
			return "", "", err
		}
		if path != "" {
			return path, "bundled", nil
		}
	}
	path, err := exec.LookPath("iperf3")
	if err != nil {
		return "", "", err
	}
	return path, "PATH", nil
}

func iperf3Present() bool {
	return hasBundledIperf3() || lookPathOK("iperf3")
}

func iperf3DependencyDetail() string {
	if hasBundledIperf3() {
		return "Included with this installer. Needed only for the stock root step."
	}
	if lookPathOK("iperf3") {
		return "Found on PATH. Needed only for the stock root step."
	}
	return "Not included for this platform. Install iperf3 to use the stock root step."
}

func cleanupBundledTools() {
	if bundledIperf3.dir != "" {
		_ = os.RemoveAll(bundledIperf3.dir)
		bundledIperf3.dir = ""
		bundledIperf3.path = ""
	}
}
