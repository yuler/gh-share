package upgrade

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const (
	defaultAPIBase = "https://api.github.com"
	defaultRepo    = "yuler/gh-share"
)

// maxDownloadBytes caps downloaded release assets and extracted binaries (100 MB).
// Declared as a var so unit tests can override it without allocating 100 MB.
var maxDownloadBytes int64 = 100 << 20

// Options configures an upgrade run.
type Options struct {
	CurrentVersion string
	Force          bool
	CheckOnly      bool
	GOOS           string
	GOARCH         string
	ExecutablePath string
	Repo           string
	APIBase        string
	HTTPClient     *http.Client
	Reporter       Reporter
	OnResolved     func(Result)
}

// Result describes the outcome of an upgrade check or replacement.
type Result struct {
	FromVersion    string
	ToVersion      string
	HasUpdate      bool
	Upgraded       bool
	AssetName      string
	ExecutablePath string
	CompareURL     string
	ReleaseURL     string
}

type githubRelease struct {
	TagName string        `json:"tag_name"`
	HTMLURL string        `json:"html_url"`
	Assets  []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// IsGHExtension reports whether exePath appears to live inside a GitHub CLI
// extensions directory (e.g. ~/.local/share/gh/extensions/gh-share/gh-share).
func IsGHExtension(exePath string) bool {
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}
	norm := strings.ToLower(strings.ReplaceAll(filepath.ToSlash(exePath), "\\", "/"))
	return strings.Contains(norm, "/gh/extensions/gh-share/")
}

// ArchiveName returns the release archive filename for goos/goarch.
func ArchiveName(goos, goarch string) string {
	ext := "tar.gz"
	if goos == "windows" {
		ext = "zip"
	}
	return fmt.Sprintf("gh-share_%s_%s.%s", goos, goarch, ext)
}

// Run checks for a newer GitHub Release and atomically replaces the binary.
func Run(ctx context.Context, opts Options) (Result, error) {
	if opts.GOOS == "" {
		opts.GOOS = runtime.GOOS
	}
	if opts.GOARCH == "" {
		opts.GOARCH = runtime.GOARCH
	}
	if opts.Repo == "" {
		opts.Repo = defaultRepo
	}
	if opts.APIBase == "" {
		opts.APIBase = defaultAPIBase
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = http.DefaultClient
	}
	if opts.ExecutablePath == "" {
		p, err := os.Executable()
		if err != nil {
			return Result{}, fmt.Errorf("resolve executable path: %w", err)
		}
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			p = resolved
		}
		opts.ExecutablePath = p
	}

	rel, err := fetchLatestRelease(ctx, opts.HTTPClient, opts.APIBase, opts.Repo)
	if err != nil {
		return Result{}, err
	}

	releaseURL := rel.HTMLURL
	if releaseURL == "" {
		releaseURL = fmt.Sprintf("https://github.com/%s/releases/tag/%s", opts.Repo, rel.TagName)
	}
	hasUpdate := Newer(opts.CurrentVersion, rel.TagName)
	res := Result{
		FromVersion:    opts.CurrentVersion,
		ToVersion:      rel.TagName,
		HasUpdate:      hasUpdate,
		AssetName:      ArchiveName(opts.GOOS, opts.GOARCH),
		ExecutablePath: opts.ExecutablePath,
		CompareURL:     CompareURL(opts.Repo, opts.CurrentVersion, rel.TagName),
		ReleaseURL:     releaseURL,
	}
	if opts.OnResolved != nil {
		opts.OnResolved(res)
	}
	if opts.CheckOnly || (!opts.Force && !hasUpdate) {
		return res, nil
	}

	archiveURL := findAssetURL(rel.Assets, res.AssetName)
	if archiveURL == "" {
		return res, fmt.Errorf("release %s does not contain asset %s", rel.TagName, res.AssetName)
	}
	checksumsURL := findAssetURL(rel.Assets, "checksums.txt")
	if checksumsURL == "" {
		return res, fmt.Errorf("release %s does not contain checksums.txt", rel.TagName)
	}

	allowLoopbackHTTP := isLoopbackHTTPURL(opts.APIBase)

	checksumsData, err := downloadBytes(ctx, opts.HTTPClient, checksumsURL, allowLoopbackHTTP, nil)
	if err != nil {
		return res, fmt.Errorf("download checksums.txt: %w", err)
	}
	expectedHash, err := parseChecksum(checksumsData, res.AssetName)
	if err != nil {
		return res, err
	}

	reportStep(opts.Reporter, fmt.Sprintf("Downloading %s", res.AssetName))
	archiveData, err := downloadBytes(ctx, opts.HTTPClient, archiveURL, allowLoopbackHTTP, opts.Reporter)
	if err != nil {
		return res, fmt.Errorf("download %s: %w", res.AssetName, err)
	}

	reportStep(opts.Reporter, "Verifying SHA256 checksum")
	actualSum := sha256.Sum256(archiveData)
	actualHash := hex.EncodeToString(actualSum[:])
	if !strings.EqualFold(actualHash, expectedHash) {
		return res, fmt.Errorf("checksum mismatch for %s: got %s, want %s", res.AssetName, actualHash, expectedHash)
	}

	binName := "gh-share"
	if opts.GOOS == "windows" {
		binName = "gh-share.exe"
	}
	reportStep(opts.Reporter, fmt.Sprintf("Extracting %s", binName))
	binData, err := extractBinary(archiveData, res.AssetName, binName)
	if err != nil {
		return res, fmt.Errorf("extract %s: %w", res.AssetName, err)
	}

	reportStep(opts.Reporter, fmt.Sprintf("Replacing %s", opts.ExecutablePath))
	if err := replaceBinary(opts.ExecutablePath, binData, opts.GOOS); err != nil {
		return res, err
	}
	res.Upgraded = true
	return res, nil
}

