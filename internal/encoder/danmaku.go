package encoder

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"nabe/internal/config"
	"nabe/internal/filesystem"
)

func makeOverlay(ctx context.Context, c config.Settings, dir, xml string, video Stream, log io.Writer) error {
	fonts := filepath.Join(dir, "fonts")
	if err := os.Mkdir(fonts, 0700); err != nil {
		return err
	}
	if c.FontFile != "" {
		font, err := os.Open(c.FontFile)
		if err != nil {
			return err
		}
		font.Close()
		if err := stageFont(c.FontFile, filepath.Join(fonts, filepath.Base(c.FontFile))); err != nil {
			return err
		}
	}
	dimensions := fmt.Sprintf("%dx%d", video.Width, video.Height)
	fontSize := max(1, (c.FontSize*video.Height+c.ReferenceHeight/2)/c.ReferenceHeight)
	fmt.Fprintf(log, "Frame: %s, ASS font size: %d\n", dimensions, fontSize)
	cmd := taskCommand(ctx, dir, c.Tool("DanmakuFactory"), "-o", "ass", "overlay.ass", "-i", "xml", xml,
		"-r", dimensions, "-N", c.FontName, "-S", strconv.Itoa(fontSize), "--font-size-strict",
		"-O", formatNumber(c.Opacity), "--displayarea", formatNumber(c.DisplayArea), "--scrollarea", formatNumber(c.ScrollArea),
		"--scrolltime", formatNumber(c.ScrollSeconds), "-L", formatNumber(c.Outline), "-D", formatNumber(c.Shadow))
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Run(); err != nil {
		return err
	}
	info, err := filesystem.Regular(filepath.Join(dir, "overlay.ass"))
	if err == nil && info.Size() == 0 {
		err = errors.New("DanmakuFactory produced an empty ASS file")
	}
	return err
}

func formatNumber(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}
