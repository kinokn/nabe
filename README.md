# Nabe

Nabe 是一款用键盘操作的终端视频工具。把几个目录放进同一棵文件树，就能跨目录搜索视频和 XML，查看文件属性、视频编码和音轨。

**v0.2.0 正在开发中。** 当前界面只读，不能执行压制、导出或删除。批量压制、可选弹幕合成和文件清理的进度见[路线图](https://github.com/kinokn/nabe/blob/main/docs/roadmap.md)。

## 启动

便携包适用于 Linux amd64 和 WSL2。请从 [GitHub Releases](https://github.com/kinokn/nabe/releases) 下载归档和同名的 `.sha256` 文件，放进一个空目录。将示例中的文件名换成实际下载的名称。已发布版本的功能以包内说明为准。

```sh
archive=nabe-v0.2.0-linux-amd64.tar.gz
sha256sum -c "$archive.sha256" && tar -xzf "$archive" && ./nabe/nabe
```

应用目录需要可写、可执行。首次启动会在其中创建 `conf/nabe.toml`，相对路径以应用目录为准。

## 浏览文件

1. 按 `d` 添加工作目录。用方向键浏览，或按 `p` 输入路径。选中「选定当前目录」后，在设置中选择「保存设置」。按 `s` 可再次打开设置，切换语言或用 Del 移除目录。移除只解除注册，原文件保留。
2. 用方向键或 `h/j/k/l` 移动。按 Enter 展开目录或查看文件详情，Tab 切换面板。按 `/` 搜索路径，多个词用空格隔开。
3. 按 `r` 刷新空闲目录。Esc 可清除搜索、返回文件树，或在树中取消扫描。按 `?` 查看帮助，按 `q` 退出。

没有 ffprobe 也能浏览文件。要读取媒体信息，可从设置打开工具向导，或在应用目录运行 `./nabe setup`。运行 `./nabe --help` 查看命令行选项。

## 缓存与设置

启动时先显示缓存，再后台扫描。「未确认」表示本轮尚未核实文件版本，目录离线时仍能查看上次的记录。同一索引只能由一个实例使用。默认索引为 `data/nabe-index.db`，遇到不兼容的旧库时，请将 `database_file` 指向新路径，保留原库。

旧开发版的 `export.codec` 或顶层 `target_codec` 请改为 `[encoding]` 下的 `codec`。`export.name` 现在只写文件名主体，请去掉原模板末尾的 `.mp4`，扩展名由 `export.container` 自动追加。自定义主题请移除未使用的 `pending` 和 `error` 颜色键。

设置没有变化时，选择保存会直接关闭对话框。有改动时，保存会重写 TOML 排版和注释。若在外部编辑了配置，请重启后再保存。

[开发与测试](https://github.com/kinokn/nabe/blob/main/docs/development.md) · [第三方声明](licenses/THIRD_PARTY_NOTICES.md)
