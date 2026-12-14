package upgrade

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsGHExtension(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"/home/u/.local/share/gh/extensions/gh-share/gh-share", true},
		{"C:\\Users\\u\\AppData\\Local\\GitHub CLI\\gh\\extensions\\gh-share\\gh-share.exe", true},
		{"/usr/local/bin/gh-share", false},
		{"/home/u/.local/bin/gh-share", false},
	}
	for _, tc := range cases {
		if got := IsGHExtension(tc.path); got != tc.want {
			t.Errorf("IsGHExtension(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestRunUpToDate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(githubRelease{TagName: "v2.0.0"})
	}))
	defer srv.Close()

	res, err := Run(context.Background(), Options{
		CurrentVersion: "v2.0.0",
		GOOS:           "linux",
		GOARCH:         "amd64",
		ExecutablePath: filepath.Join(t.TempDir(), "gh-share"),
		APIBase:        srv.URL,
		HTTPClient:     srv.Client(),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Upgraded {
		t.Fatalf("expected Upgraded=false when already at latest")
	}
	if res.ToVersion != "v2.0.0" {
		t.Fatalf("ToVersion = %q, want v2.0.0", res.ToVersion)
	}
}

func TestRunUpgradesAndVerifiesChecksum(t *testing.T) {
	wantBin := []byte("#!/bin/sh\necho new-binary\n")
	archiveBytes := makeTarGz(t, "gh-share", wantBin)
	sum := sha256.Sum256(archiveBytes)
	assetName := "gh-share_linux_amd64.tar.gz"
	checksums := fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), assetName)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/yuler/gh-share/releases/latest":
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v2.1.0",
				Assets: []githubAsset{
					{Name: assetName, BrowserDownloadURL: srv.URL + "/download/" + assetName},
					{Name: "checksums.txt", BrowserDownloadURL: srv.URL + "/download/checksums.txt"},
				},
			})
		case "/download/" + assetName:
			_, _ = w.Write(archiveBytes)
		case "/download/checksums.txt":
			_, _ = w.Write([]byte(checksums))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	exePath := filepath.Join(t.TempDir(), "gh-share")
	if err := os.WriteFile(exePath, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	res, err := Run(context.Background(), Options{
		CurrentVersion: "v2.0.0",
		GOOS:           "linux",
		GOARCH:         "amd64",
		ExecutablePath: exePath,
		APIBase:        srv.URL,
		HTTPClient:     srv.Client(),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.Upgraded || res.ToVersion != "v2.1.0" {
		t.Fatalf("unexpected result: %+v", res)
	}
	gotBin, err := os.ReadFile(exePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotBin, wantBin) {
		t.Fatalf("replaced binary = %q, want %q", gotBin, wantBin)
	}
}

func TestRunRejectsBadChecksum(t *testing.T) {
	archiveBytes := makeTarGz(t, "gh-share", []byte("new-binary"))
	assetName := "gh-share_linux_amd64.tar.gz"

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/yuler/gh-share/releases/latest":
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v2.1.0",
				Assets: []githubAsset{
					{Name: assetName, BrowserDownloadURL: srv.URL + "/download/" + assetName},
					{Name: "checksums.txt", BrowserDownloadURL: srv.URL + "/download/checksums.txt"},
				},
			})
		case "/download/" + assetName:
			_, _ = w.Write(archiveBytes)
		case "/download/checksums.txt":
			_, _ = w.Write([]byte("0000000000000000000000000000000000000000000000000000000000000000  " + assetName + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	exePath := filepath.Join(t.TempDir(), "gh-share")
	if err := os.WriteFile(exePath, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := Run(context.Background(), Options{
		CurrentVersion: "v2.0.0",
		GOOS:           "linux",
		GOARCH:         "amd64",
		ExecutablePath: exePath,
		APIBase:        srv.URL,
		HTTPClient:     srv.Client(),
	})
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("err = %v, want checksum mismatch", err)
	}
	got, _ := os.ReadFile(exePath)
	if string(got) != "old-binary" {
		t.Fatalf("existing binary should remain untouched, got %q", got)
	}
}

func makeTarGz(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{
		Name: name,
		Mode: 0o755,
		Size: int64(len(content)),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
