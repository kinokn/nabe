package encoder

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/filesystem"
	"nabe/internal/recording"
	"nabe/internal/store"
	"nabe/internal/testfixture"
)

func testBatch(t *testing.T) (config.Settings, *store.Store) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("fixture uses shell tools")
	}
	c := testfixture.Workspace(t)
	c.ResolvedTools = map[string]string{
		"ffprobe": c.Layout().Path("bin/ffprobe"), "ffmpeg": c.Layout().Path("bin/ffmpeg"),
		"DanmakuFactory": c.Layout().Path("bin/DanmakuFactory"),
	}
	testfixture.File(t, c.Tool("ffprobe"), `#!/bin/sh
printf '%s\n' '{"streams":[{"codec_type":"video","codec_name":"av1","width":1920,"height":1080}],"format":{"duration":"10","format_name":"mp4"}}'
`, 0)
	if err := os.Chmod(c.Tool("ffprobe"), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(context.Background(), c.DatabaseFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return c, db
}

func TestPublishRequiresValidatedOutput(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		redo, overwrite, invalid bool
		occupiedDuringEncode     bool
	}{
		{name: "new output"},
		{name: "invalid replacement", redo: true, overwrite: true, invalid: true},
		{name: "approved replacement", redo: true, overwrite: true},
		{name: "numbered copy", redo: true},
		{name: "name occupied during encoding", occupiedDuringEncode: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, db := testBatch(t)
			c.OverwriteOutput = tc.overwrite
			source := filepath.Join(c.Source, "房间", "clip.flv")
			dir := filepath.Join(c.Output, "房间")
			output := filepath.Join(dir, "clip.mp4")
			expectedFiles := map[string]string{}
			testfixture.File(t, source, "input", 48*time.Hour)
			request := liveRequest(t, source)
			if tc.redo {
				testfixture.File(t, output, "old output", 0)
				expectedFiles["clip.mp4"] = "old output"
				info, err := filesystem.Regular(output)
				if err != nil {
					t.Fatal(err)
				}
				request.Output = recording.File{Path: output, Info: info}
			}
			expectedDestination := output
			if tc.redo && !tc.overwrite {
				testfixture.File(t, filepath.Join(dir, "CLIP (1).MP4"), "another copy", 0)
				expectedFiles["CLIP (1).MP4"] = "another copy"
				testfixture.File(t, filepath.Join(filepath.Dir(source), "clip (2).flv"), "another recording", 48*time.Hour)
				expectedDestination = filepath.Join(dir, "clip (3).mp4")
			}
			ffmpeg := `#!/bin/sh
for output do :; done
case "$output" in *.partial.mp4) ;; *) exit 0 ;; esac
printf '%s' 'new output' > "$output"
`
			if tc.occupiedDuringEncode {
				ffmpeg += `printf '%s' 'late arrival' > "${output%/*}/clip.mp4"` + "\n"
				expectedFiles["clip.mp4"] = "late arrival"
				expectedDestination = filepath.Join(dir, "clip (1).mp4")
			}
			testfixture.File(t, c.Tool("ffmpeg"), ffmpeg, 0)
			if err := os.Chmod(c.Tool("ffmpeg"), 0700); err != nil {
				t.Fatal(err)
			}
			if tc.invalid {
				// Inspect the original and prior output normally, but return the wrong
				// dimensions for the staged replacement.
				testfixture.File(t, c.Tool("ffprobe"), `#!/bin/sh
for path do :; done
case "$path" in *.partial.mp4) width=1280 ;; *) width=1920 ;; esac
printf '{"streams":[{"codec_type":"video","codec_name":"av1","width":%s,"height":1080}],"format":{"duration":"10","format_name":"mp4"}}\n' "$width"
`, 0)
			}
			var finished Event
			result := RunBatch(context.Background(), c, db, []Request{request}, func(event Event) {
				if event.Kind == TaskFinished {
					finished = event
				}
			})
			if result.HistoryErr != nil {
				t.Fatal(result.HistoryErr)
			}
			if tc.invalid {
				if result.Err != ErrTaskFailures || finished.Status != "failed" || finished.Output != "" || finished.OutputSize != 0 {
					t.Fatalf("invalid output reported as published: %+v, %+v", finished, result)
				}
				tasks, err := db.History(context.Background(), store.Roots{Source: c.Source, Output: c.Output}, "房间/clip.flv")
				if err != nil || len(tasks) != 1 || !strings.Contains(tasks[0].Error, "dimensions validation") {
					t.Fatalf("missing failed validation history: %+v, %v", tasks, err)
				}
			} else {
				if result.Err != nil || finished.Output != expectedDestination || finished.OutputSize != int64(len("new output")) {
					t.Fatalf("publication failed: %+v, %+v; want %q", finished, result, expectedDestination)
				}
				expectedFiles[filepath.Base(finished.Output)] = "new output"
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != len(expectedFiles) {
				t.Fatalf("publication left unexpected paths: %v %v", entries, err)
			}
			for file, want := range expectedFiles {
				if actual, err := os.ReadFile(filepath.Join(dir, file)); err != nil || string(actual) != want {
					t.Errorf("%s contents = %q, %v; want %q", file, actual, err, want)
				}
			}
		})
	}
}

