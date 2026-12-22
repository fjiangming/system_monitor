# Cloudflare 部署说明

本目录把现有 Go 监控面板部署为 Cloudflare Container，由一个 Durable Object
作为单例入口管理。Linux 探针仍然运行在被监控主机上，通过 Worker HTTPS 地址
主动连接面板。面板容器不挂载 Docker Socket，也不接受远程 Shell 或任意命令。

## 先看结论

- 可以不再准备一台长期运行的面板服务器。
- Cloudflare Container 不是永久虚拟机，本地文件系统可能被回收或替换。
- `monitor.db` 和 `identity.key` 会每 60 秒打包上传到私有 R2，并在新实例启动
  时自动恢复。
- 非优雅强制终止最多可能丢失最近约 60 秒的写入；R2 失败时不会自动变成永久
  存储，所以仍需要额外备份。
- 压缩后的状态包上限为 90 MiB。数据库接近上限时，必须先降低数据保留期。

## 前置条件

需要准备：

1. Cloudflare Workers Paid，并且账号已开通 Containers。
2. 有权限部署 Worker、创建 R2 bucket。
3. Git、Node.js/npm，以及运行中的 Docker daemon。Docker 只用于首次构建镜像，
   部署后的容器不会获得 Docker Socket。
4. 一个没有公开访问权限的 R2 bucket，名称必须是
   `system-monitor-state`。

如果还没有 bucket，部署时执行：

```sh
npx wrangler r2 bucket create system-monitor-state
```

## 快速部署

这是最短的完整路径。在有 Docker 的机器上执行：

```sh
git clone --branch cf https://github.com/fjiangming/system_monitor.git
cd system_monitor/cloudflare

npm install -D wrangler
npx wrangler login
npx wrangler r2 bucket create system-monitor-state
npm run check
npx wrangler deploy
```

如果 bucket 已存在，跳过创建 bucket 的命令即可。首次部署会构建并上传 Go
镜像，可能需要几分钟；完成后命令输出会给出 `workers.dev` 地址。

没有 Docker 时不能完成首次 Container 部署。可以把同样的步骤放到一台有 Docker
的 CI runner 或管理机上，但当前仓库没有配置自动部署所需的 Cloudflare token，
因此不存在无需账号授权的一键部署。

## 详细部署步骤

### 1. 准备 Cloudflare 账号和源码

在 Cloudflare Dashboard 中确认 Workers Paid/Containers 可用，然后检出 `cf`
分支：

```sh
git clone --branch cf https://github.com/fjiangming/system_monitor.git
cd system_monitor/cloudflare
```

不要把 R2 bucket 设为公开，也不要把 Container 的 18080 端口映射到公网。

### 2. 安装 Wrangler 并登录

```sh
npm install -D wrangler
npx wrangler login
```

登录浏览器中选择正确的 Cloudflare 账号。部署前先做语法和配置检查：

```sh
npm run check
npx wrangler deploy --dry-run --containers-rollout=none
```

`--containers-rollout=none` 只用于无 Docker 的配置预检查，不会部署容器；正式
部署不要带这个参数。

### 3. 创建私有 R2 bucket

```sh
npx wrangler r2 bucket create system-monitor-state
```

`wrangler.toml` 中的 `STATE_BUCKET` 绑定已经指向该 bucket。不要修改 bucket 名称、
绑定名或启用公开访问；已有数据需要先备份再迁移。

### 4. 构建并部署面板

确认 Docker daemon 正在运行，然后执行：

```sh
npx wrangler deploy
```

这会创建一个单例 Durable Object 和一个 Container 应用。Worker 只暴露 HTTPS
入口，不暴露源站端口。请记录部署版本，便于回滚。

### 5. 完成首次初始化

1. 打开部署输出的 `https://<name>.<account>.workers.dev`。
2. 首次容器启动时会在 Cloudflare Worker/Container 日志打印一次性初始化码，
   从 Dashboard 日志中复制该码。
3. 在网页中创建管理员账号，密码至少 12 字节。
4. 展开“反向代理设置”。
5. “对外访问地址”填写完整的 Worker URL，必须包含 `https://`，不要附加路径。
6. “受信任代理 IP/CIDR”填写 `auto`。
7. 保持监听地址 `0.0.0.0:18080`、TLS 模式“反向代理”、默认数据目录不变。

启用 Cloudflare 状态桥后，程序会拒绝修改上述固定值。保存后重新打开页面，
确认登录成功，并访问：

```sh
curl -i https://<你的-worker地址>/healthz
```

应返回 HTTP 200 和 `{"status":"ok"}`。

### 6. 接入被监控主机

