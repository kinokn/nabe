package encoder

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/export"
	"nabe/internal/filesystem"
	"nabe/internal/media"
)

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0700); err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T) (deps.Manager, export.Settings) {
	t.Helper()
	layout := config.Layout(t.TempDir())
	if err := layout.Prepare(); err != nil {
		t.Fatal(err)
	}
	if err := config.CreateDefault(layout.Config()); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(string(layout), layout.Config())
	if err != nil {
		t.Fatal(err)
	}
	m := deps.Manager{Base: string(layout), Bin: layout.Tools(), Temp: layout.Temp(), SearchFile: layout.Path("conf/paths.toml")}
	t.Setenv("RUN_DIR", m.Base)
	write(t, filepath.Join(m.Bin, "ffmpeg"), `#!/bin/sh
set -eu
case "$*" in
-version) echo 'ffmpeg version 8.1';;
*-h\ *) echo 'Encoder av1_nvenc ready; Encoder aac; Filter color; Filter ass; Muxer mp4; Muxer matroska';;
*lavfi*) echo preflight >> "$RUN_DIR/calls"; exit "${GPU_FAILURE:-0}";;
*)
echo encode >> "$RUN_DIR/calls"
echo diagnostic >&2
echo result >&3
case "$*" in
 *no-time.mkv*) printf 'out_time_us=N/A\nprogress=end\n'; exit;;
esac
printf 'out_time_us=1000000\nfps=30\nspeed=2x\nprogress=continue\n'
case "$*" in
 *missing.mkv*) printf 'out_time_us=2000000\nprogress=continue\nprogress=end\n';;
 *valid-then-na.mkv*) printf 'out_time_us=2000000\nfps=30\nspeed=2x\nprogress=continue\nout_time_us=N/A\nprogress=end\n';;
 *invalid.mkv*) printf 'out_time_us=N/A\nspeed=N/A\nfps=0\nprogress=end\n';;
 *fail.mkv*) exit 1;;
 *wait.mkv*) exec sleep 60;;
esac
;;
esac`)
	write(t, filepath.Join(m.Bin, "ffprobe"), `#!/bin/sh
case "$*" in
-version) echo 'ffprobe version 8.1';exit;;
*.partial) if [ "${SWAP_STAGE:-}" = "yes" ]; then for path do :; done; rm "$path"; printf 'someone else' > "$path"; fi
codec=av1; duration=${OUTPUT_DURATION-3};;
*) echo probe >> "$RUN_DIR/calls"; codec=h264; duration=${INPUT_DURATION-3};;
esac
echo '{"streams":[{"index":0,"codec_type":"video","codec_name":"'"$codec"'","width":640,"height":360,"pix_fmt":"yuv420p"}],"format":{"format_name":"mp4","duration":"'"$duration"'"}}'`)
	return m, c.MediaSettings()
}

func finalize(t *testing.T, m deps.Manager, settings export.Settings, d export.Decisions, action export.Decision, names ...string) export.Plan {
	t.Helper()
	var files []media.File
	selected := make(map[string]filesystem.Stamp)
	for _, name := range names {
		path := filepath.Join(m.Base, name)
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			write(t, path, "video")
		}
		stamp, err := filesystem.ReadStamp(path)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, media.File{Directory: m.Base, Path: path, Confirmed: true, Stamp: stamp})
		selected[path] = stamp
	}
	r := export.Request{Workspace: export.NewWorkspace([]string{m.Base}, files, settings, nil), Settings: settings, Selected: selected}
	preview, err := r.Preview(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	if action != "" {
		for _, e := range preview.Entries() {
			if len(e.Conflicts) > 0 {
				d[e.Input] = export.Choice{Decision: action, Target: e.Output}
			}
		}
		preview, err = r.Preview(t.Context(), d)
		if err != nil {
			t.Fatal(err)
		}
	}
	plan, err := r.Finalize(t.Context(), preview, filepath.Join(m.Bin, "ffprobe"))
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range plan.Review().Skipped {
		if item.Problem != nil {
			t.Fatal(item.Problem)
		}
	}
	return plan
}

