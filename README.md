# CFST v4.1.0 · 为 GoWay 选择 Cloudflare IP

v4.1.0 提供本机 Web 控制台和命令行两种入口，沿用 v3 的本机配置、密钥文件和测速结果格式。[下载 v4.1.0（Windows / Linux x64）](https://github.com/CFM503/CFST/releases/tag/v4.1.0) · [v3 的旧版边缘测速与 daemon](https://github.com/CFM503/CFST/blob/v3.0.0/docs/legacy.md)

CFST 用真实 GoWay 客户端比较候选 IP。它固定协议、端口、路径、Host、密钥和下载源，只替换 Cloudflare 入口。结果包括可以直接填回 GoWay 的连接参数、排名表和逐轮记录。程序不会改写正在运行的代理。

## Windows 快速开始

需要 Go 1.21 或更高版本来编译 CFST。已有可执行文件时可跳过编译。实测需要支持 `-up`、`-fakehost`、`-mux-sessions` 和本机 SOCKS5 代理的 [GoWay 客户端](https://github.com/CFM503/way)。

```powershell
go build -trimpath -o .\CFST-windows-amd64.exe .
```

在运行目录创建 `.cfst.local.json`，把示例 IP、域名、路径替换成自己的连接配置。端口写在 `up` 中，路径留空按 GoWay 的默认值 `/` 处理。

```json
{
  "up": "ws://192.0.2.10:2052",
  "fakehost": "gateway.example.com",
  "binary": "D:/tools/goway-windows-amd64.exe"
}
```

将 GoWay 的密钥保存为同目录的 `.cfst.key`，使用单行 UTF-8 文本。也可以用 `-key-file` 或环境变量 `CFST_GOWAY_KEY`，优先级依次为指定文件、环境变量、默认文件。使用 AEAD 时增加 JSON 字段 `"cipher": "aead"`。只有明确允许无密钥的服务端才适合指定 `-open`。

```powershell
# 默认优选
.\CFST-windows-amd64.exe

# 仅验证当前 IP 的 WebSocket 升级，不启动 GoWay，不需要密钥
.\CFST-windows-amd64.exe check -max 1

# 只测当前 IP 的实际下载，预热 2 秒后测 5 秒
.\CFST-windows-amd64.exe pick -max 1 -dt 5 -rounds 1

# 指定一小批 IP 逐个深测，保留原 IP，最多 8 个
.\CFST-windows-amd64.exe pick -f shortlist.txt -max 8 -top 8

# 查看所有选项
.\CFST-windows-amd64.exe pick -h
```

无参数启动时优先读取可执行文件旁的配置和密钥，其他情况下从当前工作目录读取。两者均已加入 Git 忽略。只在可信目录运行，确认 `binary` 指向自己的客户端。当前 GoWay 通过子进程参数 `-k` 接收密钥，本机有进程查看权限的用户可能看到它。CFST 不在结果或控制台中输出密钥。

可在 JSON 中增加 `"compare": "192.0.2.11"`，将上次表现好的 IP 固定加入候选。它通过握手后会优先进入快测，仍须按相同标准参加排名。指定 `-f` 或 `-max 1` 时忽略它。

## Web 控制台

在存放 `.cfst.local.json` 的目录启动控制台，然后打开 [http://127.0.0.1:9198/](http://127.0.0.1:9198/)。

```powershell
.\CFST-windows-amd64.exe web
```

也可以使用 `-web`。控制台仅监听本机回环地址。端口占用时可运行 `web -port 9200`，程序会拒绝使用 9192 和 9195。

- **测速概览**显示最近一次完整排名和各次传输均速。点击「开始测速」后可查看握手、快测、扩探和深测进度。实时曲线保留最近 300 个隧道速率采样点，包含预热和协议开销。排名使用接收端有效吞吐量。
- **参数设置**可调整上游地址、Host、对照 IP、筛选数量、时长、并发和历史复测。保存后在当前浏览器的下一次测速生效。GoWay 程序路径、加密方式和 VPS 测速服务 `origin` 从本机配置读取，密钥由本机进程读取。
- **历史排名**读取 `cfst-results` 中最近 60 个有完整排名的 v3、v4 批次。每行的「复制参数」使用对应批次的协议、端口、路径和 Host，只复制 `-up` 和 `-fakehost`。缺少有效 `best.txt` 时仍可查看排名。
- 同一个控制台一次运行一个任务。刷新或关闭页面后，测速会继续。重新打开可查看进度，点击「停止测速」可取消任务。在启动窗口按 Ctrl+C 可退出控制台。

## 测试的路径

| 模式 | 数据路径 | 用途 |
| --- | --- | --- |
| 默认 `pick` | 本机 ↔ 选定 Cloudflare IP ↔ GoWay VPS ↔ 外部 HTTPS 文件 | 无需部署，测单流下载，结果会受 VPS 出口及下载源影响 |
| `pick -origin IP:端口` | 本机 ↔ 选定 Cloudflare IP ↔ GoWay VPS 上的 CFST | 分离外部下载源影响，支持上行、下行和双向排名 |
| `check` | 本机 → 选定 Cloudflare IP → WS/WSS 升级 | 检查握手、机房与耗时，未验证 GoWay 认证或吞吐 |
| `report` | 仅访问本地测量文件 | 从 v3 或 v4 已完成的批次生成离线 HTML 报告 |

默认外部文件为 `https://proof.ovh.net/files/1Gb.dat`，可用 `-url` 换成稳定的大型 HTTPS 二进制文件。整批使用同一来源。请求通过 GoWay 内的 SOCKS5 发送，远端解析域名。测速拒绝重定向、错误页、压缩响应和提前结束的下载。遇到 HTTP 429 会等待后重试同一 IP，持续限流则停止排名。文件提前下完可换更大文件或缩短 `-dt`。

### 在 VPS 本机测双向吞吐

将同一项目编译为 VPS 系统与架构对应的程序。例如在 Windows PowerShell 中为 Linux x86-64 交叉编译。

```powershell
$env:GOOS = "linux"
$env:GOARCH = "amd64"
$env:CGO_ENABLED = "0"
go build -trimpath -ldflags="-s -w" -o .\dist\cfst-linux-amd64 .
```

若 VPS 网卡直接持有公网 IPv4，可将测速服务绑定在这张网卡的地址。下例用文档地址代替它。请保留防火墙对外部访问的限制，服务自身也只接受来源为本机的连接。

```sh
chmod +x ./cfst-linux-amd64
./cfst-linux-amd64 serve -listen 192.0.2.20:18443
```

在本机运行以下命令，或把 `"origin": "192.0.2.20:18443"` 写入本机 JSON，之后无参数启动即使用该目标。

```powershell
.\CFST-windows-amd64.exe pick -origin 192.0.2.20:18443 -mode both
```

`serve` 默认只监听 `127.0.0.1:18443`。如果 GoWay 服务端已允许本机目标，客户端可用 `-origin 127.0.0.1:18443`。GoWay 服务端默认拦截回环和局域网请求。CFST 不修改服务端的访问策略。若 VPS 经过 NAT 且服务端拒绝访问本机，可沿用外部 HTTPS 下载模式。

## 默认值与排名

| 参数 | 默认值 | 作用 |
| --- | ---: | --- |
| `-max` | 128 | 包含基准 IP。按 /20 网段交错抽样，每个 /24 抽取一个地址。0 表示全部样本 |
| `-sc` / `-handshake` | 6 / 5s | 仅握手并发，WS 使用明文，WSS 校验证书和域名 |
| `-pool` | 24 | 按机房与 /20 分层，握手通过时保留基准和优先复测的 IP |
| `-neighbors` | 6 | 在候选和快测名额中预留位置，实测高速 /20 内的其他 /24，0 关闭 |
| `-history` | true | 优先复测近期同配置的高吞吐 IP，`-history=false` 关闭 |
| `-warmup` / `-qd` | 2 / 3 秒 | 每次传输从首字节开始预热，随后进行快测 |
| `-top` / `-dt` / `-rounds` | 6 / 10 秒 / 3 轮 | 对入围者轮换顺序逐个复测，所有深测均为独占单流 |
| `-mode` | 外部源 down，VPS 源 both | 支持 down、up 和 both，双向分开传输 |
| `-out` | cfst-results | 每次新建独立的结果目录 |

默认单向满额传输 336 秒（5 分 36 秒），含预热，另计握手、启动和重试耗时。按均速 30 MiB/s 估算，约使用 9.8 GiB 有效数据。流量计费线路可缩小 `-pool`、`-top` 和 `-rounds`。按 Ctrl+C 停止。用 `-seed` 可复现抽样，用 `-f` 读取指定 IPv4 或 CIDR，每行一项，支持 `#` 注释。文件有误时中止，始终保留指定的基准地址。

每轮的每个方向使用独立的 GoWay 客户端，代理与中继只监听本机动态端口。中继固定拨号到候选 IP，按方向核对流经该 IP 的字节数。上传使用 VPS 返回的接收字节数和计时，下载使用本机收到的数据。每秒记录一次速率，整秒无数据计为一秒断流。

### 快测和晚高峰复测

默认先对 122 个地址握手，在通过者中选最多 18 个做第一批快测。随后从快测前两名所在的 /20 中，轮流抽取最多 6 个尚未测过的 /24，每段选一个 IP。新增地址也要通过握手，未填满的快测名额由原候选补足。扩探计入 128 个候选和 24 个快测名额。指定 `-f` 时严格使用文件及基准地址，关闭历史候选和额外抽样。

程序从结果目录中读取近 7 天最多 60 批有效数据，按 Host、协议、端口、路径、加密和 MUX 设置、测试方向、测速源区分，优先选最多两个历史表现好的 IP 复测。本地时间 19:00–23:59，有两次及以上峰时记录的 IP 优先参考峰时数据。历史只决定复测名额，最终排名完全采用当次实测值。v3 历史记录缺少配置标识，仅供单独查看。

1. 握手必须通过 HTTP 101 及 WebSocket 升级字段校验。握手耗时不直接折算为吞吐分。
2. 候选多于深测名额时先快测。深测保留可达的原 IP 作为对照，名额为 1 时只测快测第一名。
3. 只对完成所有深测轮次的 IP 排名。多轮中某个所选方向每轮均有断流时淘汰，单轮最多容忍一秒断流。
4. 每个方向分别取轮均速中位数和各轮秒级 P10 的中位数。双向模式对两个方向取调和平均。按吞吐降序分组，组内最低速度不低于组内最快的 95%。组内依次比较 P10、断流秒数、均速和握手耗时。

## 查看结果

- `best.txt` 保存可替换的 `-up` 和 `-fakehost` 参数。原密钥、密码模式及本地监听设置保持不变。
- `standby.txt` 按排名逐行保存通过复测的其他线路，有备选时生成。
- `report.html` 可离线查看原 IP 与首选或备选的差异、断流和历史数据，并复制 GoWay 参数。
- `ranking.csv` 按最终名次输出机房、均速、P10、断流和基准标记，速度单位为 MiB/s。
- `run.json` 记录测试来源、随机种子、握手通过的 IP、每次测量和失败原因。第 0 轮为快测，Latency 单位为纳秒。

没有有效结果时不会输出推荐。单 IP 结果仅作基准，所有排名只代表本批次所测线路和时段。

已有批次可运行 `cfst report <批次目录或 run.json 路径>`。报告在该目录生成，不重新测速，也不读取 GoWay 密钥。报告和参数文件包含个人线路地址，请保留在本机。

## 开发与兼容

```powershell
go test ./...
go vet ./...

# 可选，启用真实 GoWay 客户端与服务端的本机环回测试
$env:CFST_TEST_GOWAY = (Resolve-Path .\goway-windows-amd64.exe).Path
go test -count=1 ./...
```

命令行入口在 `main.go`，调度在 `internal/app`。候选抽样、握手、隧道、测速、排名、历史和报告分别位于 `internal/` 下的独立包。
