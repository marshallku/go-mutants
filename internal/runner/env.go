package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// goSettingNames are the settings of the go command that its environment, the home directory included, decides
// and that a go test keeps as the tool sees them. GOENV keeps the file that `go env -w` writes to, and with it
// GOFLAGS, GOPROXY and the rest. GOTELEMETRYDIR is not read from the environment, so it cannot be kept: the
// go command of a test with an empty home keeps its telemetry there.
var goSettingNames = []string{"GOCACHE", "GOMODCACHE", "GOPATH", "GOENV"}

// Environment is what every go test of a run gets on top of the tool's own environment. The zero value adds
// nothing.
type Environment struct {
	// Settings holds NAME=value pairs that replace the tool's own values; of a name given twice the last counts.
	Settings []string
	// EmptyHome gives every go test an empty home directory of its own, which is removed with its temporary
	// directory, in HOME, USERPROFILE on Windows and the XDG base directories, or APPDATA and LOCALAPPDATA on
	// Windows, below it. Pair it with the GoSettings, which would otherwise move into that home too.
	EmptyHome bool
}

// GoSettings returns, as NAME=value pairs, where the go command run in dir with the tool's own environment keeps
// its build and module caches, GOPATH and the GOENV file. Settings without a value are left out.
func GoSettings(ctx context.Context, dir string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "go", append([]string{"env", "-json"}, goSettingNames...)...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go env: %w: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}
	var values map[string]string
	if err := json.Unmarshal(out, &values); err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}
	var settings []string
	for _, name := range goSettingNames {
		if value := values[name]; value != "" {
			settings = append(settings, name+"="+value)
		}
	}
	return settings, nil
}

// homeEnv points every variable that a program resolves its home, configuration or cache directory from to home
// or a directory below it.
func homeEnv(home string) []string {
	if runtime.GOOS == "windows" {
		return []string{
			"HOME=" + home,
			"USERPROFILE=" + home,
			"APPDATA=" + filepath.Join(home, "AppData", "Roaming"),
			"LOCALAPPDATA=" + filepath.Join(home, "AppData", "Local"),
		}
	}
	return []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"),
	}
}

// overridden returns base with every variable that set names replaced by its value in set. Each name appears
// once in the result, so no reader depends on whether the first or the last of a repeated name counts.
func overridden(base, set []string) []string {
	last := map[string]string{}
	for _, kv := range set {
		last[envKey(kv)] = kv
	}
	env := slices.DeleteFunc(slices.Clone(base), func(kv string) bool {
		_, replaced := last[envKey(kv)]
		return replaced
	})
	for _, kv := range set {
		if key := envKey(kv); last[key] == kv {
			env = append(env, kv)
			delete(last, key)
		}
	}
	return env
}

// envKey returns the name of a NAME=value pair in the form that tells names apart on this platform.
func envKey(kv string) string {
	name, _, _ := strings.Cut(kv, "=")
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}

// environ returns the environment of a go test whose temporary directory is temp and whose home, when env asks
// for an empty one, is home.
func (env Environment) environ(temp, home string) []string {
	set := append(tempEnv(temp), "GOTMPDIR="+temp)
	set = append(set, env.Settings...)
	if env.EmptyHome {
		set = append(set, homeEnv(home)...)
	}
	return overridden(os.Environ(), set)
}
