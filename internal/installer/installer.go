package installer

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/andybalholm/brotli"

	"github.com/luqenov/DiscordPhoenixManager/internal/config"
	"github.com/luqenov/DiscordPhoenixManager/internal/console"
	"github.com/luqenov/DiscordPhoenixManager/internal/installed"
	"github.com/luqenov/DiscordPhoenixManager/internal/launchers"
	"github.com/luqenov/DiscordPhoenixManager/internal/releases"
)

const (
	backupSuffix    = ".previous-"
	lockBusyMessage = "An installation or cleanup is already in progress for this directory"
)

var backupIDRegex = regexp.MustCompile(`^[a-z0-9_]{8}$`)

func randomBackupSuffix() (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789_"
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	for i := range buf {
		buf[i] = alphabet[int(buf[i])%len(alphabet)]
	}
	return string(buf), nil
}

func isLinkedDirectory(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeSymlink != 0
}

func safeExtractPath(staging, name string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(name))
	if clean == "." || clean == "" {
		return staging, nil
	}
	if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
		return "", fmt.Errorf("Unsafe archive member path: %s", name)
	}
	dest := filepath.Join(staging, clean)
	rel, err := filepath.Rel(staging, dest)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", fmt.Errorf("Unsafe archive member path: %s", name)
	}
	return dest, nil
}

func extractTarReader(r io.Reader, staging string) error {
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		dest, err := safeExtractPath(staging, hdr.Name)
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode).Perm()
			if mode == 0 {
				mode = 0o644
			}
			out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				_ = out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			target := filepath.FromSlash(hdr.Linkname)
			if filepath.IsAbs(target) {
				return fmt.Errorf("Unsafe symlink target in archive: %s", hdr.Linkname)
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(dest), target))
			rel, err := filepath.Rel(staging, resolved)
			if err != nil || strings.HasPrefix(rel, "..") {
				return fmt.Errorf("Unsafe symlink target in archive: %s", hdr.Linkname)
			}
			_ = os.Remove(dest)
			if err := os.Symlink(hdr.Linkname, dest); err != nil {
				return err
			}
		case tar.TypeLink:
			linkDest, err := safeExtractPath(staging, hdr.Linkname)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			_ = os.Remove(dest)
			if err := os.Link(linkDest, dest); err != nil {
				return err
			}
		}
	}
}

func isValidTar(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	tr := tar.NewReader(f)
	_, err = tr.Next()
	return err == nil
}

func isGzip(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [2]byte
	n, err := f.Read(magic[:])
	return err == nil && n == 2 && magic[0] == 0x1f && magic[1] == 0x8b
}

func Extract(packagePath, staging string) error {
	if isGzip(packagePath) {
		f, err := os.Open(packagePath)
		if err != nil {
			return err
		}
		defer f.Close()
		gz, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer gz.Close()
		return extractTarReader(gz, staging)
	}
	if isValidTar(packagePath) {
		f, err := os.Open(packagePath)
		if err != nil {
			return err
		}
		defer f.Close()
		return extractTarReader(f, staging)
	}

	tarPath := strings.TrimSuffix(packagePath, filepath.Ext(packagePath)) + ".tar"
	src, err := os.Open(packagePath)
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := os.Create(tarPath)
	if err != nil {
		return err
	}
	br := brotli.NewReader(src)
	buf := make([]byte, config.ChunkSize)
	if _, err := io.CopyBuffer(out, br, buf); err != nil {
		_ = out.Close()
		return fmt.Errorf("Could not decompress the package with Brotli: %w", err)
	}
	if err := out.Close(); err != nil {
		return err
	}
	tf, err := os.Open(tarPath)
	if err != nil {
		return err
	}
	defer tf.Close()
	return extractTarReader(tf, staging)
}

func promptLine(reader *bufio.Reader, prompt string) (string, error) {
	fmt.Print(prompt)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if errors.Is(err, io.EOF) && line == "" {
		return "", io.EOF
	}
	return strings.TrimSpace(line), nil
}

