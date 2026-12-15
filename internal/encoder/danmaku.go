package encoder

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"nabe/internal/export"
	"nabe/internal/filesystem"
	"nabe/internal/media"
)

func makeOverlay(ctx context.Context, c export.Danmaku, dir, factory, xml string, video media.Stream, log io.Writer) error {
	fonts := filepath.Join(dir, "fonts")
	if err := os.Mkdir(fonts, 0700); err != nil {
		return err
	}
	if c.FontFile != "" {
		if _, err := filesystem.ReadStamp(c.FontFile); err != nil {
			return err
		}
		data, err := os.ReadFile(c.FontFile)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(fonts, filepath.Base(c.FontFile)), data, 0600); err != nil {
			return err
		}
	}
	width, height := video.Dimensions()
	dimensions := fmt.Sprintf("%dx%d", width, height)
	fontSize := max(1, (c.FontSize*height+c.ReferenceHeight/2)/c.ReferenceHeight)
	fmt.Fprintf(log, "Frame: %s, ASS font size: %d\n", dimensions, fontSize)
	cmd := taskCommand(ctx, dir, factory, "-o", "ass", "overlay.ass", "-i", "xml", xml,
		"-r", dimensions, "-N", c.FontName, "-S", strconv.Itoa(fontSize), "--font-size-strict",
		"-O", formatNumber(c.Opacity), "--displayarea", formatNumber(c.DisplayArea), "--scrollarea", formatNumber(c.ScrollArea),
		"--scrolltime", formatNumber(c.ScrollSeconds), "-L", formatNumber(c.Outline), "-D", formatNumber(c.Shadow))
	fmt.Fprintf(log, "%q\n", cmd.Args)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	path := filepath.Join(dir, "overlay.ass")
	if _, err := filesystem.ReadStamp(path); err != nil {
		return err
	}
	ass, err := os.Open(path)
	if err != nil {
		return err
	}
	defer ass.Close()
	scan := bufio.NewScanner(ass)
	for scan.Scan() {
		if bytes.HasPrefix(scan.Bytes(), []byte("Dialogue:")) {
			return nil
		}
	}
	if err := scan.Err(); err != nil {
		return err
	}
	return errors.New("DanmakuFactory produced no ASS dialogue")
}

func formatNumber(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}
