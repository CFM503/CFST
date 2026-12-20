# CFST 更新日志

## v4.1.0 (2026-12-20)

### 在浏览器里优选 GoWay 线路

在存放 `.cfst.local.json` 的目录运行 `.\CFST-windows-amd64.exe web`（Windows）或 `./cfst-linux-amd64 web`（Linux），然后在同一台电脑上打开 [Web 控制台](http://127.0.0.1:9198/)。打开页面后，点击「开始测速」即可运行优选。直接双击 Windows 主程序仍会立即开始测速。

- **实时进度**显示握手通过数、当前 IP、机房、快测、网段扩探和深测轮次。可随时停止任务，刷新或关闭页面后任务继续运行。
- **吞吐曲线**按秒显示隧道下载和上传速率，包含预热和协议开销。最终排名采用接收端测得的有效吞吐量。上传和双向测速需要在本机配置中指定 VPS 测速服务 `origin`。
- **参数设置**可调整连接地址、Host、对照 IP、筛选规模、时长和握手并发。设置保存在当前浏览器，可一键恢复默认值。默认抽样 128 个 IP、快测 24 个、深测 6 个，扩探的 6 个名额计入抽样和快测总数。
- **历史排名**支持查看最近 60 个有完整排名的 v3、v4 批次，比较各次均速、P10、断流和握手耗时。有有效 `best.txt` 时，可逐行复制该批次的 `-up` 和 `-fakehost` 参数，密钥由本机进程读取。

控制台仅监听本机回环地址，兼容 `-web` 入口。默认端口为 `9198`，可用 `web -port 9200` 更换。程序会拒绝使用 `9192` 和 `9195`。

## v4.0.1 (2026-12-20)

无参数启动和 `pick` 默认从最多 128 个候选 IP 中选取 24 个进行 GoWay 快测，再对最多 6 个 IP 各做 3 轮深测。通过握手的当前 IP 占用一个深测名额，方便直接比较。

| 参数 | v4.0.0 | v4.0.1 |
| --- | ---: | ---: |
| 候选 IP 上限 `-max` | 96 | 128 |
| 快测名额 `-pool` | 12 | 24 |
| 高速网段扩探名额 `-neighbors` | 3 | 6 |
| 深测名额 `-top` | 4 | 6 |

- 满额时先对 122 个 IP 握手，快测其中 18 个，再从快测前两名所在的 /20 网段扩探最多 6 个 IP。扩探名额已计入候选和快测总数。
- 每次传输预热 2 秒，快测 3 秒，深测每轮 10 秒。单向满额传输共 5 分 36 秒，另计握手、启动和重试时间。按均速 30 MiB/s 估算，约使用 9.8 GiB 有效数据。
- `check` 默认最多验证 128 个 IP 的 WebSocket 握手。需要沿用上一版的测速规模时，可运行 `cfst pick -max 96 -pool 12 -neighbors 3 -top 4`。

## v4.0.0 (2026-12-20)

- 默认通过 GoWay 隧道实测吞吐量，兼容 v3 的本机配置和密钥文件。需要旧版边缘综合评分、Web 控制台或 daemon 时，请使用 [v3.0.0 的 legacy 命令](https://github.com/CFM503/CFST/blob/v3.0.0/docs/legacy.md)。
- 保持默认测速预算，在快测中复查高吞吐 /20 的其他子网，并从同配置的七天历史及晚高峰样本中挑选复测 IP。
- 每个方向独立建立隧道，生成备选清单与离线报告。新增 `report` 命令，支持从 v3 的原始记录生成报告。

## v3.0.0 (2026-12-20)

- 新增默认的 `pick` 命令。按实际 WS 或 WSS 参数验证握手，通过独立的 GoWay 客户端和固定目标 IP 的本地中继测速，核对转发字节数。
- 新增 `check` 和 `serve`。后者用于在 VPS 本机接收上传并生成下载数据，外部 HTTPS 下载模式单独标注出口段。
- 引入按机房、网段分层的候选集，保留基准，串行预热、快测和轮换复测。按持续吞吐中位数分组，速度接近时比较 P10 和断流。
- 各批次独立输出原始数据、排名和 GoWay 连接参数。无有效结果时不生成推荐，旧版命令保留在 `legacy` 下。

## v2.6.1 (2026-11-14)

### Fix: Two-Level `Colo -> /20` Stratification, Hot `/20` Subnet Fission & Trans-Pacific WSS Anti-Starvation
- **重构二级 `Colo -> /20` 公平分层与亚太优先保护 (`selectDiverseCandidates`, `coloPriorityTier`, `interleaveNodesByPrefix20`, `routePreRankKey`)**:
  - **实测根因定位**：在国内 ISP + 欧美自建 VPS 拓扑下，`104.16.0.0/13` 等主干段在 `FRA`/`LAX` 上呈现出**反直觉的「空载 TCP 延迟更低 (`184~220ms`) + 回源欧美 VPS 的 WSS 延迟更低 (`639~950ms`)，但下载吞吐被运营商 QoS 死死限速在 `0.10~0.28 MB/s`」**；而真正不限速、满载延迟仅 `141~160ms`、吞吐高达 `23~30 MB/s` 的 `SIN`（新加坡）黄金节点仅存在于极少数 `/20` 路由块（如 `172.64.144.0/20`、`104.18.32.0/20`），且其空载绕行延迟（`338~359ms`）与跨太平洋回源欧美 VPS 的 `WSSLatency`（`1798~1975ms`）反而更高。
  - **消除 `v2.6.0` 对 `SIN` 的 100% 误杀**：
    1. `routePreRankKey` 移除 `(GOWAYWSSLatency/2) * 0.35` 重度回源距离惩罚（仅保留 `0.02` 极轻微同分决胜系数），避免亚洲边缘节点因距离欧美 VPS 物理较远而在测速前被直接淘汰；
    2. `selectDiverseCandidates` 改为**先按 `Colo` 机房一级分桶、再在每个机房内部按 `/20` 交错轮询**，并对亚太/美西黄金机房（Tier-1 `SIN/HKG/NRT/KIX/TYO/ICN/TPE/SJC`）实行优先保底，彻底杜绝 `FRA`/`LAX` 凭借 100+ 个 `/20` 桶的规模优势和空载假低延迟垄断 100% 预筛池。
- **L3 高速黄金 `/20` 网段自动裂变扩探 (`runQuickFilter`, `generateFissionIPsFrom20s`)**:
  - 当 L3 快速预筛在任意稀缺黄金 `/20` 路由块（如 `SIN|172.64.144.0/20` 或 `104.18.32.0/20`）中发现 `>= 3.0 MB/s` 的高吞吐种子节点时，自动触发 **Hot `/20` Subnet Fission（黄金网段裂变）**：立即在该 `/20` 旗下的 16 个 `/24` 兄弟子网中裂变生成最多 `40` 个未测同段 IP，现场完成 L1/L2 校验与 `3s` 快速预筛，将原本仅 2~4 个 `SIN` 种子节点直接扩充为 **15~25+ 个同源高速候选节点**送入 L4 深度测速。
- **恢复 Standard 默认档 `100%` 全 `/24` 网段无盲区覆盖 (`DefaultConfig`, `applyPreset`, `applyWizardChoice`, `presetQuickPoolSize`)**:
  - `Standard` 与 `Deep` 档默认恢复 `MaxScan = 0`（100% 遍历全部约 5,952 个 `/24` C 段），确保仅占全网 `< 0.5%` 的稀缺 `SIN` 黄金 `/24` 子网 100% 被探测命中，不再因 `1500` 抽样漏掉大半同段兄弟节点；预筛池容量调优为 `fast = 55`, `standard = 96`, `deep = 140`。
- **放宽跨洋回源 WSS 握手超时与移除物理距离误扣分 (`ScanRoutesWithProfileDetailed`, `runParallelDownloadTest`, `calcWSSQualityPenalty`)**:
  - 将 L2 `WSSHandshakeCheckContext` 与 L4 `MeasureWSSStability` 单次握手超时统一放宽至 `3500ms`（L2 WSS 并发上限提升至 `64`），消除 `SIN -> 欧美 VPS`（正常握手耗时 `1800~2000ms`）在边界超时（原 `2200ms`）下被误判为 `33%` 握手率的假故障。
  - `calcWSSQualityPenalty` 移除 `WSSLatency > 600ms` 的一刀切距离扣分，仅对真正代表链路不稳定的 `WSSJitter`（握手抖动）扣分。

## v2.6.0 (2026-11-14)

### Redesign: Elite Competitive Funnel, L2 Anti-Overload Limiter, Interleaved `/20` Sampling & Qualified Early-Stop
- **重构 `selectDiverseCandidates`：精英竞争门控 + 头部多配额分层轮询 (`selectDiverseCandidates`, `routePreRankKey`)**:
  - **根因修复**：v2.5.0/v2.5.1 对所有 `(Colo, /20)` 桶执行无门槛 1-IP-per-bucket 轮询。由于 Cloudflare 全网存在 200~350 个 `(Colo, /20)` 桶（绝大部分是 `104.16.0.0/13` 内的欧美远端 `FRA`/`LAX`/`AMS` 桶），外层循环仅走完 1 轮即填满 `maxPool`，导致每个优质亚洲/近端桶（如 `SIN|172.64.144.0/20`）被硬性限死只能入选 **1 个 IP**，其余 19+ 个同段高速 `/24` 节点全部被丢弃并被 150 个 `0.20 MB/s` 远端桶顶替。
  - **新架构**：引入最优基准门控（`routePreRankKey <= bestKey*1.85 + 60ms` 且 `PacketLoss <= bestLoss + 5%`），直接将远端高延迟（`300ms+`）与高丢包桶挡在第一梯队轮询之外；聚焦前 `12` 个最低代价精英桶，每轮为头部最优桶分配 `2~4` 个配额，使 `SIN`/`HKG`/`NRT`/`SJC` 高速网段能够成批入选，同时保留跨网段多样性。
- **L2 独立握手并发限流器与 L1 4-Ping 高精度去噪 (`ScanRoutesWithProfileDetailed`, `measureTCPPingStats`)**:
  - **防止自建 VPS 握手过载**：在 `GOWAY-WSS` 模式下，L2 的 `101` 握手全部回源至用户的单台 VPS。新增独立 `l2Sem` 信号量（`WSS = 48`、`HTTPS = 96`），L1 并发收敛至 `<= 300`，彻底消除数百并发 TLS+WS 握手瞬间打爆单台 VPS 引起的连接超时与 `1800ms+` 虚高延迟。
  - **恢复 4 次 L1 TCP Ping（要求 `>= 3/4` 成功，累计失败 2 次即刻 Fail-Fast）**：在 L1 源头直接拦截 `>= 33.3%` 丢包节点；当采样数 `>= 4` 时自动剔除单次极端建连热身毛刺（`> 次大值 * 1.85`），使稳态 RTT 与 Jitter 更加精准。
- **跨 `/20` 交错洗牌与黄金默认档位 (`interleaveSubnetsBy20`, `GenerateIPs`, `DefaultConfig`, `applyPreset`, `presetQuickPoolSize`)**:
  - 新增 `interleaveSubnetsBy20`：在每个 CIDR 池内部按 `/20` 前缀分桶洗牌并交错排列，使 `Standard` 默认档（`MaxScan = 1500` Sqrt 加权抽样，100% 覆盖中小型黄金段且均匀横跨 `150+` 个 `/20` 路由块）无需每次发起 5,952 全网段风暴即可稳定扫出大批高速节点（传 `-all` 或选 `Deep` 档仍可 100% 扫描全部 5,952 个 `/24`）。
  - 预筛池收敛至精英规模（`fast = 40`, `standard = 60`, `deep = 90`），预筛时长恢复为 `3 秒`（`QuickDuration = 3`），并将预筛请求流控为 `150MB` 分片 + `25ms` 步进退避，彻底消除连续 160~320 次 1GB 请求触发的 Cloudflare 边缘限速（`0.20 MB/s`）。
- **L3 预筛与 L4 深度测速「达标早停 (Qualified Early-Stop)」(`runQuickFilter`, `runParallelDownloadTest`, `SingleStreamTestDetailed`)**:
  - `SingleStreamTestDetailed` 慢启动去噪门槛支持 `3s` 预筛（`len >= 3`）；`runQuickFilter` 融合均速、P10、最低速、稳定性及空载延迟/抖动/丢包代价排序，并在高速节点充足时自动剔除 `< 0.80 MB/s` 的限速节点。
  - `runParallelDownloadTest` 不再一凑够 `DownloadNum` 个非零结果就盲目停机，而是统计**真正达标的高质量节点数 (`qualifiedCount`)**（要求 `Speed >= 2.5 MB/s`、`P10 >= 1.2 MB/s`、`0 断流`、`Loss <= 15%`、`Stability >= 65`、`WSS >= 67%`）；若前排混入 `0.20 MB/s` 节点，自动向后继续测试 `TopN` 候选池直至凑满 `DownloadNum` 个真高速节点，最后排序截取最优 `DownloadNum` 个输出。
  - 8s 满载下载结束后预留 `40ms` 网卡队列排空窗口再执行 WSS/TCP Ping 复检，且仅在丢包率不劣化（`loss <= cand.PacketLoss`）时覆盖，防止下载尾包误伤 0 丢包节点。
- **分段延迟评分曲线与严苛防抖权重 (`calcMetricScore`, `CalcScore`, `calcWSSQualityPenalty`)**:
  - 将原先 `> 206ms` 一刀切归零的线性延迟分升级为 `35ms / 120ms / 250ms / 450ms` 四段式渐进曲线，权重提升至 `0.07`，P10 权重提升至 `0.22`，抖动扣分斜率加陡至 `3.0/ms`，并收紧满载 Bufferbloat 与 WSS 抖动/超高延迟惩罚。

## v2.5.1 (2026-11-14)

### Fix: GOWAY-WSS Scoring Fairness, TCP Ping Recheck & Pure Latency Baseline
- **WSS 握手成功率纳入正式评分与 ACTIVE 晋升门槛 (`NodeResult.CalcScore`, `ScoreEngine.EvaluateRoute`, `EvaluateTierTransitionsLocked`, `runParallelDownloadTest`)**:
  - 修复 `CalcScore()` 固定传入满分握手参数导致 `WSSSuccessRate = 33%` 节点未受任何扣分、仅因吞吐略高或极小分差以外仍能当选 `ACTIVE` 的问题；新增 `calcWSSSuccessPenalty` 按 `(1 - WSSSuccessRate) * 30` 对不稳定握手节点扣分（如 67% 扣 10 分、33% 扣 20 分）。
  - 在多级决胜排序与 Daemon 晋升门控中，优先保障 `WSSSuccessRate >= 67%` 的健康节点，防止低握手率节点抢占 `ACTIVE`。
- **L4 入围节点 TCP Ping 二次复核与温和丢包惩罚 (`measureTCPPingStats`, `runParallelDownloadTest`)**:
  - 针对通过下载测速的最终候选节点，补跑 5 轮 TCP Ping（1000ms 超时）复核并同步重算 `CalcCompositeStability`，消除 L1 3 次粗测偶发 1 次超时导致的 `33.3%` 离散假丢包误伤。
  - 将 `CalcScore()` 中的额外丢包直扣调整为仅针对 `PacketLoss > 10%` 超过部分扣分，避免单次偶发抖动超时被双重重罚 `21.67` 分。
- **分离纯 TCP 延迟与 WSS/TTFB 延迟 (`ScanRoutesWithProfileDetailed`, `routePreRankKey`)**:
  - 修复 L2 阶段将 `WSSLatency/2` 或 `TTFB/2` 混入 `TCPLatency` 导致空载 `Latency` 虚高于满载 `LoadLatency`、从而使 Bufferbloat 检测失灵的问题；改在 `routePreRankKey` 初筛排序内部临时加权计算，保持 `TCPLatency` 为纯净 TCP RTT。
- **可观测性与版本一致性 (`saveCSV`, `RunCLI`, `indexHTML`)**:
  - 终端测速表与导出 CSV 补齐 `Loss`（以及 CSV 的 `Stalls`）列，直观暴露丢包与断流扣分依据；Web UI 标题与版本文本统一动态跟随 `AppVersion`。

## v2.5.0 (2026-11-14)

### Release: 100% /24 All-Subnet Funnel, Precise 403 Exclusion, Dual-Dimension GOWAY Probing & Interactive Wizard
- **全网段无盲区探索与分层预筛漏斗 (`GenerateIPs`, `selectDiverseCandidates`, `DefaultConfig`)**:
  - 无参数与默认配置升级为 **100% Cloudflare `/24` 全网段扫描**（`MaxScan = 0`, `Unique = true`，遍历约 5,900+ 个 `/24` C 段；L1 TCP Ping 优化为 3 次 @ 850ms，失败 2 次 Fail-Fast，并发 400），并消除 `/24` 抽样碰撞及 IPv6 CIDR 解析崩溃风险。
  - 新增 `(Colo, /20)` 分层轮询预筛器 `selectDiverseCandidates`（Preset 候选池：fast=60 / standard=160 / deep=320），防止低延迟但被限速的单一 `/16` 或机房垄断候选池。
  - 扩展均速（`50..100 MB/s`）与 P10 保底速度（`35..80 MB/s`）高分段评分曲线，默认 `StopThreshold = 0` 确保全局真正高速节点完整收敛；`runQuickFilter` 彻底取消死节点回填。
- **HTTP 403 精确识别与零浪费快速排除 (`SingleStreamTestDetailed`, `ScanRoutesWithProfileDetailed`, `runParallelDownloadTest`)**:
  - L2/L3/L4 全链路显式捕获 HTTP `403`（`Aborted403` / `HTTPStatus`），从源头剔除并在测速队列实现 **0ms 无退避跳过**（不再误当 `429` 指数睡眠最高 3s）。
  - 在多 IP 同段扫描时启用 `/24` 403 熔断保护；`FromNodeResult` 与评分引擎严格将 403 标记为失效，不予推荐或加分。
- **无 VPS 下载测试文件下的 GOWAY 双维真实评估 (`MeasureWSSStability`, `ResolveSpeedTargetForProbe`)**:
  - 仅凭 VPS 域名即可通过：**3 轮零流量 GOWAY `WSS 101` 握手复检**（`WSSHandshakeCheckContext` 强制 HTTP/1.1 ALPN）实测回源端到端平均延迟、抖动与成功率 + 自动切回 Cloudflare 官方 `speed.cloudflare.com`（1GB 上限）测量高吞吐与 P10。
  - 同步修复 Daemon 常驻模式 L3/L4 测速误打 VPS 域名导致 403/404、`FromNodeResult`/`ToNodeResult` 丢失 WSS 扩展指标、`TierCandidate` 缺少 L4 校准无法晋升，以及 `evaluateAndSchedule` 优先级排序。
- **极简交互与参数一致性 (`runInteractiveWizardWithIO`, `parseGowayTarget`, `resolveGowayFields`, Web UI)**:
  - TTY 终端无参数直接运行自动启动交互向导，记忆上次配置至 `.cfst_last.json`（下次直接回车一键复用）；非 TTY 管道/脚本/CI 或加 `-y` 自动跳过向导。
  - 新增 `-goway <domain[:port][/path]>` 一键参数、`-preset (fast|standard|deep)`、`-all` 与 `-y`，并全面统一 CLI / Wizard / Daemon / Web UI 的参数解析。
  - 升级内嵌 Web UI：前置模式、VPS 域名、路径与全网段勾选框，折叠高级设置并增加 `WSS RTT` 列。

## v2.4.5 (2026-10-17)

### Release: Strict Quality Gate, Dynamic Load-Latency Sampling & QoS Drop Detection
- **长连接严苛品质门控与满载延迟/抖动重度扣分 (`NodeResult.CalcScore`)**:
  - 引入严苛的连接品质惩罚：中途断流每次重扣 12 分，丢包直接扣减 $35 \times \text{PacketLoss}$。
  - 引入满载延迟暴涨（Bufferbloat）惩罚机制：当满载延迟超出空载基准（$\text{LoadLatency} > \text{TCPLatency} \times 2.2 + 60\text{ms}$）时触发缓冲膨胀扣分，精准识别并惩罚突发流量下排队拥塞的劣质节点。
- **单流测速真实满载延迟动态采样与 TCP 慢启动去噪 (`SingleStreamTestDetailed`)**:
  - 在持续大流量下载的第 2 秒与第 5 秒并发进行真实 TCP 满载延迟探测（`LoadLatency`），精确测量压榨状态下的网络响应。
  - TCP 慢启动去噪：平滑处理第 1 秒窗口爬坡期，防止因常规 TCP 握手慢启动导致 P10/MinSpeed 误判。
  - 后半程掉速惩罚：对比前半程与后半程均速，若后半程严重衰减（识别运营商 QoS 掐断或假高速），自动扣减 Stability 稳定性得分。
  - 淘汰机制精确化：仅当满 3 秒完全 0 字节时提前退出死连接，有流量的节点完整测满时长（默认 8 秒）。
- **初筛代价函数升级与 0 丢包优先保底 (`routePreRankKey`, `runQuickFilter`)**:
  - 候选节点初筛由单一延迟升级为综合代价函数：`TCPLatency + Jitter*2.5 + PacketLoss*180.0`，严格确保 0 丢包、低抖动节点优先入围。
  - 快速预筛综合考量均速 (50%)、P10 下限 (35%)、稳定性 (15%) 与断流惩罚；并在预筛后追加保底机制，确保进入测速池的候选节点数量充足。
- **单线程独占长测速与多级决胜排序优化 (`DefaultConfig`, `runParallelDownloadTest`)**:
  - 默认测速配置升级：单线程独占测试（`DLConc: 1`）、测速时长增加到 8 秒（`Duration: 8`）、预筛时长调整为 3 秒（`QuickDuration: 3`），彻底避免多并发下载在本地网卡/路由器层面的带宽争抢，测出真实、稳定的长连接质量。
  - 决胜排序规则优化：0 断流 0 丢包优先 $\to$ P10 下限速度优先 $\to$ 稳定性优先 $\to$ 满载延迟低优先。
- **并发安全与内存优化**:
  - `RouteStore.GetMetrics` 增强切片与指针深拷贝，新增并发安全的 `GetEWMASnapshots`。
  - `LightweightHTTPProbeTarget` 复用 `downloadBufPool` 内存池；`GetColoWithContext` 避免死锁超时。

## v2.4.1 (2026-10-16)

### Release: Anti-403 SpeedTarget Normalizer & Smart SNI/Path Auto-Detection
- **官方测速端点自动归一化与防 403 阻断 (`resolveSpeedTestTarget`)**:
  - 测速阶段全面修正：只要测速目标为官方 `speed.cloudflare.com`，均强制将 Profile 重置为官方默认配置（Host 与 SNI 统一对齐官方域名），同时保留配置端口，彻底根除因自定义 SNI/Host 与官方测速地址不匹配引发的 403 Forbidden 测速中断。
- **智能 SNI 协议剥离与路径自动识别 (`GetProbeProfile`)**:
  - 自动剥除 `-sni` 参数中的 `https://`、`http://`、`wss://`、`ws://` 协议前缀，增强 CLI 与 Web 输入容错性。
  - 支持在 SNI 参数中直接携带路径（如 `domain.com/ws`），智能拆分 `sniHost` 与 `sniPath`。
  - 智能握手升级：当用户在 `-sni` 中携带路径或指定了 `-wsshost` 时，系统自动无缝升级为 GOWAY-WSS 严格 101 握手探活模式。
- **Cloudflare 默认 IPv4 扫描网段精简 (`CloudflareIPv4Ranges`)**:
  - 剔除专用于 DNS、Pages、Workers 或 WARP 的专有网段（162.159.* 网段及 131.0.72.0/22），避免这些特殊网段因不支持常规 CDN 反代而高频触发 403 阻断。

## v2.4.0 (2026-10-16)

### Release: Fail-Fast Speed Engine, Piecewise High-Speed Scoring & Smart Subnet Sampling
- **分段评分曲线与超高速节点区分度提升 (`ScoreEngine.calcMetricScore`)**:
  - 均速评分重构为分段曲线：$\le 15$ MB/s 获得 0~85 分，$15 \sim 50$ MB/s 线性递增至 100 分，彻底拉开 20~50 MB/s 超高速节点区分度。
  - P10 速度评分升级为分段曲线：$\le 12$ MB/s 获得 0~85 分，$12 \sim 35$ MB/s 递增至 100 分，强力保障视频流媒体抗缓冲保底体验。
  - 最低速度评分上限提升至 10 MB/s；延迟评分基准调整为 25ms（系数 0.55），兼顾网页首包 TTFB/RTT。
- **单流测速计时解耦、早停淘汰与被动 Colo 缓存 (`SingleStreamTestDetailed`)**:
  - 握手建连与实际下载流计时彻底分离，增加独立 4s 握手缓冲期与 3.5s 响应头超时定时器，避免建连耗时蚕食有效测速时间。
  - 引入 Early-Abort 慢速早停机制：测速满 3 秒后若均速 $< 0.25$ MB/s 或连续断流 2 次以上立即主动中断淘汰，极大加快扫描周转。
  - 新增全局并发安全的 `ipColoCache`：在 HTTP 响应头中被动解析 `cf-ray` 获取机房代码，消除重复请求 `/cdn-cgi/trace` 的开销与 ERR 覆盖风险。
- **子网平方根平滑加权与 C 段保底抽样 (`GenerateIPs`)**:
  - 引入子网平方根平滑加权算法（Sqrt Weighting），消除 `/13` 巨型网段对 `/22`、`/24` 高性能黄金子网的吞没效应。
  - 增加 C 段保底抽样：第一阶段优先对各网段抽取不同 C 段 IP 保底，确保 100% 覆盖所有子网，再随机打散。
- **全流程探测 Fail-Fast 快速淘汰与指标融合 (`ExecuteLayeredProbeWithSnapshot`, `ScanRoutesWithProfileDetailed`)**:
  - L1 TCP Ping 增加 Fail-Fast 短路机制：5 次 Ping 中累计失败 3 次（或 3 次中失败 2 次）立即中断退出死节点，超时压缩至 1200ms/900ms。
  - L2 探活融合首包响应延迟（TTFB / WSS Latency）到平均延迟排序中，使初筛排序更契合代理实际使用体验。
  - 优化 Cloudflare 官方测速地址为极轻量 `__down?bytes=0` GET 请求，彻底消除 HEAD 405 Method Not Allowed 引起的二次握手。
- **并发测速级联取消与多级决胜排序 (`runQuickFilter`, `runParallelDownloadTest`)**:
  - 引入可级联取消的子 Context（`testCtx, testCancel`）：一旦测满目标数量或触发快速退出，立即中断所有其它后台正在下载的协程，杜绝带宽浪费与卡顿等待。
  - Fast-Exit 快速收敛判定强化：要求均速与 P10 下限速度双达标，防止偶发瞬时峰值误触发。
  - 多级决胜排序（Tie-Breaking）：总分接近时依次按 P10 下限速度、平均下载速度、TCP 延迟排序。
  - Web UI 默认测速参数优化（800 IP / Top 20 / 2 并发 / 6s 测速 / 2s 预筛）。

## v2.3.0 (2026-10-14)

### Release: Single-File Architecture & Anti-403 Fast-Converging Route Optimizer
- **Single-File Architecture Consolidation (`main.go`)**:
  - Unified all probe subsystems, network engines, EWMA smoothers, multi-horizon scoring, scheduler, discovery worker, REST API, Web UI server, and embedded HTML assets into a single standalone `main.go` at repository root.
  - Web UI frontend (`index.html`) is directly embedded via Base64, eliminating all external asset and build dependencies.
- **Strict Anti-403 & WAF Filter Hardening (`HTTPSConnectivityCheck`)**:
  - Upgraded connectivity status verification to strictly reject HTTP `>= 400` or `< 200`. Blocked 403 Forbidden, 429 Rate-Limited, and 400 Bad Request nodes from being misclassified as valid candidates.
- **Dedicated SNI Website Probing & Decoupled Bandwidth Testing (`SingleStreamTestDetailed`)**:
  - In default CFST mode, preserved custom `-sni` domain for real-world anti-403 verification against the user's specific target website (`https://<sni>/`).
  - Automatically normalized request `Host: speed.cloudflare.com` when testing against official speed test endpoints, preventing Host/Path mismatches.
- **Fast-Converging Scan Profile & Network-Aware Latency Evaluation (`DefaultConfig`, `ScanRoutesWithProfileDetailed`)**:
  - Enabled `Unique: true` by default to sample across 800 distinct `/24` C-subnets with 300 concurrent workers.
  - Optimized TCP Ping from 5 to 3 rounds with a 1000ms timeout for rapid loss detection.
  - Incorporated TLS + HTTP TTFB into latency ranking (`avgLat = avgLat*0.7 + (ttfb/2.0)*0.3`), prioritizing nodes with minimal Layer-4 and Layer-7 connection overhead.
- **Unified Web UI Probing Pipeline (`RegisterWebRoutes`)**:
  - Upgraded Web UI SSE test flow from legacy TCP-only `ScanPing` to unified `ScanRoutesWithProfile`.

## v2.2.1 (2026-09-08)

### Release: Post-WSS Gate Speed Testing Decoupling & Documentation Enhancement
- **Post-WSS Gate Speed Testing Target Decoupling (`scanner.go`)**:
  - Fixed an issue where `runQuickFilter()` and `runParallelDownloadTest()` in GOWAY-WSS mode reused the WSS profile as the HTTPS download target, resulting in 0 candidates being selected during pre-filtering.
  - Introduced `resolveSpeedTestTarget()`: after GOWAY-WSS / CUSTOM-WSS compatibility is verified via the WSS gate, the speed-quality evaluation phase strictly and automatically switches to the Cloudflare official HTTPS download endpoint (`speed.cloudflare.com/__down`).
  - Completely decoupled the GOWAY-WSS accessibility check from the Cloudflare throughput/stability measurement.
- **Unit Testing for Target Resolution (`scanner_test.go`)**:
  - Added `TestResolveSpeedTestTargetForGOWAYWSS`: verifies GOWAY-WSS switches to official CFST HTTPS download target.
  - Added `TestResolveSpeedTestTargetForCustomWSS`: verifies CUSTOM-WSS switches to official CFST HTTPS download target.
  - Added `TestResolveSpeedTestTargetKeepsCFST`: verifies CFST mode remains 100% untouched.
- **Comprehensive Documentation & Privacy-Safe Usage Guide (`README.md`)**:
  - Added complete Quick Start & Usage section covering CLI, Daemon, and Web UI modes.
  - Formatted all command examples with standard documentation placeholder domains (`goway.example.com`), completely sanitized of private domain names.
  - Updated full CLI argument table with all modern parameters (`-profile`, `-wsshost`, `-wsspath`, `-sni`, `-qd`, etc.).

## v2.2.0 (2026-09-08)

### Release: GOWAY WSS Compatibility & End-to-End Selection Hard Gate
- **Real GOWAY WSS Handshake Check with Strict HTTP 101 Validation (`scanner.go`, `probe.go`)**:
  - Implemented genuine TLS WebSocket upgrade handshake check (`WSSHandshakeCheckDetailed`) requiring HTTP 101 Switching Protocols.
  - Eliminated false-positive HTTP 200 passings or body string match bypasses; non-101 responses (HTTP 200, 403, 502) are strictly treated as incompatible.
  - Decoupled `Host`, `SNI`, `Path`, and `Port` parameter handling so custom CDN/edge endpoints and backend paths can be probed independently.
- **Granular GOWAY-WSS Diagnostics (`engine.go`, `history.go`)**:
  - Added structured diagnostic metrics to `NodeResult` and `RouteMetrics`: `goway_wss_compatible`, `goway_wss_latency`, `goway_wss_error_stage`, `goway_wss_http_status`, `goway_wss_error_message`, `goway_wss_sni_sent`, `goway_wss_host_sent`, `goway_wss_path_sent`.
  - Preserved diagnostics in `RouteStore.UpsertRoute()` so route inspection and UI reflect exact handshake stages.
- **Profile-Driven Probing & Protocol Isolation (`daemon.go`, `discovery.go`, `probe.go`)**:
  - `ProfileGOWAYWSS` specifically drives WSS probing, while default `ProfileCFST` strictly uses Cloudflare official TCP + HTTPS and never executes WSS handshakes.
  - Custom profiles (`ProfileCustom`) with `Protocol == "wss"` inherit full GOWAY WSS handling.
- **Discovery Gate & Dynamic Route Updates (`discovery.go`)**:
  - In GOWAY-WSS mode, discovery scans strictly verify WSS handshake before inserting new candidates into `RouteStore`.
  - Re-scans of existing routes immediately update their `GOWAYWSSCompatible` status and diagnostic fields upon recovery or failure.
- **RouteStore Selection & Tier Transition Hard Gate (`history.go`)**:
  - In `GetBest()`: routes with `GOWAYWSSCompatible == false` are strictly excluded from candidates before scoring under GOWAY-WSS mode, regardless of score or health.
  - In `evaluateTierTransitionsLocked()`:
    - Active Demotion: Existing Active routes that become WSS-incompatible are immediately demoted to Standby.
    - Candidate -> Standby: Only WSS-compatible routes can be promoted.
    - Standby -> Active: Only WSS-compatible standbys are eligible for Active promotion.
    - Active Challenger: Incompatible standbys cannot challenge or replace an Active route.
  - CFST mode completely ignores the compatibility flag, maintaining 100% backward compatibility.
- **Comprehensive Unit & Concurrency Tests (`history_test.go`, `goway_wss_test.go`, `discovery_test.go`, `probe_audit_test.go`)**:
  - Added full test coverage for WSS handshake status verification, parameter independence, discovery gating, route upsert persistence, GetBest exclusion, and tier transition gates.

## v2.1.8 (2026-09-08)

### Release: Stabilization & Cross-Platform CI Reliability Release
- **恢复并确认 v2.1.7 稳定基线**:
  - 严格保持 v2.1.7 经过充分验证的线路质量探测、多周期分层探针（L1~L5）、稳定性评分（EWMA、Peak Hour、保底 P10/P25）与候选池发现机制作为基线。
  - 默认探针严格保持为 `ProfileCFST`（Cloudflare 官方 TCP + HTTPS），绝不自动执行 WebSocket 升级探测或向官方节点发送 `/pyway` 请求。
  - 确认不包含任何未就绪的临时 WSS 门禁逻辑、无硬编码临时域名，无任何 Cloudflare IP 前缀黑白名单。
- **改进 Windows CI 测试稳定性与跨平台探测健壮性**:
  - 修复 `TCPPing` 在 Windows 本地回环（`127.0.0.1`）耗时小于 1 微秒时返回 `0.0` 导致偶发误判为超时丢包的问题，确保成功建立 TCP 连接时返回值始终大于 0。
  - 针对 `TestDiscoveryUsesCFSTProfile` 与 `TestSeedCandidatesGOWAYWSSUsesProfile`，采用独立的 raw TCP/TLS 测试 listener 并引入 readiness pre-flight 预热，精准区分纯 TCP 探测与应用层 HTTP/TLS 请求，彻底消除 Windows 回环环境下偶发的连接竞争与 EOF 报错。
- **完善全平台自动化测试流程**:
  - 建立全平台 CI 测试流，确保 Linux（`ubuntu-latest`：单元测试、Race Detector、Go Vet）与 Windows（`windows-latest`：单元测试、Go Vet、二进制编译）均完全绿色通过。
  - 为后续独立的新版 WSS 兼容性功能开发提供可靠、干净的代码基础。

## v2.1.7 (2026-09-08)

### Release: Final Concurrency Safety Fix & Windows 11 x64 Release
- **Fixed `RouteStore.SaveSnapshot()` real concurrent data race (`history.go`, `ewma.go`)**:
  - Root cause: `SaveSnapshot()` collected live `*RouteRecord` pointers under `RLock`, released the lock, then `json.Marshal` read `Metrics/Samples/EWMA/PeakHours` while `RecordProbeResult/AddSample/Upsert` mutated them concurrently.
  - Fix: added `RouteEWMATracker.Clone()` (fresh mutex, copied under tracker `RLock`) and `RouteRecord.Clone()` (deep copies `Samples`, `RecommendationReasons`, `EWMA` snapshot, `PeakHours`), and `SaveSnapshot()` now deep-copies all unique records while holding `s.mu.RLock()`, marshaling only the isolated copy outside the lock.
  - Bumped `SnapshotContainer.Version` to `"2.1.7"` (backward-compatible load path unchanged).
- **Fixed `ProbeScheduler` / `DiscoveryManager` ctx-cancel -> restart lifecycle race (`probe.go`, `discovery.go`)**:
  - Root cause: goroutine exit via `ctx.Done()` unconditionally executed `running.Store(false)` without generation check and left stale `stopCh` behind; a stale cancel could therefore clear `running` after a newer `Start()` had set it to true.
  - Fix: `Start()` now checks `running.Load()` under `mu` and creates a new `stopCh` per generation; worker goroutines capture `(myStopCh, myCtx)` and on `myCtx.Done()` clear `running` and nil `stopCh` only when `ps.stopCh == myStopCh` / `dm.stopCh == myStopCh` under lock; `Stop()` closes and nils `stopCh`. `DiscoveryManager` immediate startup pass now captures its context parameter and skips work when already cancelled.
- **Real concurrency tests (`concurrency_race_test.go`)**:
  - Added `TestRouteStoreSaveSnapshotConcurrentRace` driving real `RecordProbeResult` writers concurrently with real `SaveSnapshot`/`GetAll`/`GetBest`/tier-evaluation readers, then verifying final snapshot reload.
  - Added `TestProbeSchedulerCtxCancelRestartNoClobber` and `TestDiscoveryManagerCtxCancelRestartNoClobber` proving old `ctx-cancel` cannot clobber a restarted generation's `running` flag.
- **Targeted Windows 11 x64 Release (`.github/workflows/release.yml`)**:
  - Publishes only `CFST-windows-amd64.exe` (`CGO_ENABLED=0`).

## v2.1.6 (2026-09-08)

### Release: Final Probe Lifecycle Hardening & Windows 11 x64 Release
- **Fixed `stopCh` Lifecycle Race (`probe.go`, `discovery.go`)**:
  - Bound local `stopCh` channel parameters directly into `go func(stopCh <-chan struct{})` for both `ProbeScheduler` and `DiscoveryManager`.
  - Goroutine select loops listen strictly to `case <-stopCh:`, eliminating dynamic evaluation races when restarting components (`Start -> Stop -> Start`).
- **Hardened In-Flight Probe Result Isolation (`probe.go`, `history.go`, `api.go`)**:
  - Added `RouteStore.GetMetrics()` and `RouteStore.GetSamples()` returning thread-safe snapshot value copies.
  - Eliminated internal `*RouteRecord.Metrics` pointer leaks in `ProbeOnce` and HTTP API routes (`/api/routes/{ip}`, `/api/routes/{ip}/samples`), ensuring zero data races under concurrent reading and probing.
- **Genuine Candidate L3 Integration Coverage (`probe_test.go`)**:
  - Rewrote `TestCandidateL3ObservationAndPromotion` to execute production `scheduler.ProbeOnce` directly with `nowFunc` time simulation across 300+ seconds.
  - Candidate promotion to Standby is driven 100% by production `RecordProbeResult`, `EWMA`, `ScoreEngine`, and `EvaluateTierTransitionsLocked`.
- **Full Goroutine Lifecycle Race Tests (`probe_test.go`, `discovery_test.go`)**:
  - Added `TestProbeSchedulerRestartNoRace` and `TestDiscoveryManagerRestartNoRace` with `onStartGoroutine` and `onExitGoroutine` hooks to verify real background worker startup, teardown, and clean recreation.
- **Legacy Snapshot Backwards Compatibility (`history.go`, `history_test.go`)**:
  - Added `TestLegacySnapshotWithoutDurationSeconds` verifying that older JSON snapshots missing `duration_seconds` load cleanly and safely use the 10.0s fallback in `AddSample()`.
  - Bumped `SnapshotContainer.Version` to `"2.1.6"`.
- **Targeted Windows 11 x64 Release (`.github/workflows/release.yml`)**:
  - Configured GitHub Actions to test on Linux runner (`go test`, `go test -race`, `go vet`) and build Windows 11 x64 binary (`CFST-windows-amd64.exe` with `CGO_ENABLED=0`).

## v2.1.5 (2026-09-08)

### Release: Harden Candidate Discovery and Probe Lifecycle
- **Fix Candidate L3 metrics propagation (`probe.go`, `score.go`)**:
  - `ExecuteLayeredProbeWithSnapshot()` properly maps L3 lightweight HTTP probe results (`Speed`, `Colo`, `TTFB`) to `LayeredProbeResult` (`SingleSpeed`, `DownloadSpeed`, `Colo`, `LoadLatency`).
  - `ProbeOnce()` updates `RouteMetrics` with L3 probe speeds while preserving existing historical statistics without fabricating false P10/stability metrics.
  - `ScoreEngine` naturally evaluates routes based on observed L3 speed and derives stability from L1 latency/jitter/loss consistency when L4 interval samples are absent, allowing valid candidates to progress to Standby.
- **Fix Discovery RouteStore synchronization (`history.go`, `discovery.go`)**:
  - Replaced direct pointer field mutations on `rec.Metrics.Colo` outside mutex locks with `RouteStore.UpdateRouteColo(ip, colo)` executing under synchronized `store.mu.Lock()`.
- **Immediate startup discovery (`discovery.go`)**:
  - `DiscoveryManager.Start()` triggers an immediate low-bandwidth discovery pass asynchronously on startup in a background goroutine, ensuring fresh IP discovery without waiting for the 60-minute ticker.
- **True concurrent in-flight probe test (`probe_test.go`)**:
  - Added `TestProbeInFlightConcurrentRace` testing multiple goroutines competing simultaneously via `startCh` and proving that `inFlight.LoadOrStore` guarantees exactly one probe execution per IP.
- **Candidate promotion integration tests (`probe_test.go`, `discovery_test.go`)**:
  - Added `TestCandidateL3ObservationAndPromotion` testing genuine Candidate progression (L1 -> L2 -> L3 -> `RecordProbeResult` -> `EWMA` -> `Score` -> `ObservationDuration` -> `EvaluateTierTransitions` -> `Standby`) without hardcoded scores.
  - Added `TestCandidateL3Observation`, `TestDiscoveryRunOnceAddsCandidate`, and `TestDiscoveryRunOncePreservesHistory`.
- **Discovery overlap protection (`discovery.go`, `discovery_test.go`)**:
  - Added atomic CAS `inProgress` guard on `DiscoveryManager.RunOnce()` preventing concurrent overlapping discovery passes.
  - Added unit test `TestDiscoveryNoOverlappingRuns`.
- **Stall duration calculation fix (`engine.go`, `history.go`, `engine_test.go`)**:
  - Updated `ProcessIntervalSamples` to accumulate actual `it.DeltaDuration` across consecutive stall intervals rather than multiplying count by current delta.
  - Added `TestLongestStallDurationVariableIntervals` validating variable stall interval accumulation.
  - Made stall rate denominator in `AddSample` use `sample.DurationSeconds` (with 10.0s legacy fallback).
- **Scheduler/Discovery restart safety (`probe.go`, `discovery.go`)**:
  - Re-initialized `stopCh` on `Start()` under lock in both `ProbeScheduler` and `DiscoveryManager`, allowing safe `Start -> Stop -> Start` lifecycles.
  - Added `TestProbeSchedulerRestart` and `TestDiscoveryManagerRestart`.

## v2.1.4 (2026-09-08)

### Feature: Continuous Discovery, In-Flight De-duplication & Candidate Promotion
- **Per-IP In-Flight Probe De-duplication (`probe.go`)**:
  - Implemented `inFlight sync.Map` on `ProbeScheduler` to ensure at most one active `ProbeOnce` runs on any given IP concurrently.
  - Guaranteed safe cleanup via `defer ps.inFlight.Delete(ip)` across all execution paths (normal completion, error, panic, context timeout).
  - Wired in-flight guard into `evaluateAndSchedule()` and `TriggerOnDemand()` to avoid unnecessary goroutine and timer overhead.
- **Fixed Configuration Snapshot in `ProbeOnce` (`probe.go`)**:
  - Completely eradicated un-synchronized field reads (`ps.cfg.Port`).
  - Added single atomic snapshot read `cfg := ps.GetConfig()` at the start of `ProbeOnce()`.
  - Pass snapshot `cfg` and resolved `target` to `ExecuteLayeredProbeWithSnapshot()`, preventing mid-probe configuration tearing when API updates occur.
- **Continuous Background Cloudflare IP Discovery (`discovery.go`, `daemon.go`, `scanner.go`)**:
  - Added `DiscoveryManager` running periodic background discovery (default interval: 60 minutes, scan count: 200 IPs).
  - Discovery is strictly low bandwidth: executes L1 TCP Ping + L2 `HTTPSConnectivityCheck` for `ProfileCFST` (no WSS, no full speed tests during scan).
  - Discovered new valid IPs enter `RouteStore` strictly as `TierCandidate` (never directly Active).
  - Re-discovered existing IPs preserve all historical records (`EWMA`, discrete samples, peak-hour stats, health, and stability score) without overwrite.
  - Structured summary logging:
    ```
    [Discovery] Scanning 200 Cloudflare IPs...
    [Discovery] TCP valid: 42 | HTTPS valid: 31 | New candidates: 12 | Existing routes: 19
    [Discovery] Best candidate: 104.x.x.x | Score: 91.4 | P10: 38.2 MB/s | Stability: 88.7
    ```
- **Candidate Promotion & Degraded Route Demotion Lifecycle (`history.go`)**:
  - Implemented `EvaluateTierTransitions()` with single-step transition protection:
    - `Candidate -> Standby`: Requires `ObservationDuration >= 300s`, `Samples >= 3`, `Confidence >= 35.0`, `Health == HealthHealthy`, `FinalScore >= 70.0`, `PacketLoss <= 0.05`, `Jitter <= 25.0`, `StallCount == 0`.
    - `Standby -> Active`: When Active route is degraded or when Standby consistently and significantly beats Active over long term (`FinalScore >= active.FinalScore + 5.0`, `Confidence >= 60.0`, `P10Speed >= active.P10Speed`, `ObservationDuration >= 900s`). Eliminates single high-speed spike takeover.
    - `Active -> Standby`: When Active route degrades (`HealthDegraded`, `HealthFailing`, `SpeedDropPercent >= 35%`, `ConsecutiveFails >= 2`).
    - `Standby -> Candidate`: When Standby fails repeatedly (`HealthFailing`, `FinalScore < 50.0`, `ConsecutiveFails >= 3`).
    - `Candidate -> Failed`: When Candidate fails persistently (`HealthFailed`, `ConsecutiveFails >= 5`).
    - `Failed Pruning`: Removes permanently dead routes (`HealthFailed`, `ConsecutiveFails >= 10`, untested > 2 hours).
- **New Discovery Status API & CLI Flags (`api.go`, `main.go`)**:
  - Added `GET /api/discovery/status` returning runtime state (`enabled`, `interval_sec`, `last_run`, `last_duration_sec`, `scanned`, `tcp_valid`, `https_valid`, `new_candidates`, `existing_routes`).
  - Added CLI flags `-discovery`, `-discovery-interval`, `-discovery-count`.
  - Bumped version to `v2.1.4` across CLI, API, Web UI, and Snapshot persistence.
- **Comprehensive Unit & Concurrency Test Suite (`discovery_test.go`, `probe_test.go`)**:
  - `TestProbeInFlightDedup`: verifies concurrency de-duplication on same IP.
  - `TestProbeUsesConfigSnapshot`: proves probe uses immutable snapshot during API updates.
  - `TestDiscoveryAddsCandidate`: verifies new nodes enter `RouteStore` strictly as `TierCandidate`.
  - `TestDiscoveryDoesNotDuplicateExistingRoute`: verifies existing route histories are preserved intact.
  - `TestDiscoveryUsesCFSTProfile`: verifies Discovery adheres strictly to CFST HTTPS profile without WSS.
  - `TestCandidatePromotion`: verifies multi-horizon candidate promotion gating.
  - `TestLongTermDemotion`: verifies staged demotion and persistent failure pruning.

## v2.1.3 (2026-09-08)

### Fix: Unify Daemon and Initial Scan with ProbeProfile Architecture
- **Daemon Profile Initialization (`daemon.go`)**:
  - Eliminated hardcoded `ProfileGOWAYWSS` override in `RunDaemon()`. Daemon now strictly builds on `DefaultProbeConfig()` (`ProfileCFST`).
  - Added `ConfigToProbeConfig()` which only modifies profile-independent scheduling parameters (`ActiveInterval`, `StandbyInterval`, `CandidateInterval`, `FailedInterval`, `QuickDuration`, `FullDuration`).
  - Abolished automatic switching to GOWAY-WSS based on non-empty `WSSHost`. Switching to GOWAY-WSS or CUSTOM now strictly requires explicit profile configuration.
  - Added explicit profile details in daemon startup banner (`Profile`, `Protocol`, `Test URL`, `SNI`, `Host`, `Path`).
- **Profile-Driven Candidate Discovery & Seeding (`scanner.go`, `daemon.go`)**:
  - Implemented `ScanRoutesWithProfile()`:
    - `ProfileCFST`: TCP Ping + `HTTPSConnectivityCheck` (strictly zero WSS checks, never requests `/pyway`).
    - `ProfileGOWAYWSS`: TCP Ping + `WSSHandshakeCheck` using `profile.Host`, `profile.SNI`, and `profile.Path`.
    - `ProfileCustom`: Protocol-driven (`HTTPSConnectivityCheck` for HTTP/HTTPS, `WSSHandshakeCheck` for WSS).
  - Updated `seedCandidates()` in `daemon.go` to use `ScanRoutesWithProfile()` with the active scheduler profile.
  - Updated `runQuickFilter()` and `runParallelDownloadTest()` to resolve targets strictly from `ProbeProfile`.
  - Retained `ScanPing()` as a legacy compatibility wrapper and fixed duplicate `done.Add(1)` progress counter.
- **Custom VPS Port & Host Header Preservation (`probe.go`, `engine.go`, `api.go`)**:
  - In `NewProfileCustom()`, `NormalizeProbeConfig()`, and `ResolveProbeTarget()`:
    - Non-default ports (e.g. `:8443`) are properly retained in HTTP `Host` header (`my-vps.com:8443`).
    - TLS SNI strictly remains the hostname without port (`my-vps.com`).
    - Default port (443) uses hostname without port in `Host`.
  - Updated `SingleStreamTestDetailed()` to accept and execute directly against `ResolvedProbeTarget`.
  - Added `LightweightHTTPProbeTarget()` driven by `ResolvedProbeTarget`.
- **API & CLI Profile Extensions (`main.go`, `api.go`)**:
  - Added `-profile` CLI flag to `main.go`.
  - Added `Port` support in `ConfigUpdateRequest` and URL port extraction in `/api/config`.
- **Comprehensive Regression Test Suite (`daemon_test.go`, `probe_test.go`)**:
  - Added `TestRunDaemonDefaultProfileIsCFST`: guarantees daemon defaults to CFST HTTPS probe.
  - Added `TestSeedCandidatesCFSTDoesNotUseWSS`: verifies candidate seeding never touches WSS in CFST mode.
  - Added `TestSeedCandidatesGOWAYWSSUsesProfile`: verifies WSS candidate seeding strictly uses profile Host/Path.
  - Added `TestCustomNonDefaultPortHost`: verifies non-default port header formatting.
  - Added `TestAPIConfigActuallyChangesExecutionProfile`: verifies API updates directly modify probe execution targets.
  - Added `TestArchitectureAntiRegression`: guards against profile override regressions across all subsystems.

## v2.1.2 (2026-09-08)

### Fix: Unify Probe Profile Execution & Isolate GOWAY WSS Mode
- **Unify Probe Profile Execution (`probe.go`)**:
  - Implemented `ResolvedProbeTarget` and `ResolveProbeTarget()` to strictly unify parameters across all probe layers (L1~L4).
  - All network probes (L2, L3, L4) are driven exclusively by `cfg.Profile` rather than legacy disparate fields (`cfg.URL`, `cfg.SNI`, `cfg.WSSHost`).
  - Added centralized `NormalizeProbeConfig()` to guarantee `cfg.Profile` is the single source of truth while keeping legacy fields in sync.
- **Isolate GOWAY WSS Mode & Fix Cloudflare Official WSS Conflict (`probe.go`, `engine.go`)**:
  - In `ProfileCFST`, removed inappropriate `WSSHandshakeCheck` calls and `/pyway` requests.
  - Implemented lightweight `HTTPSConnectivityCheck` for `ProfileCFST` (TLS handshake + HTTP HEAD/GET Range) verifying TLS status, TTFB, HTTP status, and CDN Colo without WebSocket upgrades.
  - `ProfileGOWAYWSS` specifically executes GOWAY WSS Handshakes.
  - `ProfileCustom` dynamically determines L2 checks based on protocol (`wss` vs `https`/`http`).
- **Configurable WSS Handshake Check (`engine.go`)**:
  - Updated `WSSHandshakeCheck` to accept `(ip, port, sni, host, path, timeout)`.
  - Eliminated hardcoded `/pyway` path and hardcoded Host headers. Both are fully dynamic from the profile.
- **Custom Profile URL & Header Isolation (`engine.go`, `probe.go`)**:
  - Custom VPS URLs now accurately extract and use their own hostname, SNI, Host, and Path.
  - Custom endpoints no longer default to `speed.cloudflare.com` Origin/Referer headers in `LightweightHTTPProbe`.
- **Immediate API Profile Application (`api.go`, `probe.go`)**:
  - POST `/api/config` updating `profile_type`, `test_url`, `sni`, `host`, `path` immediately affects `GlobalProbeScheduler` and the very next probe pass without delay or stale cache.

## v2.1.1 (2026-09-08)

### Hardening: Long-Term Probe Stability & Low-Traffic Scheduling
- **Probe Profile Explicitly Standardized (`probe.go`, `api.go`)**:
  - Default probe profile explicitly standardized as Cloudflare Official (`ProfileCFST`, `https://speed.cloudflare.com/__down?bytes=500000000`).
  - Added dedicated constructors `NewProfileCFST()`, `NewProfileGOWAYWSS(host, path, sni, port)`, and `NewProfileCustom(customURL, sni, port)`.
  - Exposed `profile`, `profile_type`, `test_url`, `sni`, `host`, `path`, and `protocol` in `/api/health` and `/api/config`.
- **Low-Traffic Multi-Layered Probe Scheduler (`probe.go`, `engine.go`)**:
  - L1 (TCP Ping): Minimal byte overhead (SYN/ACK).
  - L2 (WSS Handshake): Low byte overhead (TLS + HTTP 101 Handshake, 1~2KB).
  - L3 (Lightweight HTTP Probe): Low-bandwidth probe (~100KB download / HTTP Range) validating TTFB, HTTP status, and Cloudflare colo without wasting bandwidth.
  - L4 (Full Speed Calibration): Throttled schedule:
    - Active routes: L3 probe every 3 cycles (~30s), L4 full speed calibration only every 60 cycles (~10m).
    - Standby routes: L3 every 6 cycles, L4 full speed every 120 cycles.
    - Candidate routes: L1/L2 only.
    - Failed routes: strictly L1/L2 recovery checks, ZERO speed tests.
- **Observation Span & Duration-Gated Confidence (`history.go`)**:
  - Confidence calculation is strictly gated by observation time duration (span) + sample count + success rate + peak hour coverage + recency.
  - Guaranteed: 12 samples over 2 minutes cannot exceed 50% confidence. High confidence (>70%) requires multi-hour observation spans.
- **SpeedDrop Baseline Calculation Order Fix (`history.go`)**:
  - Baseline P10 is captured from EWMA *before* adding the current measurement sample.
  - Sudden speed drops (e.g., from 50 MB/s to 30 MB/s) accurately register a 40% drop rather than being smoothed out by the sample itself.
- **Peak Hour Matrix Historical EWMA Decay (`history.go`)**:
  - Day-to-day exponential decay (`math.Pow(0.60, days)`) and $\alpha=0.35$ EWMA weighting ensures recent peak data dominates over stale historical records.
- **True 24-Hour History Retention (`history.go`)**:
  - Sample capacity expanded from 1,000 to 10,000 samples, pruned by a 24-hour cutoff window anchored to latest sample timestamp.
- **Stale Route Protection (`history.go`)**:
  - Routes untested for > 5m (active) or > 15m (others) are marked `is_stale = true` and receive a 50% discount on confidence and final score.
  - Routes untested for > 60m are excluded from `GetBest()` recommendations.

## v2.1.0 (2026-09-08)

### Major Architecture Upgrade: GOWAY Route Quality Probe & Stability Analyzer
- **True 1-Second Interval Sampling (`engine.go`)**:
  - Implemented `SpeedIntervalSample` and `SpeedMetrics` tracking discrete 1s download intervals.
  - **Fixed critical bug**: Never drops 0 MB/s intervals (`speed > 0` filter removed).
  - True `MinSpeed` accurately records 0 MB/s when a stall occurs.
  - Added anti-buffering percentiles: `P10Speed`, `P25Speed`, `MedianSpeed`, `MaxSpeed`, `StdDev`, `CoefficientOfVariation`.
  - Introduced stall metrics: `StallCount`, `TotalStallDuration`, `ZeroSpeedIntervals`, `LongestStallDuration`, and `StallRate`.
- **Composite Stability Formula**:
  - Replaced naive ratio with multi-dimensional stability index:
    $\text{Stability} = 0.35 \times \text{SpeedConsistency} + 0.25 \times \text{FloorStability} + 0.20 \times \text{NoStallRatio} + 0.10 \times \text{LatencyConsistency} + 0.10 \times \text{LossConsistency}$.
- **Multi-Horizon Scoring Engine (`score.go`)**:
  - Rebalanced component weights: Speed 20%, P10 20%, MinSpeed 10%, Stability 20%, PacketLoss 10%, Jitter 10%, Latency 5%, Handshake 5%.
  - Peak mode component weights: Speed 15%, P10 25%, MinSpeed 10%, Stability 25%, PacketLoss 10%, Jitter 10%, Latency 2.5%, Handshake 2.5%.
  - Horizon weights for Normal mode: Instant 20%, Short-term 30%, Long-term 25%, Peak-hour 15%, Confidence 10%.
  - Horizon weights for Peak mode: Instant 10%, Short-term 25%, Long-term 25%, Peak-hour 25%, Confidence 15%.
  - Guarantees rock-solid 55 MB/s node outranks 100 MB/s peak node with stalls.
- **Degradation & Health State Machine (`metrics.go`)**:
  - Added anti-jitter debouncing: requires 3 consecutive degraded occurrences to switch to `DEGRADED`, and 3 consecutive successes to restore `HEALTHY`.
  - Added `StabilityGrade` (`STABLE`, `FLUCTUATING`, `DEGRADED`, `UNSTABLE`, `FAILED`).
  - Added `RouteRecommendation` (`BEST`, `GOOD`, `USABLE`, `DEGRADED`, `AVOID`, `FAILED`) and human/machine-readable `recommendation_reasons`.
- **EWMA Failure Pressure & Decay (`ewma.go`)**:
  - Added `RecordFailure(now)`: applies failure degradation pressure, forcing exponential decay of EWMA speeds so dead routes immediately lose top ranking.
- **Route Selection & Atomic Persistence (`history.go`)**:
  - Upgraded `GetBest`: filters out `FAILED`/`FAILING`, applies 25% discount to `DEGRADED` and 30% to `RECOVERING`, prioritizes `PeakHourScore` during peak hours, and resolves ties using multi-level tie-breaking (`EffectiveScore` > `P10Speed` > `Jitter` > `PacketLoss` > `RTT`).
  - Fixed nested lock deadlock bug in `RouteStore`.
  - Added atomic Windows-safe snapshot saving with `.tmp` write, `.bak` rotation, and backward-compatible schema loading.
- **REST API Subroutes & Enriched Payload (`api.go`)**:
  - Subroutes: `/api/routes/{ip}/history`, `/api/routes/{ip}/peak`, `/api/routes/{ip}/samples`.
  - Enriched JSON payloads with `speed.p10`, `speed.median`, `speed.avg`, `speed.min`, `stalls`, `stability_grade`, `recommendation`, `reasons`.
- **Web UI & CLI Upgrades (`index.html`, `scanner.go`, `main.go`)**:
  - Updated to v2.1.0, displaying P10 speed, stall counts, recommendation badges, and CSV export with P10 columns.
  - Added `-v` / `-version` flag in CLI.


### Enhancements
- **EWMA MinSpeed Integration**: Added `MinSpeed` tracking into both short-term and long-term EWMA snapshots (`RouteEWMATracker`), providing direct buffer-underrun indicators for continuous video streaming scenarios.
- **Scoring Engine Polish**: Updated `ShortTermScore` and `LongTermScore` to incorporate smoothed `EWMA MinSpeed` instead of raw instantaneous minimums.
- **Version Bump**: Updated version string across CLI banner, Web UI header, Daemon banner, and REST API (`/api/health`).

## v2.0.0 (2026-09-07)

### Major Architecture Upgrade: Route Quality Probe
- **Architectural positioning**: Upgraded CFST from a one-time speedtest tool to a continuous Route Quality Probe (`Route Quality Probe / 线路质量检测器`). Strict separation of concerns: CFST measures and emits `RouteMetrics`, while GoPass makes routing decisions and GOWAY provides high-speed tunneling.
- **Unified RouteMetrics**: Structured data model output containing IP, Port, Colo, RTT, PacketLoss, Jitter, DownloadSpeed, SingleSpeed, MinSpeed, Stability, LoadLatency, HandshakeSuccess, Multi-horizon Scores, EWMA metrics, and Health state.
- **Dynamic Multi-Horizon Scoring**:
  - `InstantScore`: single-measurement instant quality.
  - `ShortTermScore`: smoothed short-term EWMA (~5-15 min window).
  - `LongTermScore`: long-term baseline minus peak-hour historical penalties.
  - `FinalScore = Instant*0.40 + ShortTerm*0.35 + LongTerm*0.25` (configurable weights).
  - Configurable Normal Mode vs Peak Mode presets.
- **EWMA (Exponential Weighted Moving Average)**: Dual-horizon EWMA for Speed, Latency, Loss, Jitter, and Stability, eliminating transient fluctuation bias without storing infinite raw data.
- **Multi-Window History & 24h Peak Hour Matrix**:
  - In-memory real-time sliding windows (5m, 15m, 1h, 6h, 24h).
  - 24-hour dimension statistics (00..23) tracking failure rates, min speed, and average throughput across diurnal cycles (learning evening congestion patterns).
  - Periodic background state snapshot persistence (`cfst_state.json`).
- **Route Health State Machine**:
  - `HEALTHY`: high quality, low jitter, zero packet loss.
  - `DEGRADED`: speed drop >30% from baseline, or packet loss >15%, or jitter >25ms.
  - `FAILING`: 1-2 consecutive probe failures.
  - `FAILED`: 3+ consecutive failures.
  - `RECOVERING`: requires 3 consecutive successful recovery probes before re-entering HEALTHY.
- **Tiered Background Probe Scheduler**:
  - Tier-based scheduling: Active (high-frequency), Standby (medium-frequency), Candidate (low-frequency), Failed (recovery probes).
  - 5-layer probe pipeline: L1 TCP Ping -> L2 WSS Handshake -> L3 Quick Speed -> L4 Full Speed -> L5 Load Latency.
  - Bandwidth protection: strictly limits concurrent speed tests (max 1) to avoid test traffic interfering with actual user network quality.
- **Local GoPass REST API (`127.0.0.1:9876`)**:
  - `GET /api/health`: service health, uptime, score mode, route counts.
  - `GET /api/routes`: filtered route listing with RouteMetrics.
  - `GET /api/routes/best`: top-ranked healthy routes.
  - `GET /api/routes/metrics`: ultra-lightweight summary array for high-frequency GoPass polling.
  - `GET /api/routes/{ip}`: full history, EWMA, and Peak Hour matrix for a route.
  - `POST /api/routes/tier`: GoPass updates route tier (ACTIVE / STANDBY).
  - `POST /api/probe`: trigger immediate on-demand probe.
  - `GET /api/config` & `POST /api/config`: dynamic tuning of weights, modes, and intervals.
- **100% Backward Compatibility**:
  - Original CLI workflow (`cfst.exe`) preserved.
  - Web UI (`http://127.0.0.1:9876`) and SSE live testing preserved.
  - CSV export (`result_colo.csv`) preserved.
- **New CLI Flags**:
  - `-daemon`: Run as continuous Route Quality Probe daemon.
  - `-api-addr`: Custom API bind address (default `127.0.0.1:9876`).
  - `-active-interval`, `-standby-interval`, `-candidate-interval`, `-failed-interval`: Configurable probe intervals in seconds.
  - `-mode`: Scoring mode (`normal` or `peak`).
  - `-state`: State cache JSON file path.

## v1.8.6 (2026-08-25)

### Features

- **goway wss handshake verification (enabled by default)**: during the ping
  scan, each candidate IP is verified with a real TLS WebSocket upgrade
  handshake against the goway fake host (`colo.4467107.xyz`). IPs that fail the
  handshake (e.g. Cloudflare 403) are filtered out automatically, so scan
  results only contain IPs that work with goway.
- New `-wsshost` flag to customize or disable the check (pass `-wsshost=""`
  to fall back to plain TCP ping behavior).

### Notes

- The default wss fake host is `colo.4467107.xyz`; override it with
  `-wsshost=<your-host>` if your goway upstream path/host differs.
