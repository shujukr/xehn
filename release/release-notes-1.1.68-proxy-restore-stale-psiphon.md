# XEHN 1.1.68 — 修好之后代理没挂回去、孤儿 Psiphon 占住数据目录锁

## 一句话

1.1.67 的 fail-open 让故障期间不再全机断网，但它有另一半没写完：**修复成功后代理
不再挂回**。加上 Psiphon 孤儿进程会锁死数据目录，导致连不上。这一版把两条都补齐。

---

## 一、故障修好后，系统代理一直是关的

### 症状

2026-12-12 02:02 的日志：

```
02:02:47 隧道故障：已临时关闭系统代理，本机先走直连；修复成功后会重新接管
02:02:59 Psiphon 已重启 (pid 10208, socks 127.0.0.1:63154)
02:02:59 Psiphon 重启后数据面已恢复
02:03:09 系统代理已关闭，本次会话不再经过代理（隧道仍在运行，可在设置里重新开启）
```

隧道 02:02:59 就好了，但代理一直没回来。**到早上 08:21，6 小时里浏览器全是直连**，
窗口还显示「已连接」。表现就是「感觉不稳定」——网页时快时慢、境外站点打不开。

### 根因：两层

**第一层：Psiphon 重启路径不挂代理。**

只有走 `startAndVerify()` 的修复会重新 `SetSystemProxy()`。而 Psiphon 会话的修复是
`restartPsiphon()`——只重启 sidecar，不碰 WinINET。fail-open 关掉的代理就这样留在了关闭状态。

**第二层：守护把自己的动作误判成用户意图。**

下一轮循环看到「代理是关的」，走了 `!SystemProxyPointsElsewhere` 分支。这个分支本意是
「用户手动关了代理，别跟他较劲」，但它分不清：

| 情形 | 该怎么办 |
|---|---|
| 用户关的 | 不要偷偷打开 |
| 我 fail-open 关的 | 必须自己打开 |

两种在注册表里长得一模一样。1.1.67 没有记录「是我关的」，于是按用户意图处理，
永远不挂回。

### 修法

1. `failOpenHostProxy()` 返回 `bool`，告诉调用方「我确实把代理关了」。
2. 守护循环用 `failOpenOwned` 记住这件事。
3. 代理为关且 `failOpenOwned` 为真时，**隧道一通就调 `restoreHostProxyAfterRepair()` 挂回**。
4. 新增 `restoreHostProxyAfterRepair()`，接进每一条修复成功路径：
   - OpenVPN 中继轮换成功
   - Psiphon underlay 重建成功（两个分支）
   - Psiphon sidecar 重启成功
   - 普通端点轮换成功（缓存 + 重新扫描两个分支）

`restoreHostProxyAfterRepair()` 只在「代理是关的」时写。指向别的程序就不动——那是
take-back 逻辑的事，抢回来会重新引发互相覆盖。

---

## 二、孤儿 Psiphon 占住数据目录锁，连接直接失败

### 症状

08:24 的日志：

```
08:24:50 underlay 数据面可用，启动 Psiphon（上游 socks5://127.0.0.1:7891）…
基础端点 8.6.112.189:2408: psiphon socks not ready: psiphon process exited before SOCKS was ready
```

5 个基础端点全失败。日志读起来像网络问题，实际是本地进程问题。

### 根因

`psiphon-tunnel-core` 对 `<dataRoot>/datastore/psiphon.boltdb` 持有**排他 bolt 锁**，
生命周期是整个进程。02:02 那次重启启动的 psiphon（PID 10208）一直活着，
而 `state.json` 里的 `psiphon_pid` 是空的。

于是新连接启动的 psiphon 拿不到锁，一秒内退出，`WaitForSocks` 报
「exited before SOCKS was ready」。

`restartPsiphon()` 清理旧进程靠的是 `state.PsiphonPID`：

```go
if prev, err := loadState(); err == nil && prev.PsiphonPID > 0 {
    stopRecordedPsiphon(prev)
}
```

pid 为空就整个跳过，孤儿留在原地。

### 修法

三处都加按镜像路径清理（`core.KillStaleCores` 会逐个校验 exe 路径，不会误杀复用 pid）：

| 位置 | 作用 |
|---|---|
| `Psiphon.Start()` | 最后一道防线：所有启动都走这里 |
| `restartPsiphon()` | 修复路径，启动前清理 |
| `stopRecordedPsiphon()` | 原来 pid 为 0 就直接 return，现在仍按路径扫 |

清理后等 300ms，让内核释放锁再启动。

---

## 三、实测

### 场景 A：杀掉核心，走 underlay 重建路径

```
08:31:07  watchdog: core exited; system proxy restored (ProxyEnable=0)
08:32:09  设置系统代理… → 已切换到 8.35.211.15:2408
```

结果：`ProxyEnable=1`、`ProxyServer=127.0.0.1:7890`、`gstatic=204`。

### 场景 B：孤儿进程清理

启动前 `psiphon.exe` 有两个实例（02:02 的孤儿 + 当前会话的）。新版本启动后：

```
psiphon.exe: 仅 1 个实例，parent = guard pid
```

`state.psiphon_pid` 与实际进程一致，没有孤儿。

### 分流仍然正常

```
gstatic=204
baidu=200
baidu dns -> 180.101.49.44, 180.101.51.73
```

---

## 四、回归测试

| 测试 | 锁住的行为 |
|---|---|
| `TestRestoreHostProxyAfterRepair` | 修复成功后必须把代理挂回 |
| `TestRestoreHostProxyLeavesForeignProxyAlone` | 代理属于别的程序时不许抢 |
| `TestFailOpenReportsOwnership` | fail-open 必须报告「是我关的」 |
| `TestFailOpenSilentForTunAndNoProxy` | TUN / -no-proxy 不动代理 |
| `TestRestartPsiphonSweepsUnrecordedOrphans` | 修复路径必须清理未记录的孤儿 |
| `TestStopRecordedPsiphonSweepsByImage` | pid 为 0 时也要按路径清理 |
| `TestPsiphonStartReapsBeforeTakingTheLock` | 启动前必须清理，且在拉起进程之前 |

前两条和 Psiphon 两条做过负向验证：去掉修复后测试立刻失败。

---

## 五、仍然存在的限制

1. **系统代理模式仍是全机接管**。要按程序分流需要 TUN + `PROCESS-NAME`。
2. **fail-open 期间境外站点不可用**，这是设计：先保国内和本机服务。
3. **Psiphon 数据目录锁是进程级的**。如果 psiphon.exe 卡在不可中断状态，
   清理会失败，此时只能重启程序。
