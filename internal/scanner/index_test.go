package scanner

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"nabe/internal/fileindex"
	"nabe/internal/store"
)

const videoProbe = `printf '%s' '{"streams":[{"codec_type":"video","codec_name":"h264"}],"format":{"format_name":"mp4"}}'`

func TestScanDiscoversProbesAndReusesTheCache(t *testing.T) {
	root := t.TempDir()
	subdir := filepath.Join(root, "nested")
	if err := os.Mkdir(subdir, 0700); err != nil {
		t.Fatal(err)
	}
	video, xml := "nested/画面.MP4", "take.xml"
	for _, name := range []string{video, xml, "ignore.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, video), filepath.Join(root, "alias.mp4")); err != nil {
		t.Fatal(err)
	}
	// SQLite files in the scanned directory are unrelated observations.
	db, err := store.Open(t.Context(), filepath.Join(root, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	index := NewIndex(db)
	tool := filepath.Join(t.TempDir(), "ffprobe")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\n"+videoProbe+"\n"), 0700); err != nil {
		t.Fatal(err)
	}

	var discovered map[string]fileindex.File
	var probed []string
	err = index.Refresh(t.Context(), root, tool, Updates{
		Discovered: func(files map[string]fileindex.File, folders []string) {
			discovered = files
			if len(files) != 2 || files[xml].Kind != fileindex.XML || !files[video].Confirmed ||
				!slices.Equal(folders, []string{subdir}) {
				t.Errorf("discovery: %+v, %v", files, folders)
			}
		},
		Probed: func(file fileindex.File) {
			if discovered[file.RelativePath].Media != nil || file.Media == nil {
				t.Errorf("probe result: %+v", file)
			}
			probed = append(probed, file.RelativePath)
		},
	})
	if err != nil || !slices.Equal(probed, []string{video}) || discovered[video].Media != nil {
		t.Fatalf("expected independent discovery and probe updates: %v, %v", probed, err)
	}

	if err := os.Remove(filepath.Join(root, xml)); err != nil {
		t.Fatal(err)
	}
	err = index.Refresh(t.Context(), root, tool, Updates{
		Cached: func(files map[string]fileindex.File) {
			if len(files) != 2 || files[video].Confirmed || files[video].Media == nil {
				t.Errorf("cache: %+v", files)
			}
		},
		Probed: func(file fileindex.File) { t.Errorf("probed unchanged file %s", file.Path) },
	})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := db.Load(t.Context(), root)
	if err != nil || len(saved.Files) != 1 || saved.Files[video].Media == nil {
		t.Fatalf("refreshed cache: %+v, %v", saved, err)
	}
}

func TestChangingFilesDoNotInterruptOtherProbes(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"changing.mp4", "vanishing.mp4", "stable.mp4", "broken.mp4"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("video"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tool := filepath.Join(t.TempDir(), "ffprobe")
	script := `#!/bin/sh
for arg do path=$arg; done
case "$path" in
  */changing.mp4) printf x >> "$path";;
  */vanishing.mp4) rm -- "$path";;
  */broken.mp4) echo 'Invalid data' >&2; exit 1;;
esac
` + videoProbe + "\n"
	if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	index := NewIndex(db)
	results := make(map[string]fileindex.File)
	if err := index.Refresh(t.Context(), root, tool, Updates{Probed: func(file fileindex.File) {
		results[file.RelativePath] = file
	}}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"changing.mp4", "vanishing.mp4"} {
		file, ok := results[name]
		if !ok || file.Confirmed || file.ProbeStatus() != fileindex.Pending {
			t.Errorf("%s: %+v", name, file)
		}
	}
	if results["stable.mp4"].Media == nil || results["broken.mp4"].ProbeStatus() != fileindex.Failed {
		t.Fatalf("unrelated probes: %+v", results)
	}

	// Retry a failed probe even when the fingerprint is unchanged.
	if err := os.WriteFile(tool, []byte("#!/bin/sh\n"+videoProbe+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := index.Refresh(t.Context(), root, tool, Updates{}); err != nil {
		t.Fatal(err)
	}
	saved, err := db.Load(t.Context(), root)
	retried := saved.Files["broken.mp4"]
	if err != nil || retried.Media == nil || retried.ProbeError != "" {
		t.Fatalf("failed probe did not recover: %+v, %v", retried, err)
	}
}

func TestFailedScanKeepsLastUsableCache(t *testing.T) {
	for _, scenario := range []string{"offline", "unreadable child", "mount mismatch", "cancelled after a probe", "root replaced during scan"} {
		t.Run(scenario, func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, "work")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			old := filepath.Join(root, "old.xml")
			if err := os.WriteFile(old, nil, 0600); err != nil {
				t.Fatal(err)
			}
			db, err := store.Open(t.Context(), filepath.Join(base, "index.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			index := NewIndex(db)
			if err := index.Refresh(t.Context(), root, "", Updates{}); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(old); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			updates := Updates{Cached: func(files map[string]fileindex.File) {
				if files["old.xml"].Path != old {
					t.Errorf("missing previous cache: %+v", files)
				}
			}}
			var tool string
			var want error
			switch scenario {
			case "offline":
				if err := os.Rename(root, root+"-offline"); err != nil {
					t.Fatal(err)
				}
				want = fs.ErrNotExist
			case "unreadable child":
				child := filepath.Join(root, "unreadable")
				if err := os.Mkdir(child, 0000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(child, 0700) })
				if _, err := os.ReadDir(child); !errors.Is(err, fs.ErrPermission) {
					t.Skip("current user can read directories without permissions")
				}
				want = fs.ErrPermission
			case "mount mismatch":
				cached, err := db.Load(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				cached.Volume = "another mount"
				if err := db.Save(ctx, root, cached); err != nil {
					t.Fatal(err)
				}
				want = ErrVolumeChanged
			case "cancelled after a probe":
				if err := os.WriteFile(filepath.Join(root, "new.mp4"), nil, 0600); err != nil {
					t.Fatal(err)
				}
				tool = filepath.Join(base, "ffprobe")
				if err := os.WriteFile(tool, []byte("#!/bin/sh\n"+videoProbe+"\n"), 0700); err != nil {
					t.Fatal(err)
				}
				updates.Probed = func(fileindex.File) { cancel() }
				want = context.Canceled
			case "root replaced during scan":
				updates.Discovered = func(map[string]fileindex.File, []string) {
					if err := os.Rename(root, root+"-previous"); err != nil {
						t.Errorf("move root: %v", err)
					}
					if err := os.Mkdir(root, 0700); err != nil {
						t.Errorf("replace root: %v", err)
					}
				}
			}
			if err := index.Refresh(ctx, root, tool, updates); err == nil || want != nil && !errors.Is(err, want) {
				t.Fatalf("expected scan to fail, got %v", err)
			}
			saved, err := db.Load(t.Context(), root)
			if err != nil || len(saved.Files) != 1 || saved.Files["old.xml"].Path != old {
				t.Fatalf("failed scan replaced the cache: %+v, %v", saved, err)
			}
		})
	}
}