// Newer reports whether latest is a higher X.Y.Z than current.
// An unparsable current version (e.g. "dev") counts as older.
func Newer(current, latest string) bool {
	l, ok := parseSemver(latest)
	if !ok {
		return normalizeVersion(current) != normalizeVersion(latest)
	}
	c, ok := parseSemver(current)
	if !ok {
		return true
	}
	for i := range l {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

// CompareURL returns the GitHub compare URL from current to latest.
// Empty when current is not a release semver or matches latest.
func CompareURL(repo, current, latest string) string {
	if _, ok := parseSemver(current); !ok {
		return ""
	}
	if _, ok := parseSemver(latest); !ok {
		return ""
	}
	c := normalizeVersion(current)
	l := normalizeVersion(latest)
	if c == l {
		return ""
	}
	if repo == "" {
		repo = defaultRepo
	}
	return fmt.Sprintf("https://github.com/%s/compare/v%s...v%s", repo, c, l)
}

func parseSemver(v string) ([3]int, bool) {
	var out [3]int
	v = normalizeVersion(v)
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

func normalizeVersion(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

func fetchLatestRelease(ctx context.Context, client *http.Client, apiBase, repo string) (githubRelease, error) {
	url := strings.TrimRight(apiBase, "/") + "/repos/" + repo + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return githubRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "gh-share")
	if tok := authToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := client.Do(req)
	if err != nil {
		return githubRelease{}, fmt.Errorf("fetch latest release: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return githubRelease{}, fmt.Errorf("fetch latest release: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var rel githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return githubRelease{}, fmt.Errorf("decode latest release: %w", err)
	}
	if strings.TrimSpace(rel.TagName) == "" {
		return githubRelease{}, errors.New("latest release has empty tag_name")
	}
	return rel, nil
}

func authToken() string {
	if tok := strings.TrimSpace(os.Getenv("GH_TOKEN")); tok != "" {
		return tok
	}
	return strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
}

func findAssetURL(assets []githubAsset, name string) string {
	for _, a := range assets {
		if a.Name == name {
			return a.BrowserDownloadURL
		}
	}
	return ""
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isLoopbackHTTPURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Scheme, "http") && isLoopbackHost(u.Hostname())
}

func validateDownloadURL(rawURL string, allowLoopbackHTTP bool) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid download URL %q: %w", rawURL, err)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if allowLoopbackHTTP && isLoopbackHost(u.Hostname()) {
			return nil
		}
	}
	return fmt.Errorf("refusing non-HTTPS download URL: %s", rawURL)
}

func readAllLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("size exceeds maximum allowed limit of %d bytes", limit)
	}
	return data, nil
}

func downloadBytes(ctx context.Context, client *http.Client, rawURL string, allowLoopbackHTTP bool, rep Reporter) ([]byte, error) {
	if err := validateDownloadURL(rawURL, allowLoopbackHTTP); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "gh-share")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.Request != nil && resp.Request.URL != nil {
		if err := validateDownloadURL(resp.Request.URL.String(), allowLoopbackHTTP); err != nil {
			return nil, err
		}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	pw := &progressWriter{rep: rep, total: resp.ContentLength}
	data, err := readAllLimited(io.TeeReader(resp.Body, pw), maxDownloadBytes)
	reportProgressDone(rep)
	return data, err
}

func parseChecksum(data []byte, assetName string) (string, error) {
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.TrimPrefix(fields[1], "*") == assetName {
			return fields[0], nil
		}
	}
	return "", fmt.Errorf("checksum for %s not found in checksums.txt", assetName)
}

func extractBinary(archiveData []byte, archiveName, binName string) ([]byte, error) {
	if strings.HasSuffix(archiveName, ".zip") {
		return extractZip(archiveData, binName)
	}
	return extractTarGz(archiveData, binName)
}

func extractTarGz(data []byte, binName string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if filepath.Base(hdr.Name) == binName && hdr.Typeflag == tar.TypeReg {
			return readAllLimited(tr, maxDownloadBytes)
		}
	}
	return nil, fmt.Errorf("binary %s not found in archive", binName)
}

func extractZip(data []byte, binName string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if filepath.Base(f.Name) == binName && !f.FileInfo().IsDir() {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return readAllLimited(rc, maxDownloadBytes)
		}
	}
	return nil, fmt.Errorf("binary %s not found in archive", binName)
}

func replaceBinary(exePath string, binData []byte, goos string) error {
	dir := filepath.Dir(exePath)
	tmp, err := os.CreateTemp(dir, ".gh-share-upgrade-*")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(binData); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write new binary: %w", err)
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod new binary: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close new binary: %w", err)
	}

	if goos == "windows" {
		oldPath := exePath + ".old"
		_ = os.Remove(oldPath)
		if err := os.Rename(exePath, oldPath); err != nil {
			return fmt.Errorf("backup existing binary: %w", err)
		}
		if err := os.Rename(tmpPath, exePath); err != nil {
			_ = os.Rename(oldPath, exePath)
			return fmt.Errorf("install new binary: %w", err)
		}
		cleanup = false
		_ = os.Remove(oldPath)
		return nil
	}

	if err := os.Rename(tmpPath, exePath); err != nil {
		return fmt.Errorf("replace %s: %w", exePath, err)
	}
	cleanup = false
	return nil
}
