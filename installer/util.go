package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

func osName() string {
	return runtime.GOOS
}

// InstallerError is a user-facing error. The HTTP API returns it with status 400.
type InstallerError struct {
	Msg string
}

func (e *InstallerError) Error() string { return e.Msg }

func ierr(msg string) error {
	return &InstallerError{Msg: msg}
}

func ierrf(format string, args ...any) error {
	return &InstallerError{Msg: fmt.Sprintf(format, args...)}
}

// RouterError is a router operation error.
type RouterError struct {
	Msg string
}

func (e *RouterError) Error() string { return e.Msg }

func rerr(msg string) error {
	return &RouterError{Msg: msg}
}

func rerrf(format string, args ...any) error {
	return &RouterError{Msg: fmt.Sprintf(format, args...)}
}

func mapStr(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func mapHas(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	_, ok := m[key]
	return ok
}

func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case float64:
		return t != 0
	case int:
		return t != 0
	case int64:
		return t != 0
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	}
	return true
}

func asInt(v any, fallback int) int {
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return int(n)
		}
	}
	return fallback
}

func intFromAny(v any) (int, bool) {
	switch t := v.(type) {
	case float64:
		return int(t), true
	case int:
		return t, true
	case int64:
		return int(t), true
	case json.Number:
		n, err := t.Int64()
		return int(n), err == nil
	}
	return 0, false
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func mapFromAny(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func stringSlice(v any) []string {
	out := []string{}
	switch t := v.(type) {
	case []string:
		out = append(out, t...)
	case []any:
		for _, item := range t {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

var shellSafeRe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// shQuote matches Python shlex.quote for the values used by the installer.
func shQuote(s string) string {
	if s == "" {
		return "''"
	}
	if shellSafeRe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

func lastLine(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return ""
	}
	lines := strings.Split(trimmed, "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func expandUserPath(p string) (string, error) {
	home, err := os.UserHomeDir()
	if err == nil {
		if p == "~" {
			p = home
		} else if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
			p = filepath.Join(home, p[2:])
		}
	}
	return filepath.Abs(p)
}

func userHome() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "."
	}
	return home
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}

func lookPathOK(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func isInstallerError(err error) bool {
	var ie *InstallerError
	return errors.As(err, &ie)
}

func isRouterError(err error) bool {
	var re *RouterError
	return errors.As(err, &re)
}

func errorMessage(err error) string {
	if err == nil {
		return ""
	}
	if err.Error() == "" {
		return fmt.Sprintf("%T", err)
	}
	return err.Error()
}
