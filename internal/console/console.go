package console

import (
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/luqenov/DiscordPhoenixManager/internal/config"
)

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

func IsTTY() bool {
	return !config.IsWindows && isTerminal(os.Stdout) && os.Getenv("TERM") != "dumb"
}

func ColorEnabled() bool {
	_, noColor := os.LookupEnv("NO_COLOR")
	return IsTTY() && !noColor
}

func Paint(message, color string) string {
	if !ColorEnabled() {
		return message
	}
	return fmt.Sprintf("\033[%sm%s\033[0m", color, message)
}

func MenuScreen(fn func(redraw bool) int) int {
	interactive := IsTTY() && isTerminal(os.Stdin)
	if interactive {
		fmt.Print("\033[?1049h")
		defer fmt.Print("\033[?1049l")
	}
	return fn(interactive)
}

func Activity(message string, fn func() error) error {
	if !IsTTY() {
		fmt.Fprintf(os.Stderr, "%s…\n", message)
		return fn()
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		frames := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
		ticker := time.NewTicker(80 * time.Millisecond)
		defer ticker.Stop()
		idx := 0
		for {
			fmt.Printf("\r%s %s…", Paint(string(frames[idx%len(frames)]), "95"), message)
			idx++
			select {
			case <-stop:
				return
			case <-ticker.C:
			}
		}
	}()

	err := fn()
	close(stop)
	wg.Wait()
	fmt.Print("\r\033[2K")
	return err
}
