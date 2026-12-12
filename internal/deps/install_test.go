package deps

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFailedInstallPreservesExistingTools(t *testing.T) {
	for _, scenario := range []string{"http failure", "checksum mismatch", "cancelled"} {
		t.Run(scenario, func(t *testing.T) {
			bin := t.TempDir()
			manager := Manager{Bin: bin, Temp: t.TempDir()}
			oldDir := filepath.Join(bin, ".nabe-tools.previous")
			if err := os.Mkdir(oldDir, 0700); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{FFmpeg, FFprobe} {
				if err := os.WriteFile(filepath.Join(oldDir, name), []byte(name), 0755); err != nil {
					t.Fatal(err)
				}
			}
			before := []byte(`{"ffmpeg":".nabe-tools.previous","ffprobe":".nabe-tools.previous"}`)
			if err := os.WriteFile(manager.activePath(), before, 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch scenario {
				case "http failure":
					w.WriteHeader(http.StatusBadGateway)
				case "checksum mismatch":
					fmt.Fprint(w, "wrong")
				case "cancelled":
					cancel()
					<-r.Context().Done()
				}
			}))
			defer server.Close()
			a := Asset{Name: "FFmpeg + ffprobe", URL: server.URL, Bytes: 5,
				SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("right")))}
			err := manager.Install(ctx, []Asset{a}, func(Progress) {})
			want := map[string]string{"http failure": "HTTP 502", "checksum mismatch": "archive SHA256", "cancelled": "context canceled"}
			if err == nil || !strings.Contains(err.Error(), want[scenario]) {
				t.Fatalf("install error = %v", err)
			}
			if scenario == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation lost: %v", err)
			}
			after, err := os.ReadFile(manager.activePath())
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("active pointer changed: %s, %v", after, err)
			}
			for _, name := range []string{FFmpeg, FFprobe} {
				data, err := os.ReadFile(filepath.Join(oldDir, name))
				if err != nil || string(data) != name {
					t.Fatalf("existing %s changed: %s, %v", name, data, err)
				}
			}
			entries, err := os.ReadDir(bin)
			if err != nil || len(entries) != 2 {
				t.Fatalf("staging directory not cleaned: %v, %v", entries, err)
			}
		})
	}
}

func TestInstallStopsOnUnreadableToolIndex(t *testing.T) {
	manager := Manager{Bin: t.TempDir(), Temp: t.TempDir()}
	if err := os.WriteFile(manager.activePath(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	err := manager.Install(t.Context(), []Asset{{Name: "test"}}, func(Progress) {
		t.Fatal("started installation with a broken tool index")
	})
	if err == nil || !strings.Contains(err.Error(), "read managed dependencies") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInstallOnlyActivatesVerifiedTools(t *testing.T) {
	for _, scenario := range []string{"valid", "symlink", "duplicate", "bad digest", "cancel before activation"} {
		t.Run(scenario, func(t *testing.T) {
			var archive bytes.Buffer
			gz := gzip.NewWriter(&archive)
			tw := tar.NewWriter(gz)
			payload := []byte("#!/bin/sh\necho 'ffprobe version 1.0'\n")
			member := Member{Name: FFprobe, Member: "bin/ffprobe", Bytes: int64(len(payload)), SHA256: fmt.Sprintf("%x", sha256.Sum256(payload))}
			entry := tar.Header{Name: member.Member, Mode: 0755, Typeflag: tar.TypeReg, Size: member.Bytes}
			if scenario == "symlink" {
				entry.Typeflag, entry.Linkname, entry.Size = tar.TypeSymlink, "other", 0
			}
			if scenario == "bad digest" {
				member.SHA256 = "wrong"
			}
			copies := 1
			if scenario == "duplicate" {
				copies = 2
			}
			for range copies {
				if err := tw.WriteHeader(&entry); err != nil {
					t.Fatal(err)
				}
				if entry.Typeflag == tar.TypeReg {
					if _, err := tw.Write(payload); err != nil {
						t.Fatal(err)
					}
				}
				entry.Name = "./" + member.Member
			}
			if err := tw.WriteHeader(&tar.Header{Name: "bin/ffplay", Typeflag: tar.TypeReg}); err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(tw.Close(), gz.Close()); err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(archive.Bytes()) }))
			defer server.Close()
			asset := Asset{Name: FFprobe, Version: "1.0", URL: server.URL, Archive: "tar.gz", Files: []Member{member},
				Bytes: int64(archive.Len()), SHA256: fmt.Sprintf("%x", sha256.Sum256(archive.Bytes()))}
			manager := Manager{Bin: t.TempDir(), Temp: t.TempDir()}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			err := manager.Install(ctx, []Asset{asset}, func(p Progress) {
				if p.Stage == "activate" {
					if err := manager.SavePaths([]string{"other"}); err == nil || !strings.Contains(err.Error(), "batch lock") {
						t.Errorf("concurrent path change: %v", err)
					}
					if scenario == "cancel before activation" {
						cancel()
					}
				}
			})
			if scenario != "valid" {
				if err == nil || scenario == "cancel before activation" && !errors.Is(err, context.Canceled) {
					t.Fatalf("install: %v", err)
				}
				if files, err := os.ReadDir(manager.Bin); err != nil || len(files) != 0 {
					t.Fatalf("left installed files: %v %v", files, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", "")
			manager.SearchFile = filepath.Join(manager.Temp, "paths.toml")
			report, err := manager.Check(t.Context())
			if err != nil || !report[FFprobe].Ready {
				t.Fatalf("installed tool unavailable: %+v %v", report, err)
			}
			dir := filepath.Dir(report[FFprobe].Path)
			if _, err := os.Stat(filepath.Join(dir, "ffplay")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unlisted file: %v", err)
			}
			if data, err := os.ReadFile(report[FFprobe].Path); err != nil || !bytes.Equal(data, payload) {
				t.Fatalf("installed contents: %q %v", data, err)
			}
		})
	}
}
