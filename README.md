# CFST v3.0.0 · 为 GoWay 选择 Cloudflare IP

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

## 测试的路径

| 模式 | 数据路径 | 用途 |
| --- | --- | --- |
| 默认 `pick` | 本机 ↔ 选定 Cloudflare IP ↔ GoWay VPS ↔ 外部 HTTPS 文件 | 无需部署，测单流下载，结果会受 VPS 出口及下载源影响 |
| `pick -origin IP:端口` | 本机 ↔ 选定 Cloudflare IP ↔ GoWay VPS 上的 CFST | 分离外部下载源影响，支持上行、下行和双向排名 |
| `check` | 本机 → 选定 Cloudflare IP → WS/WSS 升级 | 检查握手、机房与耗时，未验证 GoWay 认证或吞吐 |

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
| `-max` | 96 | 包含基准 IP。按 /20 网段交错抽样，每个 /24 抽取一个地址。0 表示全部样本 |
| `-sc` / `-handshake` | 6 / 5s | 仅握手并发，WS 使用明文，WSS 校验证书和域名 |
| `-pool` | 12 | 按机房与 /20 分层，握手通过时保留基准和同段对照 |
| `-warmup` / `-qd` | 2 / 3 秒 | 每次传输从首字节开始预热，随后进行快测 |
| `-top` / `-dt` / `-rounds` | 4 / 10 秒 / 3 轮 | 对入围者轮换顺序逐个复测，所有深测均为独占单流 |
| `-mode` | 外部源 down，VPS 源 both | 支持 down、up 和 both，双向分开传输 |
| `-out` | cfst-results | 每次新建独立的结果目录 |

默认单向传输预算为 204 秒，另计握手和启动耗时。在 30 MiB/s 下约使用 6 GiB 有效数据，流量计费线路建议先缩小 `-pool`、`-top` 和 `-rounds`。按 Ctrl+C 停止。用 `-seed` 可复现抽样，用 `-f` 读取指定 IPv4 或 CIDR，每行一项，支持 `#` 注释。文件有误时中止，始终保留指定的基准地址。

每轮使用独立的 GoWay 客户端，代理与中继只监听本机动态端口。中继固定拨号到候选 IP，按方向核对流经该 IP 的字节数。上传使用 VPS 返回的接收字节数和计时，下载使用本机收到的数据。每秒记录一次速率，整秒无数据计为一秒断流。

1. 握手必须通过 HTTP 101 及 WebSocket 升级字段校验。握手耗时不直接折算为吞吐分。
2. 候选多于深测名额时先快测。深测保留可达的原 IP 作为对照，名额为 1 时只测快测第一名。
3. 只对完成所有深测轮次的 IP 排名。多轮中某个所选方向每轮均有断流时淘汰，单轮最多容忍一秒断流。
4. 每个方向分别取轮均速中位数和各轮秒级 P10 的中位数。双向模式对两个方向取调和平均。按吞吐降序分组，组内最低速度不低于组内最快的 95%。组内依次比较 P10、断流秒数、均速和握手耗时。

## 查看结果

- `best.txt` 保存可替换的 `-up` 和 `-fakehost` 参数。原密钥、密码模式及本地监听设置保持不变。
- `ranking.csv` 按最终名次输出机房、均速、P10、断流和基准标记，速度单位为 MiB/s。
- `run.json` 记录测试来源、随机种子、握手通过的 IP、每次测量和失败原因。第 0 轮为快测，Latency 单位为纳秒。

没有有效结果时不会输出推荐。单 IP 结果仅作基准，所有排名只代表本批次所测线路和时段。

## 开发与兼容

```powershell
go test ./...
go vet ./...

# 可选，启用真实 GoWay 客户端与服务端的本机环回测试
$env:CFST_TEST_GOWAY = (Resolve-Path .\goway-windows-amd64.exe).Path
go test -count=1 ./...
```

历史 CLI、网页和 daemon 可以通过 `cfst legacy` 使用，详见[旧版说明](docs/legacy.md)。这些模式沿用原来的 HTTP 边缘测速和综合评分，结果与新模式分开。
