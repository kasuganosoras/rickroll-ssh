# Rickroll SSH

一个用 Go 写的“假 SSH 服务器”。

用 `root` / `Aa123456` 登录后，你会看到一个很像生产环境 Ubuntu 主机的 MOTD 和 zsh 提示符。无论你输入什么命令，它都会在终端里播放 **Rick Astley - Never Gonna Give You Up** 的彩色字符画——时长、节奏与原视频一致。

> 这不是一个真实的 shell。命令不会执行，只会触发整活。

![假 zsh 与终端字符画](docs/preview.png)

## 特性

- 纯 Go SSH 服务端，支持密码和**任意 SSH 公钥**登录，默认用户 `root` / 密码 `Aa123456`
- 仿 Ubuntu MOTD、系统负载、内存、更新提示、Last login
- 仿 zsh 提示符：`root@prod-db-01:~#`
- 除退出类命令外，任何命令都会被拦截并播放字符画
- `exit` / `logout` / `quit` / `poweroff` / `halt` / `reboot` / `shutdown` 直接断开连接
- 5 档分辨率（60×34 → 160×90），按终端尺寸自动选档；窗口缩放时实时切换
- 内嵌 LRC 歌词，按视频时间轴同步；当前行高亮、下一行预告
- 用 `▀` 半块字符渲染，小终端自动降采样，大终端使用更高清的内嵌帧
- xterm-256 色，12.5 fps，总时长 **3:33.04**，与源视频一致
- 播放中按 `q` 或 `Ctrl+C` 可跳过，播放结束后回到假 shell
- 窗口太小时自动等比缩放；窗口变大也不会浪费像素
- 记录成功认证且触发过播放的访客 IP、连接时长和播放次数，可用 `./rickroll view` 查看
- 首次启动自动生成并持久化 Ed25519 SSH 主机密钥
- 动画帧内嵌进二进制；运行时不依赖 ffmpeg、视频文件或网络

## 快速开始

要求：Go 1.24+。只有重新生成动画时才需要 ffmpeg。

```bash
cd /home/akkariin/PrivateProject/rickroll

# 构建
make            # 或 go build -o rickroll ./cmd/rickroll

# 启动（默认 0.0.0.0:2222）
./rickroll
```

另开一个终端：

```bash
ssh -p 2222 root@127.0.0.1
# 密码：Aa123456
```

登录后随便敲一个命令：

```text
root@prod-db-01:~# whoami
```

然后，Rick 就来了。

## 配置

配置在 [`config.yaml`](config.yaml)，改完重启进程生效：

```yaml
server:
  listen: "0.0.0.0:2222"
  host_key: "data/host_key"
  ssh_banner: "SSH-2.0-OpenSSH_9.6p1 Ubuntu-3ubuntu13.5"

auth:
  username: "root"
  password: "Aa123456"
  # 接受任意 SSH 公钥，但仍然只允许上面的用户名。
  accept_any_key: true
  max_attempts: 6

shell:
  hostname: "prod-db-01"
  os: "Ubuntu 24.04.2 LTS"
  kernel: "6.8.0-60-generic"
  last_login_from: "10.10.14.37"

playback:
  speed: 1.0   # 1.0 保持原视频节奏，一般不要改

stats:
  # 成功认证且至少触发过一次播放的连接才会写入。
  # 设为空字符串可关闭统计。
  file: "data/visitors.jsonl"
```

命令行也可以覆盖监听地址：

```bash
./rickroll -listen 127.0.0.1:2222
./rickroll -config /path/to/config.yaml
```

其他参数：

```bash
./rickroll -version
./rickroll -debug
```

## 操作

| 输入 | 效果 |
| --- | --- |
| 任意非空命令 + 回车 | 开始 Rick Roll |
| `exit` / `logout` / `quit` / `poweroff` / `halt` / `reboot` / `shutdown` | 直接断开连接 |
| 播放中按 `q` / `Ctrl+C` | 跳过播放，回到提示符 |
| `Ctrl+C` | 取消当前输入 |
| `Ctrl+D`（空行） | 退出登录 |
| `Ctrl+L` / `Ctrl+U` / `Ctrl+W` | 清屏 / 清行 / 删词 |
| 方向键 | 忽略（假 shell 不处理光标移动） |

## 分辨率自动切换

内嵌了 5 档分辨率，播放器会选择“能完整放进当前终端”的最大一档：

| 档位 | 终端至少需要 | 典型场景 |
| --- | --- | --- |
| 60×34 | 60×17 | 小窗口、分屏 |
| 78×44 | 78×22 | 经典 80×24 |
| 100×56 | 100×28 | 中等窗口 |
| 120×68 | 120×34 | 宽终端 |
| 160×90 | 160×45 | 大屏 / 全屏 |

如果终端比最小档还小，会把 60×34 等比缩放；比最大档还大时保持 160×90 居中，不做无意义的放大。播放中调整窗口大小，下一帧会自动重新选档。

