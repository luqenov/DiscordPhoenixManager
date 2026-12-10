package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"

	"github.com/luqenov/DiscordPhoenixManager/internal/config"
	"github.com/luqenov/DiscordPhoenixManager/internal/console"
	"github.com/luqenov/DiscordPhoenixManager/internal/installed"
	"github.com/luqenov/DiscordPhoenixManager/internal/installer"
	"github.com/luqenov/DiscordPhoenixManager/internal/launchers"
	"github.com/luqenov/DiscordPhoenixManager/internal/patcher"
	"github.com/luqenov/DiscordPhoenixManager/internal/releases"
)

var version = "2.0.0"

func check(root string, targets [][2]string, nativeTarget, nativeArch string) int {
	if len(targets) == 1 {
		installed.PrintStatus(root)
	}

	type fetchResult struct {
		rel releases.Release
		err error
	}
	results := make([]fetchResult, len(targets))

	_ = console.Activity("Checking Discord manifests", func() error {
		var wg sync.WaitGroup
		for i, target := range targets {
			wg.Add(1)
			go func(idx int, t [2]string) {
				defer wg.Done()
				rel, err := releases.FetchRelease(t[0], t[1])
				results[idx] = fetchResult{rel: rel, err: err}
			}(i, target)
		}
		wg.Wait()
		return nil
	})

	failed := 0
	for i, target := range targets {
		label := fmt.Sprintf("%s %s", releases.Platforms[target[0]], target[1])
		res := results[i]
		if res.err != nil {
			fmt.Fprintln(os.Stderr, console.Paint(fmt.Sprintf("%s  %s", label, res.err), "91"))
			failed = 1
			continue
		}
		fmt.Printf("%s  %s\n", label, console.Paint(res.rel.Version, "96"))
		if target[0] == nativeTarget && target[1] == nativeArch && installed.Executable(root) != "" {
			fmt.Printf("  %s\n", installed.Compare(installed.InstalledVersion(root), res.rel.Version))
		}
		fmt.Printf("  %s\n", res.rel.URL)
	}
	return failed
}

