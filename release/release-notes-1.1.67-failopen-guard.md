# XEHN 1.1.67 — 代理故障不再拖垮全机、守护不再自己杀会话

## 一句话

系统代理模式下核心一死，全机所有程序跟着断网；而守护还把「代理被别的软件抢走」
当成隧道死亡，主动把仍然健康的会话杀掉。这一版让故障期间先恢复直连，
并让守护只修不杀。

---

## 一、为什么「代理软件出问题，所有程序都断线」

这不是分流配错，是系统代理模式的耦合。

`capture_mode = proxy` 时，程序把 WinINET 设成：

```
ProxyEnable = 1
ProxyServer = 127.0.0.1:7890
ProxyOverride = <local>
```

所有读系统代理的程序（浏览器、微信、Office、各种更新器）连接都会先交给 7890。
国内站点虽然最终 `DIRECT` 出站，但**第一步仍然是 7890**。

所以核心进程一死：

1. 7890 不再监听；
2. 注册表仍指向 7890；
3. 每个程序连 7890 得到 `actively refused`；
4. 表现就是「代理软件坏了，整台电脑没网」。

### 修法：故障时先放开，修好再挂回

新增 `failOpenHostProxy()`，在守护判定需要重建隧道时调用：

- 按 `state.json` 里的 `proxy_snapshot` 还原用户原来的代理设置；
- 没有快照就关掉系统代理（`ProxyEnable=0`）；
- 本机立即恢复直连，国内站点继续可用；
- 修复走完 `startAndVerify()` 会重新 `SetSystemProxy()`，代理自动挂回。

对 TUN、`-no-proxy`、代理写入被安全软件拦截的会话不做任何动作——它们本来就没占用 WinINET。

### 核心崩溃的瞬间也要放开

`watchdog` 原来只处理「客户端先死」。「核心先死」只打印一行就退出：

```
watchdog: core pid 11796 exited first (rotation or disconnect) - retiring
```

现在同一分支调用 `failOpenIfCoreGone()`，在端口消失的那一刻就还原代理，
不用等客户端下一次 10 秒健康检查。

---

## 二、守护把「代理被抢占」当成隧道死亡

12-10 21:57 的日志：

```
21:57:35 [guard] 系统代理被其它程序改动，已恢复（第 1 次）
21:57:45 [guard] 系统代理被其它程序改动，已恢复（第 2 次）
21:57:55 [guard] 系统代理被其它程序占用，无法恢复：结束本次会话
21:57:55 [guard] 所有备用端点均无法恢复：正在恢复系统代理并停止核心
```

隧道当时是通的。`proxyTakebacks` 上限为 2，用完就 `giveUp()`：停核心、还原代理。
守护自己制造了这次「断线」。

### 修法

1. **不再永久放弃**：`proxyTakebackDue()` 允许 3 次立即重试，之后每 2 分钟再试一次。
   对方程序退出后能自动接管回来。
2. **先验证隧道再下结论**：抢占期间先 `checkDataPlane()`。
   - 隧道正常 → 保留会话，只记一条日志；
   - 隧道也死 → 才进入修复流程。
3. **不跟用户较劲**：用户手动关掉代理时（`SystemProxyPointsElsewhere` 为 false），
   只提示「本次会话不再经过代理」，不偷偷改回去。

---

## 三、自动重连只成功一次

`giveUpAndMaybeReconnect` 重建会话后直接 `return`，守护进程随之结束。
于是第一次自动恢复之后，新隧道没有任何 watcher，几小时后彻底断线也没人管。

现在函数返回是否恢复成功，5 处死路改成：

```go
if giveUpAndMaybeReconnect(logf) {
    continue
}
```

守护保留 health-owner claim，继续盯新会话。GUI 侧同一处 `giveUp` 也换成带重连的版本。

---

## 四、重连后出口被悄悄换回 WARP

`reconnectAfterGiveUp` 只传 `-p`，没有 `-psiphon` / `-openvpn`。
重连后隧道看起来正常，出口 IP 却从 Psiphon / VPN Gate 变回 Cloudflare。

抽出 `reconnectArgs()` 按 state 回放：

| state 字段 | 回放参数 |
|---|---|
| `proto` | `-p` |
| `psiphon_mode` / `psiphon_region` | `-psiphon` / `-psiphon-region` |
| `openvpn_mode` / `openvpn_region` | `-openvpn` / `-openvpn-region` |
| `tun` | `-tun` |
| `proxy_mode` | `-route` |
| `mixed_port` / `api_port` | 同名参数 |
| `no_proxy` | `-no-proxy` |