func Install(root, channel, nativeTarget, nativeArch string, reader *bufio.Reader) error {
	ch, err := releases.NormalizeChannel(channel)
	if err != nil {
		return err
	}
	if (nativeTarget != "linux" && nativeTarget != "win") || (nativeArch != "x64" && nativeArch != "arm64") {
		return errors.New("Automatic installation requires Linux or Windows on x64 or arm64")
	}
	unlock, err := InstallationLock(root)
	if err != nil {
		return err
	}
	defer unlock()

	if isLinkedDirectory(root) {
		return errors.New("Choose a regular installation directory")
	}
	if info, err := os.Stat(root); err == nil {
		if !info.IsDir() {
			return errors.New("Choose a regular installation directory")
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			return err
		}
		if installed.Executable(root) == "" && len(entries) > 0 {
			return errors.New("The directory contains files from another installation or application")
		}
	}

	var rel releases.Release
	err = console.Activity("Checking for the latest version", func() error {
		var fetchErr error
		rel, fetchErr = releases.FetchRelease(ch, nativeTarget, nativeArch)
		return fetchErr
	})
	if err != nil {
		return err
	}

	installed.PrintStatus(root)
	fmt.Printf("Channel     %s\n", releases.ChannelLabel(ch))
	fmt.Printf("Published   %s\n", rel.Version)
	current := installed.InstalledVersion(root)
	currentChannel := installed.InstalledChannel(root)
	switchingChannel := currentChannel != "" && currentChannel != ch
	if switchingChannel {
		fmt.Printf("Switching   %s -> %s\n", releases.ChannelLabel(currentChannel), releases.ChannelLabel(ch))
	} else if current != "" && installed.Compare(current, rel.Version) != "update available" {
		status := installed.Compare(current, rel.Version)
		fmt.Println(strings.ToUpper(status[:1]) + status[1:])
		return launchers.CreateLauncher(root)
	}

	answer, err := promptLine(reader, "Download, install, and create the launcher? [y/N] ")
	if err != nil {
		return err
	}
	lower := strings.ToLower(answer)
	if lower != "y" && lower != "yes" {
		return nil
	}
	if rel.SHA256 == "" {
		fmt.Println(console.Paint("The manifest did not publish a SHA-256 for this package.", "93"))
	}

	work, err := os.MkdirTemp(filepath.Dir(root), "."+filepath.Base(root)+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	packagePath := filepath.Join(work, "package.distro")
	staging := filepath.Join(work, "app")
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return err
	}

	if err := console.Activity("Downloading the Discord package", func() error {
		return releases.Download(rel, packagePath)
	}); err != nil {
		return err
	}
	if err := console.Activity("Extracting the package", func() error {
		return Extract(packagePath, staging)
	}); err != nil {
		return err
	}

	manifest, err := config.ReadJSON(filepath.Join(staging, "delta_manifest.json"))
	_, hasFiles := manifest["files"].(map[string]any)
	if err != nil || installed.Executable(staging) == "" || !hasFiles {
		return errors.New("The package is missing the expected Discord Phoenix files")
	}

	stateBytes, _ := json.Marshal(map[string]string{
		"version": rel.Version,
		"channel": ch,
	})
	stateBytes = append(stateBytes, '\n')
	if err := config.WriteFileAtomic(filepath.Join(staging, installed.StateFile), stateBytes, 0o644); err != nil {
		return err
	}

	var backup string
	if _, err := os.Stat(root); err == nil {
		suffix, err := randomBackupSuffix()
		if err != nil {
			return err
		}
		backup = filepath.Join(filepath.Dir(root), filepath.Base(root)+backupSuffix+suffix)
		if err := os.Mkdir(backup, 0o755); err != nil {
			return err
		}
		if err := os.Rename(root, filepath.Join(backup, "app")); err != nil {
			_ = os.Remove(backup)
			return err
		}
	}

	if err := os.Rename(staging, root); err != nil {
		if backup != "" {
			_ = os.Rename(filepath.Join(backup, "app"), root)
			_ = os.Remove(backup)
		}
		return err
	}
	if err := launchers.CreateLauncher(root); err != nil {
		_ = os.Rename(root, staging)
		if backup != "" {
			_ = os.Rename(filepath.Join(backup, "app"), root)
			_ = os.Remove(backup)
		}
		return err
	}

	fmt.Println(console.Paint(fmt.Sprintf("Discord Phoenix %s (%s) installed.", rel.Version, releases.ChannelLabel(ch)), "92"))
	if backup != "" {
		fmt.Printf("Previous installation   %s\n", filepath.Join(backup, "app"))
	}
	return nil
}