160×45 终端下的 160×90 档位：

![160×90 档位](docs/preview-large.png)

## 歌词

歌词在 [`internal/player/lyrics.lrc`](internal/player/lyrics.lrc)，随二进制一起嵌入。格式就是标准 LRC：

```text
[00:19.73]We're no strangers to love
[00:23.66]You know the rules and so do I
[00:35.88]
```

- 当前行用粗体白字显示，下一行用暗色预告
- 只有时间戳、没有文字的行会清空歌词（间奏/停顿）
- 歌词按**源视频时间轴**查找，所以 `playback.speed` 改成 2.0 时歌词也会跟着加速，不会失同步
- 播放器优先在画面下方预留 2 行；终端高度不够时改为覆盖在画面最底部 2 行，不牺牲分辨率档位
- 修改后重新 `make build` 即可，不需要重新生成视频资源

## 访客统计

只有**成功 SSH 认证且至少触发过一次 Rickroll 播放**的连接才会写入统计；失败的密码/密钥尝试、只看一眼就 `exit` 的连接不会计入。

每条记录包含：

- `ip`：访客 IP（不含临时端口）
- `user`：成功认证的用户名
- `started` / `ended`：连接建立和断开时间
- `duration_ms`：整个 SSH 连接时长
- `playbacks`：本次连接触发播放的次数

统计文件默认是 `data/visitors.jsonl`（也可在 `stats.file` 修改，设为空字符串关闭）。服务运行在服务器上时，通过**真实管理 SSH**登录后查看：

```bash
cd /data/project/rickroll
./rickroll view
```

常用参数：

```bash
./rickroll view -limit 50
./rickroll view -config /data/project/rickroll/config.yaml
```

输出包含被 Rickroll 的成功连接数、独立 IP、总/平均连接时长、播放次数、最近访客和按 IP 汇总。

## 终端要求

- 支持 UTF-8、ANSI 256 色和 `▀`（Upper Half Block）的终端即可
- 推荐至少 `80×24`；小一些也能播放，会自动降采样
- 声音不会通过 SSH 传过去，这是纯字符画版本

## 重新生成字符画

仓库里已经包含全部 5 档资源（`internal/player/assets/rickroll-<宽>x<高>.rkf.gz`），所以直接构建即可。如果需要从 `rickroll.mp4` 全部重新生成：

```bash
make asset
```

它会依次生成 60×34、78×44、100×56、120×68、160×90 五档。单档手动生成示例：

```bash
go run ./tools/genasset -video rickroll.mp4 -width 120 -height 68 \
  -fps-num 25 -fps-den 2 \
  -out internal/player/assets/rickroll-120x68.rkf.gz
```

生成器也支持从 stdin 读取：`... | go run ./tools/genasset -in - ...`。

生成逻辑：

1. ffmpeg 将视频缩放到对应档位（如 60×34 / 160×90），抽成 12.5 fps 的 rgb24 帧
2. Go 工具把每个像素量化到 xterm-256 调色板
3. 写入 24 字节头（尺寸、帧率、帧数、时长），gzip 压缩后 `go:embed`

当前资源：每档都是 2663 帧、12.5 fps、213.04 秒；五档合计压缩后约 21.3 MiB（嵌入二进制），运行时解码后约 85 MiB。

## 项目结构

```text
cmd/rickroll/          程序入口、flag、日志、优雅退出
internal/config/       YAML 配置加载与校验
internal/video/        .rkf 帧格式（头部 / 帧 / gzip）
internal/player/       ANSI 渲染、歌词、时间轴、终端缩放、播放控制
internal/player/assets/内嵌多分辨率字符画资源
internal/player/lyrics.lrc  LRC 歌词时间轴
internal/stats/       访客记录持久化（JSONL）和读取
internal/sshserver/    SSH 认证、PTY、假 zsh、命令拦截
tools/genasset/        mp4/rgb24 → 256 色帧资源生成器
```

## 测试

```bash
make test
make vet
```

测试覆盖配置、帧格式、LRC 解析与时间轴、歌词渲染、分辨率选档/缩放、任意公钥认证、exec 请求、退出命令、访客统计，以及完整的 SSH 密码/密钥登录 → PTY → 假 shell → 输入命令 → 播放 → 窗口放大触发换档 → 按 `q` 返回提示符 → `exit` / `Ctrl+D` 退出的链路。

## 注意

- 默认监听 `0.0.0.0:2222`，默认密码是公开的，并且默认接受任意 SSH 公钥。**不要把它当作真的 SSH 服务，也不要在公网暴露后忘记这一点。**
- 它不会执行任何命令，不是蜜罐，也不采集凭据；但播放会占用连接带宽，公开部署前请自行加防火墙/限速。
- `rickroll.mp4` 仅用于生成资源；运行时不读取它。
- 请仅将此项目用于朋友间玩笑和本地演示，并遵守视频素材的版权要求。
