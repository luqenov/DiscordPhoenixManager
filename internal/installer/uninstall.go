package installer

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/luqenov/DiscordPhoenixManager/internal/config"
	"github.com/luqenov/DiscordPhoenixManager/internal/console"
	"github.com/luqenov/DiscordPhoenixManager/internal/installed"
	"github.com/luqenov/DiscordPhoenixManager/internal/launchers"
)

type UninstallOptions struct {
	RemovePhoenix bool
	Yes           bool
}

const windowsRemovePathScript = `
$ErrorActionPreference = 'Stop'
$target = $env:DPM_UNINSTALL_BIN_DIR
if (!$target) { exit 0 }
$normalized = $target.TrimEnd('\')
$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if (!$userPath) { exit 0 }
$entries = $userPath -split ';' | Where-Object { $_ -and $_.Trim() -ne '' }
$filtered = $entries | Where-Object { -not $_.TrimEnd('\').Equals($normalized, [StringComparison]::OrdinalIgnoreCase) }
if ($filtered.Count -ne $entries.Count) {
    [Environment]::SetEnvironmentVariable('Path', ($filtered -join ';'), 'User')
    Write-Output 'updated'
}
`

func isTempGoBuild(exePath string) bool {
	clean := filepath.Clean(exePath)
	tmp := filepath.Clean(os.TempDir())
	if strings.HasPrefix(clean, tmp+string(os.PathSeparator)) && strings.Contains(clean, "go-build") {
		return true
	}
	return false
}

func removeDirIfEmpty(dir string) {
	entries, err := os.ReadDir(dir)
	if err == nil && len(entries) == 0 {
		_ = os.Remove(dir)
	}
}

func removeWindowsUserPath(binDir string) {
	powershell, err := exec.LookPath("powershell.exe")
	if err != nil {
		return
	}
	cmd := exec.Command(powershell, "-NoProfile", "-NonInteractive", "-Command", windowsRemovePathScript)
	cmd.Env = append(os.Environ(), "DPM_UNINSTALL_BIN_DIR="+binDir)
	if out, err := cmd.CombinedOutput(); err == nil && strings.TrimSpace(string(out)) == "updated" {
		fmt.Printf("Removed from PATH   %s\n", binDir)
	}
}

func scheduleWindowsSelfDelete(exePath string) error {
	binDir := filepath.Dir(exePath)
	parentDir := filepath.Dir(binDir)
	script := fmt.Sprintf(
		`ping 127.0.0.1 -n 2 > NUL & del /F /Q "%s" & rmdir "%s" 2>NUL & rmdir "%s" 2>NUL`,
		exePath, binDir, parentDir,
	)
	cmd := exec.Command("cmd.exe", "/C", script)
	return cmd.Start()
}

