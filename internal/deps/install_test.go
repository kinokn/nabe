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
			manager := Manager{Bin: bin}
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
			err := manager.install(ctx, server.Client(), []Asset{a}, func(Progress) {})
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

func TestExtractOnlyVerifiedRegularMembers(t *testing.T) {
	for _, test := range []struct {
		name   string
		kind   byte
		expect bool
	}{
		{"regular member", tar.TypeReg, true},
		{"symlink member", tar.TypeSymlink, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var archive bytes.Buffer
			gz := gzip.NewWriter(&archive)
			tw := tar.NewWriter(gz)
			payload := []byte("known executable contents")
			member := Member{Name: FFmpeg, Member: "release/bin/ffmpeg", Bytes: int64(len(payload)),
				SHA256: fmt.Sprintf("%x", sha256.Sum256(payload))}
			entry := tar.Header{Name: member.Member, Mode: 0755, Typeflag: test.kind, Size: member.Bytes}
			if test.kind == tar.TypeSymlink {
				entry.Linkname, entry.Size = "other", 0
			}
			if err := tw.WriteHeader(&entry); err != nil {
				t.Fatal(err)
			}
			if test.kind == tar.TypeReg {
				if _, err := tw.Write(payload); err != nil {
					t.Fatal(err)
				}
			}
			if err := tw.WriteHeader(&tar.Header{Name: "release/bin/ffplay", Typeflag: tar.TypeReg}); err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(tw.Close(), gz.Close()); err != nil {
				t.Fatal(err)
			}
			stage := t.TempDir()
			err := extract(t.Context(), Asset{Archive: "tar.gz", Files: []Member{member}}, &archive, stage, func(int64) {})
			if (err == nil) != test.expect {
				t.Fatalf("extract error = %v", err)
			}
			if _, err := os.Stat(filepath.Join(stage, "ffplay")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unlisted file was extracted: %v", err)
			}
			data, err := os.ReadFile(filepath.Join(stage, Executable(FFmpeg)))
			if test.expect {
				if err != nil || !bytes.Equal(data, payload) {
					t.Fatalf("extracted wrong contents: %q, %v", data, err)
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("invalid member was extracted: %v", err)
			}
		})
	}
}