在面板的“服务器与探针”中创建服务器并生成一次性 Linux 接入命令，然后在被
监控主机执行并启动探针服务。顺序必须是：

1. 先部署并验证面板。
2. 再升级或重新接入探针。

不要让新版本探针先于面板升级，否则可能出现协议字段不兼容。

### 7. 绑定自定义域名（可选）

先确认 `workers.dev` 地址稳定可用，再在 Cloudflare Dashboard 中添加 Worker
Custom Domain。绑定完成后，回到面板把“对外访问地址”改成自定义域名，并保持
`auto` 代理信任。不要把自定义域名直接指向 18080，也不要再建立独立源站入口。

## 是否能持久化运行和保存数据

### 运行持久化

可以长期运行，但语义不是“永远占用一台 VM”：

- Durable Object 固定使用一个单例名称，保证面板只有一个逻辑实例。
- 容器被停止后，下一次请求会拉起它；Durable Object 每 5 分钟也会尝试确保
  容器运行。
- 容器设置了最长 6 小时的不活跃超时，Cloudflare 可以回收闲置实例以节省资源。
- 新实例启动会先等待 `/healthz` 就绪，再转发用户请求。

因此停止和重新启动是预期行为，不代表服务丢失。真正需要关注的是下面的数据
持久化机制。

### 数据持久化

| 数据 | 处理方式 |
| --- | --- |
| `monitor.db` | 每 60 秒使用 SQLite `VACUUM INTO` 生成一致性快照并上传 R2。 |
| `identity.key` | 与数据库一起上传，恢复时必须成对存在。 |
| 新实例启动 | 从私有 R2 下载 gzip 包，校验归档内容和 SQLite 完整性后再打开数据库。 |
| 本地已有部分文件 | 不会被远程状态覆盖，避免错误恢复破坏本地状态。 |
| 优雅退出 | 收到退出信号时会尝试额外同步一次。 |
| 强制终止 | 可能丢失最后一次成功上传之后的写入，通常不超过约 60 秒。 |
| 容量 | 压缩状态包最多 90 MiB，过大时需降低历史、日志和流量保留期。 |

R2 是实际持久化层，不是内存数据库副本。请使用应用内的手动备份功能保留第二
份备份，并在修改保留期或删除 bucket 前测试恢复。若 R2 连续上传失败，程序只会
记录错误，容器临时磁盘无法替代 R2。

## 查看时是否能拿到精确数据

网页每 10 秒刷新一次 `/api/state`，但刷新页面不会临时唤醒探针并重新采集。探针
默认每 30 秒采样一次（可在服务器设置中调整），所以页面显示的是“最后一次有效
采样”，不是打开页面这一秒的实时读数。服务器详情会显示最后采样时间；超过失联
阈值后状态会标为过期或离线，不会继续把旧快照伪装成健康。

| 数据 | 精确性和限制 |
| --- | --- |
| 主机 CPU | 由两次 `/proc/stat` 累计计数器差值计算，是采样区间平均值；首个样本没有有效 CPU 百分比，探针中断或计数器重置时会出现空缺。 |
| 主机内存 | 采样瞬间的 `MemTotal - MemAvailable`，不包含 swap，也不是页面打开瞬间的值。 |
| 磁盘和 inode | 采样瞬间的 `statfs` 结果；短时尖峰可能发生在两次采样之间。 |
| Docker 容器 CPU/内存 | Docker 一次性 stats 与前一采样的累计值计算；首个容器样本没有 CPU 速率，容器重启或计数器回退会使该段不可用。内存是扣除可回收 cache 后的 working set。 |
| 容器健康 | 只反映 Docker healthcheck 和已配置的探针侧 HTTP 检查；没有 healthcheck 的容器不能证明业务健康。 |
| 网络速率 | 由 Linux 内核网卡计数器在两次采样间的差值计算，是区间平均速率，不是瞬时速率。 |
| 网络字节累计 | 新版探针产生完整计数器区间时，按原始收发字节差值累计；网卡消失、重建、计数器回退、探针长时间离线会标记为缺口，不会补零或用速率猜测。 |
| 流量包/丢包/错误 | 当前用于展示最近采样的速率；精准时间范围账本主要保证收发字节，不能把未覆盖区间的包、丢包、错误伪造成精确总量。 |
| 开机以来流量 | 使用当前内核累计计数器，网卡重建或计数器重置后会从新基线开始，页面会保留该限制说明。 |
| HTTP 检查 | 只记录检查执行时的 HTTP 状态；面板侧检查从 Cloudflare Container 出站，探针侧检查从被监控主机出站，两个网络路径可能不同，检查不自动跟随重定向。 |

