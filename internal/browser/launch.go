// Package browser manages Chrome browser processes and sessions over CDP.
package browser

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"time"
)

// Config holds configuration for launching a browser session.
type Config struct {
	// ChromePath overrides the auto-detected Chromium/Chrome binary path.
	ChromePath string
	// WarmTabs is the number of tabs to pre-warm in the tab pool (default 2).
	WarmTabs int
	// ExtraFlags are appended to the default launch flags.
	ExtraFlags []string
	// UserDataDir overrides the temporary user data directory.
	UserDataDir string
	// Headless controls whether Chrome runs without a visible window.
	// Defaults to true (headless). Set to false to watch the agent work
	// in a real Chrome window — useful for debugging and demos.
	Headless *bool
}

// HeadlessOff is a convenience helper: returns a *bool(false) so you can write
//
//	browser.Config{Headless: browser.HeadlessOff()}
func HeadlessOff() *bool { b := false; return &b }

var debugPortRe = regexp.MustCompile(`DevTools listening on (ws://[^\s]+)`)

// defaultChromePaths returns candidate Chromium/Chrome binary paths for the
// current platform.
func defaultChromePaths() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/usr/bin/chromium-browser",
			"/usr/bin/chromium",
		}
	case "linux":
		return []string{
			"/usr/bin/chromium-browser",
			"/usr/bin/chromium",
			"/usr/bin/google-chrome",
			"/usr/bin/google-chrome-stable",
		}
	case "windows":
		return []string{
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
		}
	default:
		return nil
	}
}

// findChrome returns a usable Chrome binary path.
// Resolution order:
//  1. Config.ChromePath (explicit override)
//  2. Well-known system installation paths
//  3. Auto-download Chromium via ensureChromium (cached in ~/.cache/gouse/)
func findChrome(ctx context.Context, cfg Config) (string, error) {
	if cfg.ChromePath != "" {
		if _, err := os.Stat(cfg.ChromePath); err != nil {
			return "", fmt.Errorf("browser: chrome path %q not found: %w", cfg.ChromePath, err)
		}
		return cfg.ChromePath, nil
	}
	for _, p := range defaultChromePaths() {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	// No system Chrome found — auto-download Chromium.
	return ensureChromium(ctx)
}

// launchChrome starts a Chrome process with headless agent flags and returns
// the WebSocket debugger URL and the running process.
func launchChrome(ctx context.Context, cfg Config) (wsURL string, cmd *exec.Cmd, cleanup func(), err error) {
	chromePath, err := findChrome(ctx, cfg)
	if err != nil {
		return "", nil, nil, err
	}

	userDataDir := cfg.UserDataDir
	if userDataDir == "" {
		userDataDir, err = os.MkdirTemp("", "gouse-chrome-*")
		if err != nil {
			return "", nil, nil, fmt.Errorf("browser: create user data dir: %w", err)
		}
		cleanup = func() { os.RemoveAll(userDataDir) }
	} else {
		cleanup = func() {}
	}

	headless := cfg.Headless == nil || *cfg.Headless // default: true
	flags := []string{
		"--no-sandbox",
		"--disable-dev-shm-usage",
		"--disable-extensions",
		"--no-first-run",
		"--disable-background-networking",
		"--disable-renderer-backgrounding",
		"--remote-debugging-port=0", // OS assigns a free port
		"--user-data-dir=" + userDataDir,
	}
	if headless {
		flags = append(flags, "--headless=new", "--disable-gpu")
	}
	flags = append(flags, cfg.ExtraFlags...)

	cmd = exec.CommandContext(ctx, chromePath, flags...)

	// Chrome writes the debugger URL to stderr.
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cleanup()
		return "", nil, nil, fmt.Errorf("browser: stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		cleanup()
		return "", nil, nil, fmt.Errorf("browser: start chrome: %w", err)
	}

	// Parse the debugger URL from stderr with a timeout.
	wsURL, err = readDebugURL(ctx, stderr)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		cleanup()
		return "", nil, nil, err
	}

	// Continue draining stderr in the background to prevent pipe blocking.
	go io.Copy(io.Discard, stderr)

	return wsURL, cmd, cleanup, nil
}

// readDebugURL reads Chrome's stderr until it finds the DevTools WebSocket URL
// or the context is cancelled.
func readDebugURL(ctx context.Context, r io.Reader) (string, error) {
	urlCh := make(chan string, 1)
	errCh := make(chan error, 1)

	go func() {
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			line := scanner.Text()
			if m := debugPortRe.FindStringSubmatch(line); m != nil {
				urlCh <- m[1]
				return
			}
		}
		if err := scanner.Err(); err != nil {
			errCh <- fmt.Errorf("browser: reading chrome stderr: %w", err)
		} else {
			errCh <- fmt.Errorf("browser: chrome exited without printing debug URL")
		}
	}()

	timeout := time.NewTimer(30 * time.Second)
	defer timeout.Stop()

	select {
	case url := <-urlCh:
		return url, nil
	case err := <-errCh:
		return "", err
	case <-timeout.C:
		return "", fmt.Errorf("browser: timed out waiting for chrome debug URL")
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