func TestBatchPersistsAttemptsAfterPreflightAndEncodingFailures(t *testing.T) {
	c, db := testBatch(t)
	source := filepath.Join(c.Source, "a.flv")
	testfixture.File(t, source, "input", 48*time.Hour)
	preflight := `#!/bin/sh
printf '%s\n' 'no GPU' >&2
exit 1
`
	testfixture.File(t, c.Tool("ffmpeg"), preflight, 0)
	if err := os.Chmod(c.Tool("ffmpeg"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	requests := []Request{liveRequest(t, source)}
	result := RunBatch(ctx, c, db, requests, nil)
	if result.Err == nil || !strings.Contains(result.Err.Error(), "NVENC") || result.HistoryErr != nil {
		t.Fatalf("unexpected preflight result: %v %v", result.Err, result.HistoryErr)
	}
	encodeFailure := `#!/bin/sh
for arg do
  case "$arg" in
    *.partial.mp4) printf '%s\n' 'intentional encode failure' >&2; exit 1 ;;
  esac
done
`
	testfixture.File(t, c.Tool("ffmpeg"), encodeFailure, 0)
	result = RunBatch(ctx, c, db, requests, nil)
	if result.Err != ErrTaskFailures || result.HistoryErr != nil {
		t.Fatalf("unexpected encoding result: %v %v", result.Err, result.HistoryErr)
	}
	tasks, err := db.History(ctx, store.Roots{Source: c.Source, Output: c.Output}, "a.flv")
	if err != nil || len(tasks) != 2 || tasks[0].Status != "failed" || !strings.Contains(tasks[0].Error, "intentional encode failure") ||
		!strings.Contains(tasks[0].Parameters, "av1_nvenc") || tasks[0].Started == 0 || tasks[0].End == 0 ||
		tasks[1].Status != "failed" || tasks[1].Started != 0 || !strings.Contains(tasks[1].Error, "NVENC") {
		t.Fatalf("unexpected task history: %+v %v", tasks, err)
	}
}

func TestBatchComposesDanmakuAndReportsProgress(t *testing.T) {
	c, db := testBatch(t)
	c.FontFile = filepath.Join(c.Base, "fonts", "demo.ttf")
	c.FontName, c.FontSize, c.ReferenceHeight = "Demo", 24, 720
	c.Opacity, c.DisplayArea, c.ScrollArea, c.ScrollSeconds = 200, 0.35, 0.4, 12.5
	c.Outline, c.Shadow = 2, 0.5
	source := filepath.Join(c.Source, "clip.flv")
	xml := filepath.Join(c.Source, "clip.xml")
	testfixture.File(t, source, "video", 48*time.Hour)
	testfixture.File(t, xml, "comments", 48*time.Hour)
	testfixture.File(t, c.FontFile, "synthetic font", 0)
	executable(t, c.Tool("DanmakuFactory"), `#!/bin/sh
test -r fonts/demo.ttf || exit 7
printf '%s\n' "$*"
printf '%s\n' 'synthetic ASS' > overlay.ass
`)
	executable(t, c.Tool("ffmpeg"), `#!/bin/sh
for output do :; done
case "$output" in *.partial.mp4) ;; *) exit 0 ;; esac
test -s overlay.ass || exit 8
printf '%s\n' 'fps=60.5' 'speed=1.25x' 'out_time_us=2000000' 'progress=end'
printf '%s' 'encoded' > "$output"
`)
	var progress, finished Event
	result := RunBatch(context.Background(), c, db, []Request{liveRequest(t, source)}, func(event Event) {
		switch event.Kind {
		case TaskProgress:
			progress = event
		case TaskFinished:
			finished = event
		}
	})
	if result.Err != nil || result.HistoryErr != nil || finished.Status != "done" || finished.OutputSize != 7 {
		t.Fatalf("danmaku batch: result %+v, event %+v", result, finished)
	}
	if progress.Path != source || progress.FPS != 60.5 || progress.Speed != 1.25 || progress.Seconds != 2 {
		t.Fatalf("unexpected progress: %+v", progress)
	}
	tasks, err := db.History(context.Background(), store.Roots{Source: c.Source, Output: c.Output}, "clip.flv")
	if err != nil || len(tasks) != 1 || !strings.Contains(tasks[0].Parameters, "ass=overlay.ass:fontsdir=fonts") {
		t.Fatalf("missing filter in recorded parameters: %+v, %v", tasks, err)
	}
	log, err := os.ReadFile(tasks[0].Log)
	for _, option := range []string{"-N Demo -S 36", "-O 200 --displayarea 0.35 --scrollarea 0.4", "--scrolltime 12.5 -L 2 -D 0.5"} {
		if err != nil || !strings.Contains(string(log), option) {
			t.Fatalf("missing DanmakuFactory option %q: %s, %v", option, log, err)
		}
	}
}

func TestBatchRejectsChangedInputsAndReplacedStage(t *testing.T) {
	for _, replaceStage := range []bool{false, true} {
		name := "recording or XML changed since confirmation"
		if replaceStage {
			name = "staged output was replaced"
		}
		t.Run(name, func(t *testing.T) {
			c, db := testBatch(t)
			source := filepath.Join(c.Source, "clip.flv")
			xml := filepath.Join(c.Source, "clip.xml")
			testfixture.File(t, source, "video", 48*time.Hour)
			info, err := filesystem.Regular(source)
			if err != nil {
				t.Fatal(err)
			}
			request := Request{Path: source, SourceInfo: info}
			if !replaceStage {
				testfixture.File(t, xml, "late comments", 48*time.Hour)
			}
			executable(t, c.Tool("ffmpeg"), `#!/bin/sh
for output do :; done
case "$output" in *.partial.mp4) ;; *) exit 0 ;; esac
mv "$output" "$output.saved"
printf '%s' 'replacement' > "$output"
`)
			result := RunBatch(context.Background(), c, db, []Request{request}, nil)
			if result.Err != ErrTaskFailures || result.HistoryErr != nil {
				t.Fatalf("unexpected batch result: %+v", result)
			}
			tasks, err := db.History(context.Background(), store.Roots{Source: c.Source, Output: c.Output}, "clip.flv")
			if err != nil || len(tasks) != 1 || !strings.Contains(tasks[0].Error, name) {
				t.Fatalf("missing safety failure in task history: %+v, %v", tasks, err)
			}
			output, err := c.OutputPath(source)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(output); !os.IsNotExist(err) {
				t.Fatalf("unsafe output was published: %v", err)
			}
			if replaceStage {
				stages, err := filepath.Glob(filepath.Join(c.Output, "*.partial.mp4"))
				if err != nil || len(stages) != 1 {
					t.Fatalf("replacement stage was removed: %v, %v", stages, err)
				}
			}
		})
	}
}

func TestBatchCancellationFinishesPendingTasks(t *testing.T) {
	for _, count := range []int{1, 2} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			c, db := testBatch(t)
			executable(t, c.Tool("ffmpeg"), "#!/bin/sh\nexit 0\n")
			var requests []Request
			for i := 0; i < count; i++ {
				path := filepath.Join(c.Source, fmt.Sprintf("%d.flv", i))
				testfixture.File(t, path, "video", 48*time.Hour)
				requests = append(requests, liveRequest(t, path))
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			result := RunBatch(ctx, c, db, requests, func(event Event) {
				if event.Kind == TaskStarted {
					cancel()
				}
			})
			if result.Err != context.Canceled || result.HistoryErr != nil {
				t.Fatalf("cancellation result: %+v", result)
			}
			tasks, err := db.Latest(context.Background(), store.Roots{Source: c.Source, Output: c.Output})
			if err != nil || len(tasks) != count {
				t.Fatalf("history: %+v %v", tasks, err)
			}
			for _, task := range tasks {
				if task.Status != "interrupted" || (task.Path == "1.flv" && task.Started != 0) {
					t.Fatalf("cancellation did not finish pending task: %+v", task)
				}
			}
		})
	}
}

