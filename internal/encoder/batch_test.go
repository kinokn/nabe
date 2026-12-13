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
printf 'out_time_us=1000000\nfps=30\nspeed=2x\nprogress=continue\n'
case "$*" in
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
*) codec=${INPUT_CODEC-h264}; duration=${INPUT_DURATION-3};;
esac
echo '{"streams":[{"index":0,"codec_type":"video","codec_name":"'"$codec"'","width":640,"height":360,"pix_fmt":"yuv420p"}],"format":{"format_name":"mp4","duration":"'"$duration"'"}}'`)
	return m, c.Settings
}

func finalize(t *testing.T, m deps.Manager, settings export.Settings, d export.Decisions, names ...string) export.Plan {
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
		if media.KindOf(path) == media.Video {
			selected[path] = stamp
		}
	}
	r := export.Request{Workspace: export.NewWorkspace([]string{m.Base}, files), Settings: settings, Selected: selected}
	preview, err := r.Preview()
	if err != nil {
		t.Fatal(err)
	}
	plan, err := r.Finalize(t.Context(), preview, d, filepath.Join(m.Bin, "ffprobe"))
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
	plan := finalize(t, m, s, export.Decisions{}, "b.mkv", "a-fail.mkv", "c.mkv")
	copy := plan.Review()
	copy.Encoding.CQ = 0
	copy.Tasks[0].Output.Path = "other"
	copy.Tasks[0].Streams[0].Codec = "hevc"
	copy.Tasks[0].Source.Streams[0].Width = 0
	var updates []Progress
	batch, err := Run(t.Context(), m, plan.Confirm(), func(p Progress) { updates = append(updates, p) })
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
		if r.HistoryError != "" || i == 0 && (r.Status != Failed || r.Error == "") || i > 0 && (r.Status != Published || r.SizeRatio() <= 1) {
			t.Fatalf("result: %+v", r)
		}
		data, err := os.ReadFile(r.Log)
		if err != nil || !strings.Contains(string(data), `"-rc:0" "vbr" "-cq:0" "63" "-preset:0" "p7"`) || !strings.Contains(string(data), "diagnostic") {
			t.Fatalf("log: %s, %v", data, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(m.Base, "calls")); err != nil || string(data) != "preflight\nencode\nencode\nencode\n" {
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
	if _, err := Run(t.Context(), m, plan.Confirm(), nil); err == nil {
		t.Fatal("reused a finished plan")
	}
}

func TestCancellationKeepsPublishedOutput(t *testing.T) {
	m, s := setup(t)
	t.Setenv("INPUT_DURATION", "")
	t.Setenv("OUTPUT_DURATION", "1")
	plan := finalize(t, m, s, export.Decisions{}, "a.mkv", "b-wait.mkv", "c.mkv")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	batch, err := Run(ctx, m, plan.Confirm(), func(p Progress) {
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
	if data, err := os.ReadFile(batch.Results[0].Output); err != nil || string(data) != "result\n" {
		t.Fatalf("published output: %s %v", data, err)
	}
	history, _ := filepath.Glob(filepath.Join(m.Base, "data", "history", "*.json"))
	parts, _ := filepath.Glob(filepath.Join(m.Base, "*.partial"))
	if len(history) != 2 || len(parts) != 0 {
		t.Fatalf("history %v, partials %v", history, parts)
	}
}

func TestPublicationBoundaries(t *testing.T) {
	for _, mode := range []string{"create collision", "number collision", "replace", "target edit", "source edit", "invalid output", "replaced stage", "swap during validation", "symlink parent", "history failure", "mapping changed"} {
		t.Run(mode, func(t *testing.T) {
			m, s := setup(t)
			s.Export.Directory = t.TempDir()
			target := filepath.Join(s.Export.Directory, "a.av1.mp4")
			d := export.Decisions{Default: export.Replace}
			if mode != "create collision" {
				write(t, target, "old")
			}
			if mode == "number collision" {
				d.Default = export.KeepBoth
			}
			plan := finalize(t, m, s, d, "a.mkv")
			switch mode {
			case "swap during validation":
				t.Setenv("SWAP_STAGE", "yes")
			case "invalid output":
				t.Setenv("OUTPUT_DURATION", "2")
			case "history failure":
				write(t, filepath.Join(m.Base, "data", "history"), "unrelated")
			case "mapping changed":
				t.Setenv("INPUT_CODEC", "hevc")
			}
			batch, err := Run(t.Context(), m, plan.Confirm(), func(p Progress) {
				switch mode {
				case "create collision":
					write(t, target, "late")
				case "number collision":
					write(t, filepath.Join(s.Export.Directory, "a.av1 (1).mp4"), "late")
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
			if err != nil || len(batch.Refresh) != 0 {
				t.Fatalf("batch %+v %v", batch, err)
			}
			r := batch.Results[0]
			want := "old"
			switch mode {
			case "create collision":
				want = "late"
			case "target edit":
				want = "edited"
			case "replace", "history failure":
				want = "result\n"
			}
			if (r.Status == Published) != (want == "result\n") || (r.HistoryError != "") != (mode == "history failure") {
				t.Fatalf("result: %+v", r)
			}
			if data, err := os.ReadFile(target); err != nil || string(data) != want {
				t.Fatalf("target: %s, %v", data, err)
			}
			if mode == "number collision" {
				if data, err := os.ReadFile(r.Output); err != nil || string(data) != "late" {
					t.Fatalf("numbered file changed: %s %v", data, err)
				}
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
	for _, mode := range []string{"disabled", "missing tool", "conversion failed", "XML edited", "empty XML", "success"} {
		t.Run(mode, func(t *testing.T) {
			m, s := setup(t)
			s.Danmaku.Enabled = mode != "disabled"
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
			plan := finalize(t, m, s, export.Decisions{}, "a.mkv", "a.xml", "b.mkv")
			if mode == "disabled" {
				write(t, xml, "changed")
			}
			batch, err := Run(t.Context(), m, plan.Confirm(), func(p Progress) {
				if mode == "XML edited" && filepath.Base(p.Input) == "a.mkv" {
					write(t, xml, "changed")
				}
			})
			if err != nil || batch.Results[1].Status != Published {
				t.Fatalf("unrelated task blocked: %+v, %v", batch, err)
			}
			r := batch.Results[0]
			if (r.Status == Published) != (mode == "disabled" || mode == "empty XML" || mode == "success") {
				t.Fatalf("%s: %+v", mode, r)
			}
			log, _ := os.ReadFile(r.Log)
			if mode == "success" && !strings.Contains(string(log), "ass=overlay.ass:fontsdir=fonts") || mode == "empty XML" && !strings.Contains(string(log), "Empty XML") {
				t.Fatalf("overlay log: %s", log)
			}
			if strings.Contains(string(log), "-preset") || strings.Contains(string(log), "-cq") || strings.Contains(string(log), "-rc:") {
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
	plan := finalize(t, m, s, export.Decisions{}, "a.mkv")
	if _, err := Run(t.Context(), m, plan.Confirm(), nil); err == nil || !strings.Contains(err.Error(), "batch lock") {
		t.Fatalf("missing batch lock: %v", err)
	}
	lock.Close()
	t.Setenv("GPU_FAILURE", "1")
	plan = finalize(t, m, s, export.Decisions{}, "a.mkv")
	batch, err := Run(t.Context(), m, plan.Confirm(), nil)
	if err == nil || !strings.Contains(err.Error(), "av1_nvenc") || batch.Results[0].Status != Pending {
		t.Fatalf("ignored GPU failure: %+v, %v", batch, err)
	}
}

func TestNumberedPublicationAndSkippedInputProtection(t *testing.T) {
	m, s := setup(t)
	target := filepath.Join(m.Base, "a.av1.mp4")
	write(t, target, "old")
	plan := finalize(t, m, s, export.Decisions{Default: export.KeepBoth}, "a.mkv")
	batch, err := Run(t.Context(), m, plan.Confirm(), nil)
	if err != nil || batch.Results[0].Status != Published || filepath.Base(batch.Results[0].Output) != "a.av1 (1).mp4" {
		t.Fatalf("numbered: %+v %v", batch, err)
	}
	skipped := filepath.Join(m.Base, "b.mkv")
	write(t, skipped, "skip")
	stamp, err := filesystem.ReadStamp(skipped)
	if err != nil {
		t.Fatal(err)
	}
	d := export.Decisions{Default: export.Replace, ByInput: map[export.Selection]export.Decision{{Path: skipped, Stamp: stamp}: export.Skip}}
	plan = finalize(t, m, s, d, "a.mkv", "b.mkv")
	if err := os.Remove(skipped); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, skipped); err != nil {
		t.Fatal(err)
	}
	batch, err = Run(t.Context(), m, plan.Confirm(), nil)
	if err != nil || batch.Results[0].Status != Failed {
		t.Fatalf("skipped alias: %+v %v", batch, err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "old" {
		t.Fatalf("changed protected input: %s %v", data, err)
	}
}
