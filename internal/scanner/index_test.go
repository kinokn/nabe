package scanner

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"nabe/internal/filesystem"
	"nabe/internal/media"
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
	index, err := Open(t.Context(), filepath.Join(root, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()

	tool := filepath.Join(t.TempDir(), "ffprobe")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\n"+videoProbe+"\n"), 0700); err != nil {
		t.Fatal(err)
	}

	var discovered map[string]media.File
	var probed []string
	err = index.Refresh(t.Context(), root, tool, nil, func(u Update) {
		if u.Key != "" {
			if discovered[u.Key].Media != nil || u.Probed.Media == nil {
				t.Errorf("probe result: %+v", u.Probed)
			}
			probed = append(probed, u.Key)
		} else if u.Files != nil {
			discovered = u.Files
			if len(u.Files) != 2 || u.Files[xml].Path != filepath.Join(root, xml) || !u.Files[video].Confirmed ||
				u.Folders[subdir] == nil || u.Folders[root] == nil {
				t.Errorf("discovery: %+v", u)
			}
		}
	})
	if err != nil || !slices.Equal(probed, []string{video}) || discovered[video].Media != nil {
		t.Fatalf("expected independent discovery and probe updates: %v, %v", probed, err)
	}

	if err := os.Remove(filepath.Join(root, xml)); err != nil {
		t.Fatal(err)
	}
	var cache map[string]media.File
	err = index.Refresh(t.Context(), root, tool, nil, func(u Update) {
		if u.Key != "" {
			t.Errorf("probed unchanged file %s", u.Key)
		}
		if cache == nil {
			cache = u.Files
		}
	})
	if len(cache) != 2 || cache[video].Confirmed || cache[video].Media == nil {
		t.Errorf("cache: %+v", cache)
	}
	if err != nil {
		t.Fatal(err)
	}
	saved, err := index.load(t.Context(), root)
	if err != nil || len(saved.Files) != 1 || saved.Files[video].Media == nil {
		t.Fatalf("refreshed cache: %+v, %v", saved, err)
	}

	// Replacing a file can preserve both size and mtime.
	path := filepath.Join(root, video)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(root, "replacement")
	if err := os.WriteFile(replacement, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	var refreshed media.File
	err = index.Refresh(t.Context(), root, tool, nil, func(u Update) {
		if u.Key == video {
			refreshed = u.Probed
		}
	})
	if err != nil || refreshed.Media == nil || refreshed.Stamp.Identity == saved.Files[video].Stamp.Identity {
		t.Fatalf("replacement was not probed: %+v, %v", refreshed, err)
	}
}

func TestChangingFilesDoNotInterruptOtherProbes(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"changing.mp4", "vanishing.mp4", "stable.mp4", "broken.mp4"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("video"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	index, err := Open(t.Context(), filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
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

	results := make(map[string]media.File)
	record := func(u Update) {
		if u.Key != "" {
			results[u.Key] = u.Probed
		}
	}
	if err := index.Refresh(t.Context(), root, tool, nil, record); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"changing.mp4", "vanishing.mp4"} {
		file, ok := results[name]
		if !ok || file.Confirmed || file.Media != nil || file.ProbeError != "" {
			t.Errorf("%s: %+v", name, file)
		}
	}
	if results["stable.mp4"].Media == nil || results["broken.mp4"].ProbeError == "" {
		t.Fatalf("unrelated probes: %+v", results)
	}

	// A selected tool that disappeared must produce a visible, retryable error.
	if err := os.Remove(tool); err != nil {
		t.Fatal(err)
	}
	clear(results)
	if err := index.Refresh(t.Context(), root, tool, nil, record); err != nil {
		t.Fatal(err)
	}
	if results["broken.mp4"].ProbeError == "" {
		t.Fatal("missing ffprobe left the video pending")
	}
	// Retry a failed probe even when the fingerprint is unchanged.
	if err := os.WriteFile(tool, []byte("#!/bin/sh\n"+videoProbe+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := index.Refresh(t.Context(), root, tool, nil, record); err != nil {
		t.Fatal(err)
	}
	if retried := results["broken.mp4"]; retried.Media == nil || retried.ProbeError != "" {
		t.Fatalf("failed probe did not recover: %+v", retried)
	}
}

func TestFailedScanKeepsLastUsableCache(t *testing.T) {
	for _, scenario := range []string{"offline", "unreadable child", "mount mismatch", "cancelled after a probe", "root replaced", "child replaced", "child gone", "child linked"} {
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
			index, err := Open(t.Context(), filepath.Join(base, "index.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer index.Close()

			if err := index.Refresh(t.Context(), root, "", nil, nil); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(old); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var update func(Update)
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
				cached, err := index.load(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				cached.Volume = "another mount"
				if err := index.save(ctx, root, cached); err != nil {
					t.Fatal(err)
				}
				want = filesystem.ErrMountChanged
			case "cancelled after a probe":
				if err := os.WriteFile(filepath.Join(root, "new.mp4"), nil, 0600); err != nil {
					t.Fatal(err)
				}
				tool = filepath.Join(base, "ffprobe")
				if err := os.WriteFile(tool, []byte("#!/bin/sh\n"+videoProbe+"\n"), 0700); err != nil {
					t.Fatal(err)
				}
				update = func(u Update) {
					if u.Key != "" {
						cancel()
					}
				}
				want = context.Canceled
			case "root replaced", "child replaced", "child gone", "child linked":
				dir := root
				if scenario != "root replaced" {
					dir = filepath.Join(root, "child")
					if err := os.Mkdir(dir, 0700); err != nil {
						t.Fatal(err)
					}
				}
				update = func(u Update) {
					if len(u.Files) > 0 {
						return
					}
					previous := filepath.Join(base, "previous")
					if err := os.Rename(dir, previous); err != nil {
						t.Fatal(err)
					}
					switch scenario {
					case "child gone":
						want = fs.ErrNotExist
					case "child linked":
						// Stat would see the original directory through this link.
						if err := os.Symlink(previous, dir); err != nil {
							t.Fatal(err)
						}
					default:
						if err := os.Mkdir(dir, 0700); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			if err := index.Refresh(ctx, root, tool, nil, update); err == nil || want != nil && !errors.Is(err, want) {
				t.Fatalf("expected scan to fail, got %v", err)
			}
			saved, err := index.load(t.Context(), root)
			if err != nil || len(saved.Files) != 1 || saved.Files["old.xml"].Path != old {
				t.Fatalf("failed scan replaced the cache: %+v, %v", saved, err)
			}
		})
	}
}
