package releases

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/luqenov/DiscordPhoenixManager/internal/config"
)

const (
	API            = "https://updates.discord.com/distributions/phoenix/manifests/latest"
	DefaultChannel = "development"
	userAgent      = "DiscordPhoenixManager/2.0"
)

var (
	Channels      = map[string]string{"stable": "Stable", "ptb": "PTB", "canary": "Canary", "development": "Development"}
	ChannelOrder  = []string{"stable", "ptb", "canary", "development"}
	Platforms     = map[string]string{"linux": "Linux", "osx": "macOS", "win": "Windows"}
	PlatformOrder = []string{"linux", "osx", "win"}
	Arches        = []string{"x64", "arm64"}
	versionRegex  = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)*$`)
	sha256Regex   = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
)

type Release struct {
	Channel string
	Version string
	URL     string
	SHA256  string
}

type Target struct {
	Channel  string
	Platform string
	Arch     string
}

func IsValidChannel(channel string) bool {
	_, ok := Channels[strings.ToLower(strings.TrimSpace(channel))]
	return ok
}

func NormalizeChannel(channel string) (string, error) {
	ch := strings.ToLower(strings.TrimSpace(channel))
	if ch == "" {
		return DefaultChannel, nil
	}
	if _, ok := Channels[ch]; !ok {
		return "", fmt.Errorf("invalid channel %q (choose stable, ptb, canary, or development)", channel)
	}
	return ch, nil
}

func ChannelLabel(channel string) string {
	if label, ok := Channels[strings.ToLower(strings.TrimSpace(channel))]; ok {
		return label
	}
	return channel
}

func HTTPSURL(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("Invalid URL in the manifest")
	}
	for _, r := range raw {
		if unicode.IsSpace(r) || r < 32 {
			return "", errors.New("Invalid URL in the manifest")
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("Invalid URL in the manifest")
	}
	if parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil {
		return "", errors.New("Downloads require an HTTPS URL without credentials")
	}
	return raw, nil
}

func newHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			ResponseHeaderTimeout: 30 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("Too many redirects")
			}
			if _, err := HTTPSURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
}

func openURL(rawURL, accept string, timeout time.Duration) (*http.Response, error) {
	validURL, err := HTTPSURL(rawURL)
	if err != nil {
		return nil, err
	}
	parsed, _ := url.Parse(validURL)
	host := parsed.Hostname()

	req, err := http.NewRequest(http.MethodGet, validURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", userAgent)

	resp, err := newHTTPClient(timeout).Do(req)
	if err != nil {
		return nil, fmt.Errorf("Could not connect to %s: %w", host, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("HTTP %d (%s)", resp.StatusCode, host)
	}
	return resp, nil
}

func VersionText(value any) string {
	switch v := value.(type) {
	case []any:
		if len(v) == 0 {
			return ""
		}
		parts := make([]string, len(v))
		for i, item := range v {
			f, ok := item.(float64)
			if !ok || math.Trunc(f) != f || f < 0 {
				return ""
			}
			parts[i] = strconv.FormatInt(int64(f), 10)
		}
		s := strings.Join(parts, ".")
		if versionRegex.MatchString(s) {
			return s
		}
	case string:
		if versionRegex.MatchString(v) {
			return v
		}
	}
	return ""
}

func FetchRelease(channel, target, arch string) (Release, error) {
	ch, err := NormalizeChannel(channel)
	if err != nil {
		return Release{}, err
	}
	query := url.Values{}
	query.Set("arch", arch)
	query.Set("channel", ch)
	query.Set("platform", target)

	resp, err := openURL(API+"?"+query.Encode(), "application/json", 30*time.Second)
	if err != nil {
		return Release{}, err
	}
	defer resp.Body.Close()

	var manifest map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&manifest); err != nil {
		return Release{}, err
	}
	full := manifest
	if nested, ok := manifest["full"].(map[string]any); ok {
		full = nested
	}
	if full == nil {
		return Release{}, errors.New("The manifest does not list a full package")
	}

	version := VersionText(full["host_version"])
	if version == "" {
		version = VersionText(full["version"])
	}
	rawURL, _ := full["url"].(string)
	if version == "" || rawURL == "" {
		return Release{}, errors.New("The manifest is missing the full package version or URL")
	}

	var checksum string
	if rawSum, exists := full["package_sha256"]; exists && rawSum != nil {
		s, ok := rawSum.(string)
		if !ok || !sha256Regex.MatchString(s) {
			return Release{}, errors.New("Invalid SHA-256 in the manifest")
		}
		checksum = strings.ToLower(s)
	} else if rawSum, exists := full["sha256"]; exists && rawSum != nil {
		s, ok := rawSum.(string)
		if !ok || !sha256Regex.MatchString(s) {
			return Release{}, errors.New("Invalid SHA-256 in the manifest")
		}
		checksum = strings.ToLower(s)
	}

	validURL, err := HTTPSURL(rawURL)
	if err != nil {
		return Release{}, err
	}
	return Release{Channel: ch, Version: version, URL: validURL, SHA256: checksum}, nil
}

func Download(rel Release, destination string) error {
	resp, err := openURL(rel.URL, "application/octet-stream", 0)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	out, err := os.Create(destination)
	if err != nil {
		return err
	}
	defer out.Close()

	hasher := sha256.New()
	buf := make([]byte, config.ChunkSize)
	written, err := io.CopyBuffer(io.MultiWriter(out, hasher), resp.Body, buf)
	if err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if resp.ContentLength >= 0 && written != resp.ContentLength {
		return errors.New("The server sent an incomplete download")
	}
	if rel.SHA256 != "" && hex.EncodeToString(hasher.Sum(nil)) != rel.SHA256 {
		return errors.New("The package SHA-256 does not match the manifest")
	}
	return nil
}

func NativeTarget() (string, string) {
	var target string
	switch runtime.GOOS {
	case "linux":
		target = "linux"
	case "darwin":
		target = "osx"
	case "windows":
		target = "win"
	}
	var arch string
	switch runtime.GOARCH {
	case "amd64":
		arch = "x64"
	case "arm64":
		arch = "arm64"
	}
	return target, arch
}

func isValidArch(arch string) bool {
	for _, a := range Arches {
		if a == arch {
			return true
		}
	}
	return false
}

func SelectedTarget(nativeTarget, nativeArch, target, arch string) (string, string, error) {
	if target == "" {
		target = nativeTarget
	}
	if arch == "" {
		arch = nativeArch
	}
	if _, ok := Platforms[target]; !ok || !isValidArch(arch) {
		return "", "", errors.New("Specify a supported target with --platform and --arch, or use check --all")
	}
	return target, arch, nil
}

func AllTargets() [][2]string {
	targets := make([][2]string, 0, len(PlatformOrder)*len(Arches))
	for _, target := range PlatformOrder {
		for _, arch := range Arches {
			targets = append(targets, [2]string{target, arch})
		}
	}
	return targets
}

func ChannelTargets(channel string) []Target {
	targets := make([]Target, 0, len(PlatformOrder)*len(Arches))
	for _, platform := range PlatformOrder {
		for _, arch := range Arches {
			targets = append(targets, Target{Channel: channel, Platform: platform, Arch: arch})
		}
	}
	return targets
}

func AllChannelTargets() []Target {
	targets := make([]Target, 0, len(ChannelOrder)*len(PlatformOrder)*len(Arches))
	for _, ch := range ChannelOrder {
		targets = append(targets, ChannelTargets(ch)...)
	}
	return targets
}