两个出口互斥，OpenVPN 优先（与 connect 一致）。

---

## 五、失效的固定端点会中断整个连接

`settings.json` 里的 `pin` 指向一个已经消失的端点时，`pickForced` 找不到就
`return error`，整个连接直接中断——表现是「点连接几次都没反应，换个协议才连上」。

修法：`pinnedOrFallback()`。pin 存在时仍然优先；不存在时打一行日志并降级为自动选择，
让正常的端点轮换继续跑。

```
[connect] 固定端点 8.39.125.141:2408 不在本次扫描结果中（可能已失效），改用自动选择
```

---

## 六、命令行 connect 不读 settings.json

`clientSettings.apply()` 只被 GUI 调用。CLI 从 flag 默认值构造 options，`proxyMode` 恒为空，
于是命令行会话渲染出「全局代理 + 全量 8.8.8.8」，没有 `GEOSITE,cn,DIRECT`，也没有
`nameserver-policy`。

修法：`inheritSettingsForRun()`，只填充**未显式传入**的项，显式 flag 永远优先。

---

## 七、修复预算被一个死端点吃光

`repairOpenVPNOnce` 的两层循环共享 `maxAttempts`。4 次尝试全部打在同一个基端点上，
缓存里另外 4 个基端点一个没试。

修法：`maxAttempts` 4 → 8；`isHandshakeTimeout()` 判定同一基端点连续 2 次握手超时就换下一个。

---

## 八、顺带修掉的上游测试缺陷

`TestPaintPrimitivesUseTheBrushCache` 用 `"\n}\n"` 找函数结尾。Windows 上
`core.autocrlf=true` 检出成 CRLF，这个搜索永远失败——纯净的上游 1.1.66 在 Windows
上跑这条测试同样红。改成先归一化换行再切片。

---

## 九、实测

连接成功（WireGuard + Psiphon，出口 `64.227.156.222`）后直接杀核心：

| 时刻 | 现象 |
|---|---|
| 09:08:06 | watchdog：`core exited; system proxy restored to the pre-connect state`；`ProxyEnable=0` |
| 09:08:14 / 24 / 34 | 守护连续 3 次探测失败（7890 已关） |
| 09:08:49 | 守护重建基础协议 + Psiphon，新核心 PID 11904 |
| 09:08:53 | 数据面验证通过，`ProxyServer=127.0.0.1:7890` 重新生效 |

验证：

```
gstatic=204      # 隧道恢复
baidu=200        # 国内直连
DIRECT 29 / PSIPHON 14 / WARP 1   # 分流仍生效
```

只杀 GUI（守护保留）时，watchdog 在 1 秒内完成清理，代理还原为 `ProxyEnable=0`。

**断网窗口**：从「无限期」变成 0 秒（代理立即放开）。
**隧道恢复**：约 47 秒。

---

## 十、回归测试

| 测试 | 锁住的行为 |
|---|---|
| `TestFailOpenRestoresHostProxy` | 隧道故障时 WinINET 必须离开死端口 |
| `TestFailOpenLeavesTunAndNoProxyAlone` | TUN / -no-proxy / 写入被拦截时不动代理 |
| `TestWatchdogFailsOpenOnCoreExit` | watchdog 的核心退出分支必须 fail-open |
| `TestProxyTakebackNeverExpires` | 代理被抢占的重试永不永久放弃 |
| `TestReconnectKeepsExitShape` | 重连必须回放 Psiphon / OpenVPN 出口 |
| `TestReconnectSurvivesGiveUp` | 重连成功后守护继续循环，不退出 |
| `TestPinnedOrFallback*` | 失效 pin 降级而不是中断连接 |
| `TestConnectCLIInheritsSplitPreset` | CLI connect 继承分流预设与 DNS |

前四条做过负向验证：去掉修复后测试立刻失败。

---

## 十一、仍然存在的限制

1. **系统代理模式仍是全机接管**。要「只有指定程序走隧道」，需要 TUN + `PROCESS-NAME`
   规则，或不开系统代理、让目标程序手动指向 7890。
2. **`ProxyOverride` 只有 `<local>`**。局域网地址（如 `192.168.x.x`）也会经过 7890，
   虽然 mihomo 会 DIRECT 出站，但多一跳。
3. **隧道恢复期间境外站点不可用**。fail-open 只保证国内和本机服务不断，境外站点要等隧道回来。