func readLine(reader *bufio.Reader, prompt string) (string, error) {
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

func menu(root, nativeTarget, nativeArch string, redraw bool) int {
	launcherLabel := "a .desktop launcher"
	title := "◆  Discord Phoenix  ·  development"
	if config.IsWindows {
		launcherLabel = "a Start menu shortcut"
		title = "Discord Phoenix - development"
	}

	reader := bufio.NewReader(os.Stdin)
	for {
		if redraw {
			fmt.Print("\033[H\033[2J")
		}
		fmt.Printf("\n%s\n", console.Paint(title, "1;95"))
		installed.PrintStatus(root)
		fmt.Printf(
			"\n  1  Check for updates on this system\n"+
				"  2  List releases for Linux, macOS, and Windows\n"+
				"  3  Download and install or update (Linux / Windows)\n"+
				"  4  Patch installed Discord Phoenix\n"+
				"  5  Create %s\n"+
				"  6  Change the default directory\n"+
				"  7  Remove previous installations\n"+
				"  0  Exit\n\n",
			launcherLabel,
		)

		var choice string
		for {
			line, err := readLine(reader, "Select › ")
			if errors.Is(err, io.EOF) {
				fmt.Println()
				return 130
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
				return 1
			}
			if line == "" || strings.ContainsRune(line, '\x1b') || strings.ContainsRune(line, '\u009b') {
				continue
			}
			if len(line) == 1 && line[0] >= '0' && line[0] <= '7' {
				choice = line
				break
			}
			fmt.Println(console.Paint("Invalid option.", "93"))
		}

		if choice == "0" {
			return 0
		}
		if redraw {
			fmt.Print("\033[H\033[2J")
		}

		var actionErr error
		switch choice {
		case "1":
			t, a, err := releases.SelectedTarget(nativeTarget, nativeArch, "", "")
			if err != nil {
				actionErr = err
			} else {
				check(root, [][2]string{{t, a}}, nativeTarget, nativeArch)
			}
		case "2":
			check(root, releases.AllTargets(), nativeTarget, nativeArch)
		case "3":
			actionErr = installer.Install(root, nativeTarget, nativeArch, reader)
		case "4":
			ans, err := readLine(reader, "Enable Experiments in Settings as well? [Y/n] ")
			if err != nil {
				actionErr = err
			} else {
				lower := strings.ToLower(ans)
				enableExperiments := lower != "n" && lower != "no"
				_, actionErr = patcher.PatchInstallation(root, enableExperiments)
			}
		case "5":
			actionErr = launchers.CreateLauncher(root)
		case "6":
			defDir := config.DefaultDirectory()
			val, err := readLine(reader, fmt.Sprintf("New path [Enter for %s] › ", defDir))
			if err != nil {
				actionErr = err
			} else {
				targetDir := defDir
				if val != "" {
					targetDir, err = config.LocalPath(val)
				}
				if err != nil {
					actionErr = err
				} else {
					cfgBytes, _ := json.Marshal(map[string]string{"directory": targetDir})
					cfgBytes = append(cfgBytes, '\n')
					if err := config.WriteFileAtomic(config.ConfigFile(), cfgBytes, 0o600); err != nil {
						actionErr = err
					} else {
						root = targetDir
						fmt.Printf("Default directory saved to %s\n", config.ConfigFile())
					}
				}
			}
		case "7":
			actionErr = installer.Cleanup(root, reader)
		}

		if errors.Is(actionErr, io.EOF) {
			fmt.Println()
			return 130
		}
		if actionErr != nil {
			fmt.Fprintln(os.Stderr, console.Paint("Error: "+actionErr.Error(), "91"))
		}
		if redraw {
			if _, err := readLine(reader, "\nPress Enter to return to the menu › "); errors.Is(err, io.EOF) {
				fmt.Println()
				return 130
			}
		}
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: dpm [-h] [--dir PATH] [--version] {status,check,install,patch,desktop,cleanup} ...")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Discord Phoenix Manager")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "commands:")
	fmt.Fprintln(w, "  status     show the installation status")
	fmt.Fprintln(w, "  check      check the official manifest")
	fmt.Fprintln(w, "  install    download and set up Phoenix on Linux or Windows")
	fmt.Fprintln(w, "  patch      patch the installed Phoenix executable")
	fmt.Fprintln(w, "  desktop    create a desktop launcher or Windows Start menu shortcut")
	fmt.Fprintln(w, "  cleanup    list and remove previous installations")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "options:")
	fmt.Fprintln(w, "  --dir PATH   installation directory for this run")
	fmt.Fprintln(w, "  --version    show version and exit")
	fmt.Fprintln(w, "  -h, --help   show this help message and exit")
}