流量自定义范围只有在账本完整覆盖整个范围时才标记“精确”；存在缺口时只汇总
已知完整区间，并明确显示未覆盖秒数。老数据库没有区间边界的历史流量会明确标
记为估算。普通指标默认只保留 7 天，精准流量账本单独保留，网页趋势图仍只展示
最近有限数量的采样点。探针离线期间不会补采样，因此历史曲线和流量账本会有真实
缺口，而不是伪造连续数据。

## 更新、回滚和故障恢复

每次更新都先更新面板，再更新探针：

```sh
git pull --ff-only origin cf
npm install -D wrangler
npm run check
npx wrangler deploy
```

如果新版本异常，在 Cloudflare Dashboard 回滚 Worker 版本，确认面板健康后再
处理探针。不要先升级探针。

如果 R2 状态对象丢失，面板会作为全新安装启动并显示新的初始化码，不会凭空恢复
旧账号和探针身份。此时应从应用手动备份恢复，而不是删除或重建 bucket。若状态
包超过 90 MiB，先在面板降低数据保留设置，等待下一次成功同步，再重新部署。

## 安全风险分析

### Cloudflare 部署不会暴露什么

- Container 不挂 Docker Socket，因此外部请求不能直接控制宿主机 Docker。
- Worker 只把请求转发到内部 Container 端口，18080 不作为公网源站开放。
- R2 bucket 没有公开绑定，状态对象只能由 Worker 内部状态网关访问。
- 状态网关只接受固定的 GET/PUT 路径、校验归档成员、SQLite 完整性和 90 MiB
  大小上限。
- Worker 会覆盖客户端提交的 `Host`、`X-Forwarded-*` 等转发头，避免伪造 HTTPS
  或跨域来源；`auto` 只信任到达 Container 的私有网络对端。
- 监控程序本身不提供远程 Shell、任意命令执行、文件上传或 Docker TCP API。

### 仍然存在的风险

1. **面板账号被盗**：攻击者可读取监控数据、通知配置，并使用面板允许的管理
   操作。必须使用强密码、只给必要人员账号，并在 Cloudflare 侧启用 Access、
   MFA 或 IP 限制（如你的访问场景允许）。
2. **应用漏洞或依赖漏洞**：Worker 仍是互联网入口。保持分支更新，关注 Cloudflare
   日志和异常请求，不要把管理 URL 公开传播。
3. **通知凭据泄露**：飞书、SMTP、Webhook 等凭据保存在加密数据库中，但管理员
   账号被攻破后仍可能被读取或滥用；应使用最小权限的通知凭据并定期轮换。
4. **探针主机风险**：探针运行在被监控 Linux 主机上，需要访问 Docker Socket 才
   能监控/重启容器。探针本身不接受远程 Shell，但如果探针主机或其身份文件被
   攻破，攻击者可能以该探针权限执行允许的监控操作。
5. **Cloudflare/R2 账号风险**：Cloudflare API token 或账号被盗，攻击者可能修改
   Worker、读取 R2 或替换镜像。部署 token 应使用最小权限、短期有效，并放在 CI
   Secret 中，不要写入仓库。
6. **数据回退窗口**：强制终止、R2 暂时故障或删除 bucket 可能导致最近同步后的
   数据丢失；这不是传统服务器磁盘级持久化的等价物。
7. **出站网络和费用风险**：容器开启出站互联网是为了 HTTP 检查和通知发送。它
   没有公网入站端口，但如果应用或依赖被攻破，仍可能尝试向外连接或产生额外用量；
   Cloudflare 边缘可吸收大部分攻击流量，但 Worker/Container/R2 仍可能产生计划内
   费用，应配置用量告警。

### 风险结论

部署到 Cloudflare 后，攻击者不能因为“知道 Worker URL”就直接获得服务器 Shell
或 Docker 控制权；Cloudflare 的边缘网络还会隐藏源站 IP。但 Worker 仍是公开的
管理面板，账号、应用漏洞、Cloudflare 凭据和探针主机是主要攻击面。建议至少：

- 使用强管理员密码和 MFA/Cloudflare Access；如果 Access 放在 Worker 前面，必须
  同时为探针 API 配置 service token 或明确的绕过规则，否则会阻断探针主动连接。
- R2 保持私有，token 使用最小权限。
- 面板和探针按“先面板、后探针”顺序更新。
- 定期导出手动备份并验证恢复。
- 监控 Cloudflare Worker 日志、登录失败和异常通知行为。

## 本地检查

```sh
npm run check
```

实际部署需要 Cloudflare 账号和 Docker，因此不会由仓库测试自动执行。