func executable(t *testing.T, path, script string) {
	t.Helper()
	testfixture.File(t, path, script, 0)
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
}

func liveRequest(t *testing.T, path string) Request {
	t.Helper()
	video, err := filesystem.Regular(path)
	if err != nil {
		t.Fatal(err)
	}
	xml, err := filesystem.OptionalFile(filesystem.Stem(path) + ".xml")
	if err != nil {
		t.Fatal(err)
	}
	return Request{Path: path, SourceInfo: video, DanmakuInfo: xml}
}

func TestBatchUsesEncoderDefaultsWithDanmakuDisabled(t *testing.T) {
	for _, codec := range deps.VideoCodecs() {
		t.Run(string(codec), func(t *testing.T) {
			c, db := testBatch(t)
			c.Codec, c.Danmaku = codec, false
			delete(c.ResolvedTools, "DanmakuFactory")
			source := filepath.Join(c.Source, "clip.flv")
			testfixture.File(t, source, "original", 48*time.Hour)
			// A recent XML must be ignored completely when compositing is disabled.
			testfixture.File(t, filesystem.Stem(source)+".xml", "recent comments", 0)
			probe := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' '{"streams":[{"codec_type":"video","codec_name":"%s","width":1920,"height":1080},{"codec_type":"audio","codec_name":"aac"}],"format":{"duration":"10","format_name":"mp4"}}'
`, codec)
			executable(t, c.Tool("ffprobe"), probe)
			executable(t, c.Tool("ffmpeg"), `#!/bin/sh
for output do :; done
case "$output" in *.partial.mp4) ;; *) exit 0 ;; esac
printf '%s' 'encoded' > "$output"
`)
			result := RunBatch(context.Background(), c, db, []Request{liveRequest(t, source)}, nil)
			if result.Err != nil || result.HistoryErr != nil {
				t.Fatalf("batch: %+v", result)
			}
			tasks, err := db.Latest(context.Background(), store.Roots{Source: c.Source, Output: c.Output})
			if err != nil || len(tasks) != 1 {
				t.Fatalf("history: %+v %v", tasks, err)
			}
			var used parameters
			if err := json.Unmarshal([]byte(tasks[0].Parameters), &used); err != nil {
				t.Fatal(err)
			}
			codecFlag := slices.Index(used.FFmpeg, "-c:v")
			if used.Encoder != codec.Encoder() || codecFlag < 0 || codecFlag+1 == len(used.FFmpeg) || used.FFmpeg[codecFlag+1] != codec.Encoder() {
				t.Fatalf("unexpected encoder parameters: %+v", used)
			}
			for _, option := range []string{"-cq", "-rc", "-b:v", "-pix_fmt", "-fps_mode", "-c:a", "-b:a", "-movflags", "-vf"} {
				if slices.Contains(used.FFmpeg, option) {
					t.Errorf("unexpected override %s in %v", option, used.FFmpeg)
				}
			}
			if used.Danmaku || tasks[0].Status != "done" {
				t.Fatalf("unexpected result: %+v", tasks[0])
			}
		})
	}
}

func TestBatchRejectsDurationAndAudioMismatch(t *testing.T) {
	for _, fixture := range []struct{ duration, audio, problem string }{
		{"2", `,{"codec_type":"audio","codec_name":"aac"}`, "duration"},
		{"10", "", "stream counts"},
	} {
		t.Run(fixture.problem, func(t *testing.T) {
			c, db := testBatch(t)
			source := filepath.Join(c.Source, "clip.flv")
			testfixture.File(t, source, "original", 48*time.Hour)
			executable(t, c.Tool("ffmpeg"), `#!/bin/sh
for output do :; done
case "$output" in *.partial.mp4) printf '%s' 'encoded' > "$output" ;; esac
`)
			executable(t, c.Tool("ffprobe"), fmt.Sprintf(`#!/bin/sh
for path do :; done
case "$path" in
*.partial.mp4) duration=%s; audio='%s' ;;
*) duration=10; audio=',{"codec_type":"audio","codec_name":"aac"}' ;;
esac
printf '{"streams":[{"codec_type":"video","codec_name":"av1","width":1920,"height":1080}%%s],"format":{"duration":"%%s","format_name":"mp4"}}\n' "$audio" "$duration"
`, fixture.duration, fixture.audio))
			result := RunBatch(context.Background(), c, db, []Request{liveRequest(t, source)}, nil)
			if result.Err != ErrTaskFailures {
				t.Fatalf("batch result: %+v", result)
			}
			tasks, err := db.Latest(context.Background(), store.Roots{Source: c.Source, Output: c.Output})
			if err != nil || len(tasks) != 1 || !strings.Contains(tasks[0].Error, fixture.problem) {
				t.Fatalf("missing validation error: %+v %v", tasks, err)
			}
			output, err := c.OutputPath(source)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(output); !os.IsNotExist(err) {
				t.Fatalf("invalid output published: %v", err)
			}
		})
	}
}