func RemovePhoenix(root string) error {
	unlock, err := InstallationLock(root)
	if err != nil {
		return err
	}
	lockPath := filepath.Join(filepath.Dir(root), "."+filepath.Base(root)+".phoenix.lock")
	released := false
	release := func() {
		if !released {
			unlock()
			released = true
		}
	}
	defer release()

	if isLinkedDirectory(root) {
		return errors.New("Refusing to remove a symlinked installation directory")
	}

	if info, err := os.Stat(root); err == nil {
		if !info.IsDir() {
			return errors.New("Refusing to remove a non-directory installation path")
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			return err
		}
		if installed.Executable(root) == "" && len(entries) > 0 {
			return errors.New("Refusing to remove directory: it contains files from another application")
		}
		if err := os.RemoveAll(root); err != nil {
			return err
		}
		fmt.Println(console.Paint(fmt.Sprintf("Removed   %s", root), "92"))
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	for _, b := range previousInstallations(root) {
		if err := os.RemoveAll(b.app); err != nil {
			return err
		}
		removeDirIfEmpty(filepath.Dir(b.app))
		fmt.Println(console.Paint(fmt.Sprintf("Removed   %s", b.app), "92"))
	}

	release()
	_ = os.Remove(lockPath)
	return nil
}

// Uninstall removes dpm (binary, config, and Windows PATH entry) and optionally
// removes the Discord Phoenix installation, backups, and desktop launcher.
// Returns true if uninstall proceeded, false if cancelled by the user.
func Uninstall(root string, opts UninstallOptions, reader *bufio.Reader) (bool, error) {
	exePath, exeErr := os.Executable()
	if exeErr == nil {
		if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
			exePath = resolved
		}
	}
	canRemoveExe := exeErr == nil && exePath != "" && !isTempGoBuild(exePath)

	cfgFile := config.ConfigFile()
	cfgDir := config.ConfigDir()
	phoenixInstalled := installed.Executable(root) != ""
	backups := previousInstallations(root)
	hasLauncher := launchers.HasLauncher()

	fmt.Println("This will uninstall dpm:")
	if canRemoveExe {
		fmt.Printf("  Binary      %s\n", exePath)
	} else {
		fmt.Println("  Binary      (running via temporary build; binary will not be deleted)")
	}
	fmt.Printf("  Config      %s\n", cfgFile)
	if config.IsWindows && canRemoveExe {
		fmt.Printf("  User PATH   remove %s (if present)\n", filepath.Dir(exePath))
	}

	if !opts.Yes {
		ans, err := promptLine(reader, "\nUninstall dpm? [y/N] ")
		if err != nil {
			return false, err
		}
		lower := strings.ToLower(ans)
		if lower != "y" && lower != "yes" {
			fmt.Println("Uninstall cancelled.")
			return false, nil
		}
	}

	removePhoenix := opts.RemovePhoenix
	if !removePhoenix && !opts.Yes && (phoenixInstalled || len(backups) > 0 || hasLauncher) {
		fmt.Println()
		if phoenixInstalled {
			fmt.Printf("  Phoenix     %s\n", root)
		}
		if len(backups) > 0 {
			fmt.Printf("  Backups     %d previous installation(s)\n", len(backups))
		}
		if hasLauncher {
			if config.IsWindows {
				fmt.Println("  Launcher    Start menu > Discord Phoenix")
			} else {
				fmt.Printf("  Launcher    %s\n", launchers.DesktopFilePath())
			}
		}
		ans, err := promptLine(reader, "Also remove Discord Phoenix and its launcher? [y/N] ")
		if err != nil {
			return false, err
		}
		lower := strings.ToLower(ans)
		removePhoenix = lower == "y" || lower == "yes"
	}

	if removePhoenix {
		if removed, err := launchers.RemoveLauncher(); err != nil {
			fmt.Fprintln(os.Stderr, console.Paint("Warning: "+err.Error(), "93"))
		} else if removed {
			fmt.Println(console.Paint("Removed   launcher", "92"))
		}
		if err := RemovePhoenix(root); err != nil {
			return false, err
		}
	}

	if err := os.Remove(cfgFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	} else if err == nil {
		fmt.Println(console.Paint(fmt.Sprintf("Removed   %s", cfgFile), "92"))
	}
	removeDirIfEmpty(cfgDir)

	if canRemoveExe {
		if config.IsWindows {
			removeWindowsUserPath(filepath.Dir(exePath))
			if err := scheduleWindowsSelfDelete(exePath); err != nil {
				return false, fmt.Errorf("Could not schedule removal of %s: %w", exePath, err)
			}
			fmt.Println(console.Paint(fmt.Sprintf("Scheduled removal of %s", exePath), "92"))
		} else {
			if err := os.Remove(exePath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return false, fmt.Errorf("Could not remove %s: %w", exePath, err)
			}
			fmt.Println(console.Paint(fmt.Sprintf("Removed   %s", exePath), "92"))
		}
	}

	fmt.Println(console.Paint("dpm has been uninstalled.", "92"))
	return true, nil
}
