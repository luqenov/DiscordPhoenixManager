package installed

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/luqenov/DiscordPhoenixManager/internal/config"
	"github.com/luqenov/DiscordPhoenixManager/internal/releases"
)

const StateFile = ".phoenix-release.json"

func Executable(root string) string {
	var candidates []string
	if config.IsWindows {
		candidates = []string{
			"files/DiscordDevelopment.exe",
			"files/DiscordCanary.exe",
			"files/DiscordPTB.exe",
			"files/Discord.exe",
		}
	} else {
		candidates = []string{
			"files/DiscordDevelopment",
			"files/DiscordCanary",
			"files/DiscordPTB",
			"files/Discord",
			"files/bin/DiscordDevelopment",
			"files/bin/DiscordCanary",
			"files/bin/DiscordPTB",
			"files/bin/Discord",
			"files/bin/discord-phoenix",
		}
	}
	for _, rel := range candidates {
		path := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if config.IsWindows || (info.Mode().Perm()&0o111) != 0 {
			return path
		}
	}
	return ""
}

func binaryContainsVersion(path, version string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	needle := append([]byte(version), 0)
	buf := make([]byte, config.ChunkSize)
	overlap := len(needle) - 1
	var tail []byte
	for {
		n, err := f.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if len(tail) > 0 {
				combined := append(tail, chunk...)
				if bytes.Contains(combined, needle) {
					return true
				}
				if len(combined) > overlap {
					tail = append(tail[:0], combined[len(combined)-overlap:]...)
				} else {
					tail = append(tail[:0], combined...)
				}
			} else {
				if bytes.Contains(chunk, needle) {
					return true
				}
				if overlap > 0 {
					start := max(0, len(chunk)-overlap)
					tail = append(tail[:0], chunk[start:]...)
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				return false
			}
			return false
		}
	}
}

func loggedVersion(root string) string {
	logPath := filepath.Join(
		config.XDG("XDG_STATE_HOME", ".local/state"),
		"discord-phoenix", "logs", "discord-desktop.log",
	)
	f, err := os.Open(logPath)
	if err != nil {
		return ""
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return ""
	}
	offset := max(int64(0), info.Size()-config.ChunkSize)
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(f, config.ChunkSize))
	if err != nil {
		return ""
	}

	var binary string
	for _, rel := range []string{
		"files/bin/discord-phoenix",
		"files/bin/DiscordDevelopment",
		"files/bin/DiscordCanary",
		"files/bin/DiscordPTB",
		"files/bin/Discord",
	} {
		candidate := filepath.Join(root, filepath.FromSlash(rel))
		if st, err := os.Stat(candidate); err == nil && st.Mode().IsRegular() {
			binary = candidate
			break
		}
	}
	if binary == "" {
		return ""
	}

	lines := bytes.Split(data, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		if !bytes.Contains(line, []byte("libdiscord::identity")) {
			continue
		}
		var event map[string]any
		if err := json.Unmarshal(line, &event); err != nil {
			continue
		}
		if event["target"] != "libdiscord::identity" {
			continue
		}
		fields, ok := event["fields"].(map[string]any)
		if !ok || fields["client"] != "desktop" {
			continue
		}
		candidate := releases.VersionText(fields["host_version"])
		if candidate != "" {
			if binaryContainsVersion(binary, candidate) {
				return candidate
			}
			return ""
		}
	}
	return ""
}

func InstalledVersion(root string) string {
	if Executable(root) == "" {
		return ""
	}
	paths := []string{
		filepath.Join(root, StateFile),
		filepath.Join(root, "delta_manifest.json"),
		filepath.Join(root, "files", "build_info.json"),
	}
	for _, p := range paths {
		meta, err := config.ReadJSON(p)
		if err != nil {
			continue
		}
		version := releases.VersionText(meta["host_version"])
		if version == "" {
			version = releases.VersionText(meta["version"])
		}
		if version != "" {
			return version
		}
	}
	if config.IsWindows {
		return ""
	}
	return loggedVersion(root)
}

func InstalledChannel(root string) string {
	exe := Executable(root)
	if exe == "" {
		return ""
	}
	if meta, err := config.ReadJSON(filepath.Join(root, StateFile)); err == nil {
		if ch, ok := meta["channel"].(string); ok && releases.IsValidChannel(ch) {
			return strings.ToLower(strings.TrimSpace(ch))
		}
	}
	if meta, err := config.ReadJSON(filepath.Join(root, "files", "build_info.json")); err == nil {
		if ch, ok := meta["releaseChannel"].(string); ok && releases.IsValidChannel(ch) {
			return strings.ToLower(strings.TrimSpace(ch))
		}
	}
	base := strings.ToLower(filepath.Base(exe))
	switch {
	case strings.Contains(base, "canary"):
		return "canary"
	case strings.Contains(base, "ptb"):
		return "ptb"
	case strings.Contains(base, "development"):
		return "development"
	case base == "discord" || base == "discord.exe":
		return "stable"
	}
	return ""
}

func PatchStatus(root string) string {
	if Executable(root) == "" {
		return ""
	}
	meta, err := config.ReadJSON(filepath.Join(root, StateFile))
	if err != nil {
		return ""
	}
	patched, ok := meta["patched"].(bool)
	if !ok || !patched {
		return ""
	}
	if exp, ok := meta["experiments"].(bool); ok && exp {
		return "patched, experiments"
	}
	return "patched"
}

func PrintStatus(root string) {
	fmt.Printf("Directory   %s\n", root)
	version := InstalledVersion(root)
	label := version
	if label == "" {
		if Executable(root) != "" {
			label = "version unknown"
		} else {
			label = "not installed"
		}
	}
	if ch := InstalledChannel(root); ch != "" {
		label = fmt.Sprintf("%s · %s", label, releases.ChannelLabel(ch))
	}
	if patched := PatchStatus(root); patched != "" {
		label = fmt.Sprintf("%s (%s)", label, patched)
	}
	fmt.Printf("Installed   %s\n", label)
}

func parseVersionParts(v string) []int {
	raw := strings.Split(v, ".")
	parts := make([]int, len(raw))
	for i, s := range raw {
		n, _ := strconv.Atoi(s)
		parts[i] = n
	}
	return parts
}

func Compare(local, remote string) string {
	if local == "" {
		return "installed version unavailable for comparison"
	}
	lp := parseVersionParts(local)
	rp := parseVersionParts(remote)
	width := max(len(lp), len(rp))
	for i := 0; i < width; i++ {
		lv, rv := 0, 0
		if i < len(lp) {
			lv = lp[i]
		}
		if i < len(rp) {
			rv = rp[i]
		}
		if lv < rv {
			return "update available"
		}
		if lv > rv {
			return "installed version is newer than the published version"
		}
	}
	return "up to date"
}
