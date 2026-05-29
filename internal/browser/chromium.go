package browser

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// chromiumCDN is the base URL for Google's official Chromium snapshot builds.
const chromiumCDN = "https://commondatastorage.googleapis.com/chromium-browser-snapshots"

// platformSpec describes how to download Chromium for one OS/arch combination.
type platformSpec struct {
	// folder is the CDN path segment, e.g. "Mac_Arm".
	folder string
	// archive is the zip filename inside the CDN, e.g. "chrome-mac.zip".
	archive string
	// execRelPath is the path to the Chrome binary inside the extracted zip.
	execRelPath string
}

// currentPlatform returns the CDN spec for the machine running gouse.
func currentPlatform() (platformSpec, error) {
	key := runtime.GOOS + "/" + runtime.GOARCH
	specs := map[string]platformSpec{
		"darwin/amd64": {
			folder:      "Mac",
			archive:     "chrome-mac.zip",
			execRelPath: "chrome-mac/Chromium.app/Contents/MacOS/Chromium",
		},
		"darwin/arm64": {
			folder:      "Mac_Arm",
			archive:     "chrome-mac.zip",
			execRelPath: "chrome-mac/Chromium.app/Contents/MacOS/Chromium",
		},
		"linux/amd64": {
			folder:      "Linux_x64",
			archive:     "chrome-linux.zip",
			execRelPath: "chrome-linux/chrome",
		},
		"linux/arm64": {
			folder:      "Linux_ARM",
			archive:     "chrome-linux.zip",
			execRelPath: "chrome-linux/chrome",
		},
		"windows/amd64": {
			folder:      "Win_x64",
			archive:     "chrome-win.zip",
			execRelPath: filepath.Join("chrome-win", "chrome.exe"),
		},
		"windows/386": {
			folder:      "Win",
			archive:     "chrome-win.zip",
			execRelPath: filepath.Join("chrome-win", "chrome.exe"),
		},
	}
	s, ok := specs[key]
	if !ok {
		return platformSpec{}, fmt.Errorf("browser: unsupported platform %s — install Chrome manually and set Config.ChromePath", key)
	}
	return s, nil
}

// chromiumCacheDir returns the directory where gouse caches downloaded Chromium builds.
//
//   - Mac   : ~/Library/Caches/gouse/chromium/
//   - Linux : ~/.cache/gouse/chromium/
//   - Windows: %LocalAppData%\gouse\chromium\
func chromiumCacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("browser: user cache dir: %w", err)
	}
	return filepath.Join(base, "gouse", "chromium"), nil
}