func run() int {
	fs := flag.NewFlagSet("dpm", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var dirFlag string
	var showVersion bool
	var showHelp bool
	fs.StringVar(&dirFlag, "dir", "", "installation directory for this run")
	fs.BoolVar(&showVersion, "version", false, "show version and exit")
	fs.BoolVar(&showHelp, "help", false, "show help")
	fs.BoolVar(&showHelp, "h", false, "show help")

	if err := fs.Parse(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
		printUsage(os.Stderr)
		return 2
	}
	if showHelp {
		printUsage(os.Stdout)
		return 0
	}
	if showVersion {
		fmt.Printf("dpm %s\n", version)
		return 0
	}

	var root string
	var err error
	if dirFlag != "" {
		root, err = config.LocalPath(dirFlag)
	} else {
		cfg, cfgErr := config.ReadJSON(config.ConfigFile())
		if cfgErr != nil {
			fmt.Fprintln(os.Stderr, console.Paint("Error: "+cfgErr.Error(), "91"))
			return 1
		}
		savedDir := config.DefaultDirectory()
		if v, ok := cfg["directory"].(string); ok && v != "" {
			savedDir = v
		}
		root, err = config.LocalPath(savedDir)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
		return 1
	}

	nativeTarget, nativeArch := releases.NativeTarget()
	args := fs.Args()
	if len(args) == 0 {
		return console.MenuScreen(func(redraw bool) int {
			return menu(root, nativeTarget, nativeArch, redraw)
		})
	}

	cmd := args[0]
	cmdArgs := args[1:]

	switch cmd {
	case "status":
		if len(cmdArgs) > 0 && (cmdArgs[0] == "-h" || cmdArgs[0] == "--help") {
			fmt.Println("usage: dpm status")
			return 0
		}
		installed.PrintStatus(root)
		return 0

	case "check":
		checkFS := flag.NewFlagSet("dpm check", flag.ContinueOnError)
		checkFS.SetOutput(os.Stderr)
		var allFlag bool
		var platformFlag string
		var archFlag string
		checkFS.BoolVar(&allFlag, "all", false, "check all six targets")
		checkFS.StringVar(&platformFlag, "platform", "", "platform to check (linux, osx, win)")
		checkFS.StringVar(&archFlag, "arch", "", "architecture to check (x64, arm64)")
		if err := checkFS.Parse(cmdArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if allFlag && (platformFlag != "" || archFlag != "") {
			fmt.Fprintln(os.Stderr, "error: --all cannot be combined with --platform or --arch")
			return 2
		}
		if platformFlag != "" {
			if _, ok := releases.Platforms[platformFlag]; !ok {
				fmt.Fprintf(os.Stderr, "error: invalid --platform %q (choose linux, osx, or win)\n", platformFlag)
				return 2
			}
		}
		if archFlag != "" && archFlag != "x64" && archFlag != "arm64" {
			fmt.Fprintf(os.Stderr, "error: invalid --arch %q (choose x64 or arm64)\n", archFlag)
			return 2
		}
		var targets [][2]string
		if allFlag {
			targets = releases.AllTargets()
		} else {
			t, a, err := releases.SelectedTarget(nativeTarget, nativeArch, platformFlag, archFlag)
			if err != nil {
				fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
				return 1
			}
			targets = [][2]string{{t, a}}
		}
		return check(root, targets, nativeTarget, nativeArch)

	case "install":
		if len(cmdArgs) > 0 && (cmdArgs[0] == "-h" || cmdArgs[0] == "--help") {
			fmt.Println("usage: dpm install")
			return 0
		}
		reader := bufio.NewReader(os.Stdin)
		if err := installer.Install(root, nativeTarget, nativeArch, reader); err != nil {
			if errors.Is(err, io.EOF) {
				fmt.Println()
				return 130
			}
			fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
			return 1
		}
		return 0

	case "patch":
		patchFS := flag.NewFlagSet("dpm patch", flag.ContinueOnError)
		patchFS.SetOutput(os.Stderr)
		var noExperiments bool
		patchFS.BoolVar(&noExperiments, "no-experiments", false, "skip enabling Experiments in Settings")
		if err := patchFS.Parse(cmdArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if _, err := patcher.PatchInstallation(root, !noExperiments); err != nil {
			fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
			return 1
		}
		return 0

	case "desktop":
		if len(cmdArgs) > 0 && (cmdArgs[0] == "-h" || cmdArgs[0] == "--help") {
			fmt.Println("usage: dpm desktop")
			return 0
		}
		if err := launchers.CreateLauncher(root); err != nil {
			fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
			return 1
		}
		return 0

	case "cleanup":
		if len(cmdArgs) > 0 && (cmdArgs[0] == "-h" || cmdArgs[0] == "--help") {
			fmt.Println("usage: dpm cleanup")
			return 0
		}
		reader := bufio.NewReader(os.Stdin)
		if err := installer.Cleanup(root, reader); err != nil {
			if errors.Is(err, io.EOF) {
				fmt.Println()
				return 130
			}
			fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
			return 1
		}
		return 0

	default:
		fmt.Fprintf(os.Stderr, "error: unknown command %q\n", cmd)
		printUsage(os.Stderr)
		return 2
	}
}

func main() {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		fmt.Println()
		os.Exit(130)
	}()
	os.Exit(run())
}