type backupEntry struct {
	app  string
	info os.FileInfo
}

func previousInstallations(root string) []backupEntry {
	parent := filepath.Dir(root)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return nil
	}
	prefix := filepath.Base(root) + backupSuffix
	var backups []backupEntry
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) || !backupIDRegex.MatchString(name[len(prefix):]) {
			continue
		}
		folder := filepath.Join(parent, name)
		app := filepath.Join(folder, "app")
		if isLinkedDirectory(folder) || isLinkedDirectory(app) {
			continue
		}
		info, err := os.Stat(app)
		if err != nil || !info.IsDir() || installed.Executable(app) == "" {
			continue
		}
		backups = append(backups, backupEntry{app: app, info: info})
	}
	sort.Slice(backups, func(i, j int) bool {
		return backups[i].app < backups[j].app
	})
	return backups
}

func Cleanup(root string, reader *bufio.Reader) error {
	backups := previousInstallations(root)
	if len(backups) == 0 {
		fmt.Println("No previous installations found.")
		return nil
	}

	fmt.Println("Previous installations")
	for i, b := range backups {
		ver := installed.InstalledVersion(b.app)
		if ver == "" {
			ver = "version unknown"
		}
		fmt.Printf("  %d  %s   %s\n", i+1, ver, b.app)
	}

	choice, err := promptLine(reader, "Select a number, 'all', or Enter to cancel › ")
	if err != nil {
		return err
	}
	if choice == "" {
		return nil
	}

	var selected []backupEntry
	if strings.EqualFold(choice, "all") {
		selected = backups
	} else {
		idx, err := strconv.Atoi(choice)
		if err != nil || idx < 1 || idx > len(backups) {
			return errors.New("Select a listed installation number or 'all'")
		}
		selected = []backupEntry{backups[idx-1]}
	}

	for _, b := range selected {
		fmt.Printf("  %s\n", b.app)
	}
	confirm, err := promptLine(reader, "Permanently remove the selected installations? [y/N] ")
	if err != nil {
		return err
	}
	lower := strings.ToLower(confirm)
	if lower != "y" && lower != "yes" {
		return nil
	}

	unlock, err := InstallationLock(root)
	if err != nil {
		return err
	}
	defer unlock()

	current := previousInstallations(root)
	currentMap := make(map[string]os.FileInfo, len(current))
	for _, b := range current {
		currentMap[b.app] = b.info
	}
	for _, b := range selected {
		curInfo, ok := currentMap[b.app]
		if !ok || !os.SameFile(curInfo, b.info) {
			return errors.New("The selected installations changed. Run cleanup again.")
		}
	}
	for _, b := range selected {
		if err := os.RemoveAll(b.app); err != nil {
			return err
		}
		parentDir := filepath.Dir(b.app)
		if rest, err := os.ReadDir(parentDir); err == nil && len(rest) == 0 {
			_ = os.Remove(parentDir)
		}
		fmt.Println(console.Paint(fmt.Sprintf("Removed   %s", b.app), "92"))
	}
	return nil
}