func TestRunUsesConfirmedPlanAndContinuesAfterFailure(t *testing.T) {
	m, s := setup(t)
	s.Export.Directory = filepath.Join(m.Base, "new", "exports")
	s.Encoding.CQ = 63
	s.Encoding.Preset = "p7"
	plan := finalize(t, m, s, export.Decisions{}, "", "b.mkv", "a-fail.mkv", "c.mkv")
	view := plan.Review()
	view.Tasks[1].Output.Path = "other"
	view.Tasks[1].Streams[0].Action = "hevc"
	s.Export.Directory = t.TempDir()
	s.Encoding.CQ = 0
	var updates []Update
	batch, err := RunConfirmed(t.Context(), m, plan, func(p Update) {
		if p.Fraction != nil {
			updates = append(updates, p)
		}
	})
	if err != nil || len(batch.Results) != 3 || !slices.Equal(batch.Refresh, []string{m.Base}) {
		t.Fatalf("batch: %+v, %v", batch, err)
	}
	if len(updates) != 3 {
		t.Fatalf("progress: %+v, results: %+v", updates, batch.Results)
	}
	for i, r := range batch.Results {
		p := updates[i]
		if p.Input != r.Input || p.FPS != 30 || p.Speed != 2 || p.Seconds != 1 || *p.Fraction != 1.0/3 || *p.ETASeconds != 1 {
			t.Fatalf("progress: %+v", p)
		}
		if r.HistoryError != "" || i == 0 && (r.Status != Failed || r.Error == "") || i > 0 && (r.Status != Published || r.OutputBytes <= r.InputBytes) {
			t.Fatalf("result: %+v", r)
		}
		data, err := os.ReadFile(r.Log)
		if err != nil || !strings.Contains(string(data), `"-rc:0" "vbr" "-cq:0" "63" "-preset:0" "p7"`) || !strings.Contains(string(data), "diagnostic") {
			t.Fatalf("log: %s, %v", data, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(m.Base, "calls")); err != nil || string(data) != "probe\nprobe\nprobe\npreflight\nencode\nencode\nencode\n" {
		t.Fatalf("calls: %s %v", data, err)
	}
	history, _ := filepath.Glob(filepath.Join(m.Base, "data", "history", "*.json"))
	if len(history) != 3 {
		t.Fatalf("history: %v", history)
	}
	for _, path := range history {
		data, err := os.ReadFile(path)
		var record Result
		if err != nil || json.Unmarshal(data, &record) != nil || record.Log == "" || record.Started.IsZero() || record.Finished.Before(record.Started) {
			t.Fatalf("history: %s, %v", data, err)
		}
	}
}

func TestUnknownDurationUsesLastValidOutputTime(t *testing.T) {
	m, s := setup(t)
	t.Setenv("INPUT_DURATION", "N/A")
	t.Setenv("OUTPUT_DURATION", "2")
	plan := finalize(t, m, s, nil, "", "missing.mkv", "no-time.mkv", "short-invalid.mkv", "valid-then-na.mkv")
	var last Progress
	batch, err := RunConfirmed(t.Context(), m, plan, func(u Update) {
		if u.Stage == Encoding && u.Status == Running {
			last = u.Progress
			if u.Fraction != nil || u.ETASeconds != nil {
				t.Fatalf("unknown duration: %+v", u.Progress)
			}
		}
	})
	if err != nil || batch.Results[0].Status != Published || batch.Results[3].Status != Published {
		t.Fatalf("missing or invalid final time: %+v %v", batch, err)
	}
	if last != (Progress{}) {
		t.Fatalf("stale live metrics: %+v", last)
	}
	for _, r := range batch.Results[1:3] {
		if r.Status != Failed || r.Stage != Verifying || !strings.Contains(r.Error, "output duration") {
			t.Fatalf("accepted missing or mismatched duration: %+v", r)
		}
	}
}

func TestCancellationKeepsPublishedOutput(t *testing.T) {
	m, s := setup(t)
	t.Setenv("INPUT_DURATION", "")
	t.Setenv("OUTPUT_DURATION", "1")
	plan := finalize(t, m, s, export.Decisions{}, "", "a.mkv", "b-wait.mkv", "c.mkv")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	samePlan := plan
	batch, err := RunConfirmed(ctx, m, plan, func(p Update) {
		if p.Seconds == 0 {
			return
		}
		if p.Fraction != nil || p.ETASeconds != nil {
			t.Error("invented progress")
		}
		if strings.HasSuffix(p.Input, "wait.mkv") {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || batch.Results[0].Status != Published || batch.Results[1].Status != Canceled || batch.Results[2].Status != Pending {
		t.Fatalf("%+v %v", batch, err)
	}
	if _, err := RunConfirmed(t.Context(), m, samePlan, nil); err == nil {
		t.Fatal("reused canceled plan")
	}
	if data, err := os.ReadFile(batch.Results[0].Output); err != nil || string(data) != "result\n" {
		t.Fatalf("published output: %s %v", data, err)
	}
	history, _ := filepath.Glob(filepath.Join(m.Base, "data", "history", "*.json"))
	parts, _ := filepath.Glob(filepath.Join(m.Base, "*.partial"))
	if len(history) != 2 || len(parts) != 0 {
		t.Fatalf("history %v, partials %v", history, parts)
	}
}

func TestPublishUsesOnlyTheReviewedPath(t *testing.T) {
	for _, mode := range []string{"create collision", "number collision", "keep both", "replace", "history failure"} {
		t.Run(mode, func(t *testing.T) {
			m, s := setup(t)
			s.Export.Directory = t.TempDir()
			target := filepath.Join(s.Export.Directory, "a.av1.mp4")
			if mode != "create collision" {
				write(t, target, "old")
			}
			action := export.Replace
			if mode == "number collision" || mode == "keep both" {
				action = export.KeepBoth
				target = filepath.Join(s.Export.Directory, "a.av1 (1).mp4")
			}
			plan := finalize(t, m, s, export.Decisions{}, action, "a.mkv")
			if mode == "history failure" {
				write(t, filepath.Join(m.Base, "data", "history"), "unrelated")
			}
			collision := mode == "create collision" || mode == "number collision"
			batch, err := RunConfirmed(t.Context(), m, plan, func(p Update) {
				if p.Seconds == 0 {
					return
				}
				if collision {
					write(t, target, "late")
				}
			})
			if err != nil || len(batch.Refresh) != 0 {
				t.Fatalf("external destination: %+v %v", batch, err)
			}
			r := batch.Results[0]
			status, want := Published, "result\n"
			if collision {
				status, want = Failed, "late"
			}
			if r.Status != status || r.Output != target || (r.HistoryError != "") != (mode == "history failure") {
				t.Fatalf("result: %+v", r)
			}
			if data, err := os.ReadFile(target); err != nil || string(data) != want {
				t.Fatalf("target: %s, %v", data, err)
			}
			if parts, _ := filepath.Glob(filepath.Join(s.Export.Directory, "*.partial")); len(parts) != 0 {
				t.Fatalf("left staging files: %v", parts)
			}
			if action == export.KeepBoth {
				if data, err := os.ReadFile(filepath.Join(s.Export.Directory, "a.av1.mp4")); err != nil || string(data) != "old" {
					t.Fatalf("original target: %s, %v", data, err)
				}
			}
		})
	}
}

func TestUnsafeOverwriteKeepsOriginalAndForeignFiles(t *testing.T) {
	for _, mode := range []string{"input replaced before start", "source edit", "target edit", "symlink parent", "invalid output", "replaced stage", "swap during validation"} {
		t.Run(mode, func(t *testing.T) {
			m, s := setup(t)
			s.Export.Directory = t.TempDir()
			target := filepath.Join(s.Export.Directory, "a.av1.mp4")
			write(t, target, "old")
			plan := finalize(t, m, s, export.Decisions{}, export.Replace, "a.mkv")
			switch mode {
			case "swap during validation":
				t.Setenv("SWAP_STAGE", "yes")
			case "invalid output":
				t.Setenv("OUTPUT_DURATION", "2")
			case "input replaced before start":
				write(t, filepath.Join(m.Base, "a.mkv"), "other video")
			}
			batch, err := RunConfirmed(t.Context(), m, plan, func(p Update) {
				if p.Seconds == 0 {
					return
				}
				switch mode {
				case "input replaced before start":
					t.Error("started encoding a changed input")
				case "target edit":
					write(t, target, "edited")
				case "source edit":
					write(t, p.Input, "changed")
				case "replaced stage":
					parts, _ := filepath.Glob(filepath.Join(s.Export.Directory, "*.partial"))
					if err := os.Remove(parts[0]); err != nil {
						t.Fatal(err)
					}
					write(t, parts[0], "someone else")
				case "symlink parent":
					if err := os.Rename(s.Export.Directory, s.Export.Directory+".old"); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(s.Export.Directory+".old", s.Export.Directory); err != nil {
						t.Fatal(err)
					}
				}
			})
			if err != nil || batch.Results[0].Status != Failed {
				t.Fatalf("unsafe overwrite: %+v %v", batch, err)
			}
			want := "old"
			if mode == "target edit" {
				want = "edited"
			}
			if data, err := os.ReadFile(target); err != nil || string(data) != want {
				t.Fatalf("target: %s, %v", data, err)
			}
			parts, _ := filepath.Glob(filepath.Join(s.Export.Directory, "*.partial"))
			if mode == "replaced stage" || mode == "swap during validation" {
				if len(parts) != 1 {
					t.Fatal("deleted replacement")
				}
				if data, _ := os.ReadFile(parts[0]); string(data) != "someone else" {
					t.Fatal("modified replacement")
				}
			} else if mode != "symlink parent" && len(parts) != 0 {
				t.Fatalf("left staging files: %v", parts)
			}
		})
	}
}

func TestOverlayIsTaskLocal(t *testing.T) {
	for _, mode := range []string{"XML not selected", "missing tool", "conversion failed", "XML edited", "empty XML", "success"} {
		t.Run(mode, func(t *testing.T) {
			m, s := setup(t)
			xml := filepath.Join(m.Base, "a.xml")
			if mode == "empty XML" {
				write(t, xml, "")
			}
			if mode != "missing tool" {
				write(t, filepath.Join(m.Bin, "DanmakuFactory"), `#!/bin/sh
case "$*" in
--help) echo 'DanmakuFactory 1.70 CLI';;
*sample.ass*) echo 'Dialogue: NabeTest' >sample.ass;;
*) echo "$*" >> "$RUN_DIR/factory"
echo 'Dialogue: sample' >overlay.ass
exit "${FACTORY_FAILURE:-0}";;
esac`)
			} else {
				t.Setenv("PATH", "/usr/bin:/bin")
			}
			if mode == "conversion failed" {
				t.Setenv("FACTORY_FAILURE", "1")
			}
			names := []string{"a.mkv", "b.mkv"}
			if mode != "XML not selected" {
				names = append(names, "a.xml")
			}
			plan := finalize(t, m, s, export.Decisions{}, "", names...)
			if mode == "XML not selected" {
				write(t, xml, "changed")
			}
			batch, err := RunConfirmed(t.Context(), m, plan, func(p Update) {
				if p.Seconds == 0 {
					return
				}
				if mode == "XML edited" && filepath.Base(p.Input) == "a.mkv" {
					write(t, xml, "changed")
				}
			})
			if err != nil || batch.Results[1].Status != Published {
				t.Fatalf("unrelated task blocked: %+v, %v", batch, err)
			}
			r := batch.Results[0]
			if (r.Status == Published) != (mode == "XML not selected" || mode == "empty XML" || mode == "success") {
				t.Fatalf("%s: %+v", mode, r)
			}
			log, _ := os.ReadFile(r.Log)
			if mode == "success" && !strings.Contains(string(log), "ass=overlay.ass:fontsdir=fonts") || mode == "empty XML" && !strings.Contains(string(log), "Empty XML") {
				t.Fatalf("overlay log: %s", log)
			}
			if mode == "success" && (strings.Contains(string(log), "-preset") || strings.Contains(string(log), "-cq") || strings.Contains(string(log), "-rc:")) {
				t.Errorf("unwanted tuning: %s", log)
			}
		})
	}
}

func TestBatchLockAndHardwareFailure(t *testing.T) {
	m, s := setup(t)
	lock, err := filesystem.LockBatch(m.Temp)
	if err != nil {
		t.Fatal(err)
	}
	plan := finalize(t, m, s, export.Decisions{}, "", "a.mkv")
	if _, err := RunConfirmed(t.Context(), m, plan, nil); err == nil || !strings.Contains(err.Error(), "batch lock") {
		t.Fatalf("missing batch lock: %v", err)
	}
	lock.Close()
	t.Setenv("GPU_FAILURE", "1")
	plan = finalize(t, m, s, export.Decisions{}, "", "a.mkv")
	batch, err := RunConfirmed(t.Context(), m, plan, nil)
	if err == nil || !strings.Contains(err.Error(), "av1_nvenc") || batch.Results[0].Status != Pending {
		t.Fatalf("ignored GPU failure: %+v, %v", batch, err)
	}
}

func TestSkippedInputRedirectedDuringEncoding(t *testing.T) {
	m, s := setup(t)
	target := filepath.Join(m.Base, "a.av1.mp4")
	write(t, target, "old")
	skipped := filepath.Join(m.Base, "b.mkv")
	write(t, skipped, "skip")
	stamp, err := filesystem.ReadStamp(skipped)
	if err != nil {
		t.Fatal(err)
	}
	d := export.Decisions{{Path: skipped, Stamp: stamp}: {Decision: export.Skip}}
	plan := finalize(t, m, s, d, export.Replace, "a.mkv", "b.mkv")
	batch, err := RunConfirmed(t.Context(), m, plan, func(p Update) {
		if p.Seconds == 0 {
			return
		}
		if err := os.Remove(skipped); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, skipped); err != nil {
			t.Fatal(err)
		}
	})
	if err != nil || batch.Results[0].Status != Failed || !strings.Contains(batch.Results[0].Error, "aliases protected input") {
		t.Fatalf("skipped alias: %+v %v", batch, err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "old" {
		t.Fatalf("changed protected input: %s %v", data, err)
	}
}

func TestCancelAtPublication(t *testing.T) {
	for _, when := range []string{"before move", "after move", "target occupied"} {
		t.Run(when, func(t *testing.T) {
			m, s := setup(t)
			plan := finalize(t, m, s, nil, "", "a.mkv")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			batch, err := RunConfirmed(ctx, m, plan, func(u Update) {
				if u.Stage != Publishing {
					return
				}
				if when == "after move" {
					if u.Status == Published {
						cancel()
					}
					return
				}
				if u.Status == Running {
					if when == "target occupied" {
						write(t, u.Output, "foreign")
					}
					cancel()
				}
			})
			r := batch.Results[0]
			data, readErr := os.ReadFile(r.Output)
			switch when {
			case "before move":
				if !errors.Is(err, context.Canceled) || r.Status != Canceled || !os.IsNotExist(readErr) {
					t.Fatal(r, err, readErr)
				}
			case "after move":
				if err != nil || r.Status != Published || string(data) != "result\n" || ctx.Err() == nil {
					t.Fatal(r, err)
				}
			case "target occupied":
				if err != nil || r.Status != Failed || string(data) != "foreign" || !strings.Contains(r.Error, "changed") {
					t.Fatal(r, err)
				}
			}
		})
	}
}