// fetchLatestRevision asks the CDN for the most recent snapshot revision
// number for the given platform folder. Returns the revision string, e.g. "1331488".
func fetchLatestRevision(ctx context.Context, folder string) (string, error) {
	url := fmt.Sprintf("%s/%s/LAST_CHANGE", chromiumCDN, folder)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("browser: fetch revision: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("browser: fetch revision: HTTP %d from %s", resp.StatusCode, url)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 32))
	if err != nil {
		return "", fmt.Errorf("browser: read revision: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}

// ensureChromium makes sure a Chromium binary is available on this machine.
// If a cached download exists it is returned immediately (no network call).
// Otherwise it fetches the latest revision number, downloads the zip, extracts
// it, and caches it under chromiumCacheDir().
//
// Progress is written to stderr so the user sees download activity.
// The returned path points directly to the Chromium executable.
func ensureChromium(ctx context.Context) (string, error) {
	spec, err := currentPlatform()
	if err != nil {
		return "", err
	}

	cacheBase, err := chromiumCacheDir()
	if err != nil {
		return "", err
	}

	// Check whether any previously downloaded revision is present.
	// We store each revision under cacheBase/{revision}/.
	existingExec, err := findCachedChromium(cacheBase, spec.execRelPath)
	if err == nil {
		return existingExec, nil // already downloaded — fast path
	}

	// Nothing cached — fetch the latest revision for this platform.
	fmt.Fprintf(os.Stderr, "gouse: no Chrome found — downloading Chromium (%s)…\n", spec.folder)

	revision, err := fetchLatestRevision(ctx, spec.folder)
	if err != nil {
		return "", fmt.Errorf("browser: %w\n(hint: install Chrome/Chromium manually and set Config.ChromePath)", err)
	}

	revDir := filepath.Join(cacheBase, revision)

	// Guard against a partially-extracted previous attempt.
	execPath := filepath.Join(revDir, spec.execRelPath)
	if _, err := os.Stat(execPath); err == nil {
		return execPath, nil
	}

	// Download the zip.
	zipURL := fmt.Sprintf("%s/%s/%s/%s", chromiumCDN, spec.folder, revision, spec.archive)
	zipPath, err := downloadFile(ctx, zipURL, revDir)
	if err != nil {
		return "", fmt.Errorf("browser: download Chromium: %w", err)
	}
	defer os.Remove(zipPath) // clean up zip after extraction

	// Extract.
	fmt.Fprintf(os.Stderr, "gouse: extracting Chromium…\n")
	if err := extractZip(zipPath, revDir); err != nil {
		return "", fmt.Errorf("browser: extract Chromium: %w", err)
	}

	// Verify the executable landed where we expect.
	if _, err := os.Stat(execPath); err != nil {
		return "", fmt.Errorf("browser: Chromium binary not found at %s after extraction", execPath)
	}

	// Ensure executable bit is set on Unix.
	if runtime.GOOS != "windows" {
		if err := os.Chmod(execPath, 0755); err != nil {
			return "", fmt.Errorf("browser: chmod Chromium: %w", err)
		}
	}

	fmt.Fprintf(os.Stderr, "gouse: Chromium ready at %s\n", execPath)
	return execPath, nil
}

// findCachedChromium scans cacheBase for an already-extracted Chromium binary.
// It returns the path to the first one found, or an error if none exist.
func findCachedChromium(cacheBase, execRelPath string) (string, error) {
	entries, err := os.ReadDir(cacheBase)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		candidate := filepath.Join(cacheBase, e.Name(), execRelPath)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no cached Chromium found in %s", cacheBase)
}

// downloadFile downloads url into a temp file inside destDir and returns its path.
// It prints a simple progress indicator (MB downloaded / total MB) to stderr.
func downloadFile(ctx context.Context, url, destDir string) (string, error) {
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}

	total := resp.ContentLength // may be -1 if unknown

	tmp, err := os.CreateTemp(destDir, "chromium-download-*.zip")
	if err != nil {
		return "", err
	}
	defer tmp.Close()

	var downloaded int64
	buf := make([]byte, 512*1024) // 512 KB chunks
	lastPrint := int64(-1)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := tmp.Write(buf[:n]); wErr != nil {
				return "", wErr
			}
			downloaded += int64(n)
			// Print progress every ~10 MB.
			mb := downloaded / (10 * 1024 * 1024)
			if mb != lastPrint {
				lastPrint = mb
				if total > 0 {
					pct := int(float64(downloaded) / float64(total) * 100)
					fmt.Fprintf(os.Stderr, "\rgouse: downloading Chromium… %d MB / %d MB (%d%%)",
						downloaded/1024/1024, total/1024/1024, pct)
				} else {
					fmt.Fprintf(os.Stderr, "\rgouse: downloading Chromium… %d MB", downloaded/1024/1024)
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", readErr
		}
		// Respect context cancellation.
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}
	}
	fmt.Fprintf(os.Stderr, "\rgouse: download complete (%d MB)          \n", downloaded/1024/1024)
	return tmp.Name(), nil
}

// extractZip extracts all files from zipPath into destDir, preserving directory
// structure and Unix file permissions embedded in the zip metadata.
func extractZip(zipPath, destDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	for _, f := range r.File {
		// Sanitise path: strip leading "/" or ".." components.
		target := filepath.Join(destDir, filepath.FromSlash(f.Name))
		if !strings.HasPrefix(target, filepath.Clean(destDir)+string(os.PathSeparator)) {
			return fmt.Errorf("zip: illegal path %q", f.Name)
		}

		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
			continue
		}

		// Ensure parent directory exists.
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}

		// Extract file.
		mode := f.FileInfo().Mode()
		if mode == 0 {
			mode = 0644
		}
		dst, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return err
		}
		src, err := f.Open()
		if err != nil {
			dst.Close()
			return err
		}
		_, copyErr := io.Copy(dst, src)
		src.Close()
		dst.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}
