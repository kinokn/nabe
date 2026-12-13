package deps

import (
	"encoding/json"
	"fmt"
	"path"
	"runtime"
	"strings"

	thirdparty "nabe/third_party"
)

const (
	FFmpeg  = "ffmpeg"
	FFprobe = "ffprobe"
	Danmaku = "DanmakuFactory"
)

var Names = [3]string{FFmpeg, FFprobe, Danmaku}

type Asset struct {
	Name, Version, Platform, License string
	Source, URL, Accept              string
	FallbackURL                      string `json:"fallback_url"`
	SHA256, Archive                  string
	Bytes                            int64
	Files                            []Member
}

type Member struct {
	Name, Member, SHA256 string
	Bytes                int64
}

func Assets() []Asset {
	var manifest struct{ Assets []Asset }
	if err := json.Unmarshal(thirdparty.Lock, &manifest); err != nil {
		panic(err)
	}
	var assets []Asset
	for _, asset := range manifest.Assets {
		if asset.Platform == runtime.GOOS+"/"+runtime.GOARCH {
			assets = append(assets, asset)
		}
	}
	return assets
}

func (a Asset) ManualCommands(target string) []string {
	filename := quote(a.Name + "." + a.Archive)
	args := ""
	if a.Accept != "" {
		args = " -H " + quote("Accept: "+a.Accept)
	}
	download := "curl -fL" + args + " " + quote(a.URL) + " -o " + filename
	if a.FallbackURL != "" {
		// curl -f alone treats a successful metadata response as an archive.
		download = "if ! mime=$(" + download + " -w '%{content_type}') || printf '%s' \"$mime\" | grep -qi json; then\n" +
			"  curl -fL " + quote(a.FallbackURL) + " -o " + filename + "\nfi"
	}
	var members, targets []string
	target = quote(target)
	for _, file := range a.Files {
		members = append(members, quote(file.Member))
		targets = append(targets, target+"/"+quote(file.Name))
	}
	extract := "tar -xJf "
	if a.Archive == "tar.gz" {
		extract = "tar -xzf "
	}
	return []string{
		download + " &&",
		fmt.Sprintf("printf '%%s  %%s\\n' %s %s | sha256sum -c - &&", quote(a.SHA256), filename),
		"mkdir -p -- " + target + " &&",
		extract + filename + " -C " + target + " --strip-components=" + fmt.Sprint(strings.Count(path.Clean(a.Files[0].Member), "/")) + " -- " + strings.Join(members, " ") + " &&",
		"chmod +x -- " + strings.Join(targets, " "),
	}
}

func quote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
