# Gridline 后端

首个可运行版本提供令牌认证、租户资源读取和管理员额度管理。在线任务队列见文末；模拟工作台仍可独立访问。真实账本入口位于集群资源页的「连接在线账本」。OpenAPI 契约位于 ../api/openapi.yaml。

## 本机启动

在 backend 目录使用 Go 1.27.4。以下命令首次初始化一个私有数据目录；已有数据库可直接运行最后一行。初始化账号为两个租户的管理员，以及仅属于 alpha 的成员。每个租户初始持有 0 槽。

```sh
umask 077
mkdir .local && openssl rand -hex 32 > .local/admin.token && openssl rand -hex 32 > .local/member.token
GRIDLINE_ADMIN_TOKEN="$(cat .local/admin.token)" GRIDLINE_MEMBER_TOKEN="$(cat .local/member.token)" go run ./cmd/platform init -db .local/platform.db -slots 2
go run ./cmd/platform serve -db .local/platform.db
```

前端在 web 目录执行 pnpm dev，将 /api 代理至 127.0.0.1:8080。打开前端的 /#/ledger，在 macOS 可用 `pbcopy < .local/admin.token` 复制管理员令牌。浏览器内存保存登录态，刷新后重新输入。用成员令牌登录只显示 alpha 的额度。安装迁移嵌入二进制，migrate、init 和 serve 使用相同版本的 schema。init 仅能对空账本执行一次。

## 验证

在 backend 目录执行 `go test -race ./...`、`go vet ./...`。两个并发请求用同一版本争最后一个槽，检查一方成功，另一方收到版本冲突；刷新后再申请得到余额不足。测试还检查普通成员权限、幂等更新审计计数及数据库重新打开后的状态。

CPU 基线可在仓库根执行 `python3 workload/dot.py`。云端验收时从 workload 目录构建镜像并装入目标节点或推送到可达镜像仓库，按实际镜像地址更新 deploy/examples/cpu-job.yaml。在演示 namespace 执行以下命令：

```sh
kubectl apply -f deploy/examples/cpu-job.yaml -n "$NS"
kubectl wait --for=condition=complete job/gridline-baseline -n "$NS" --timeout=2m
kubectl get pod -n "$NS" -l task_id=baseline -o wide
kubectl logs -n "$NS" job/gridline-baseline
```

点积样例预期得到 1000000。此清单用于手工集群基线，自动创建 Job 时使用文末的 Kubernetes 执行模式。

## 在线任务队列

在线账本登录后选择任务租户。任务、幂等键及每次执行均保存在同一 SQLite 文件。可以提交一个需要 1 槽的任务，在额度为 0 时观察排队，再增配至 1。默认等待 8 秒后，本机控制面内的固定 CPU 执行器完成点积并归还预留。0 槽任务可独立执行。可以选择首次失败，随后重试并核对两次执行历史。原模拟工作台保留独立演示数据。

默认执行模式为单实例 local CPU，CPU/内存请求会持久化；Kubernetes 模式将其写入 Pod 资源配置。服务重启后按持久化的开始时间恢复，若计算完成而终态事务尚未提交，允许重新计算无副作用的点积；每次执行只会预留和释放一次。集群额度卡片通过“刷新”读取最新快照，任务表每两秒更新。

POST /api/tenants/{tenant}/tasks 使用 Idempotency-Key；接受 name、cpu_m、memory_mib、gpu_count、priority（0 低、1 普通、2 高）以及 parameters 对象（n、duration_seconds、fail_first）。GET 列表支持 limit 和 offset，详情返回执行历史。取消及重试请求携带 attempt_no，过期请求返回 409。

浏览器联调回归位于 web/e2e/live-queue.spec.ts。在 web 目录执行 `pnpm exec playwright test`，需要 Go 工具链和 Playwright Chromium。用例临时构建服务，使用独立数据库和随机令牌，覆盖零额度排队、管理员增配、第一次失败、重试成功及终态释放。

## Kubernetes 执行模式

控制面默认使用 local 执行器。切换前等待有效预留归零，停止旧进程，并保持使用同一数据库和目标集群。尚在平台队列里的任务在下次准入时绑定执行器。历史本地运行记录保留原执行模式。

1. 运行 CPU 基线，确认节点架构、镜像可达性和输出 JSON。镜像必须包含 workload/dot.py 的入口。先在集群创建与 tenants.namespace 匹配的命名空间，默认是 gridline-alpha 和 gridline-beta。
2. 给控制面账号在这两个 namespace 分配下一节列出的权限。在 backend 目录使用下面命令启动；集群内运行时省略 -kubeconfig 并使用 Pod ServiceAccount。浏览器继续使用相同的账本地址和令牌。
3. 分配额度，提交长任务，按 task_id 标签核对 Job 和 Pod。详情显示节点、等待原因、最近观测及每次执行最近 200 行日志（最多 64 KiB）。成功点积从实际日志 JSON 采集。结果缺失或日志读取失败单独显示。显式清理前保留对象。

```sh
go run ./cmd/platform serve -db .local/platform.db -executor kubernetes \
  -kubeconfig "$KUBECONFIG" -workload-image "$WORKLOAD_IMAGE"
```

- batch/jobs：get、create；core/pods：list；core/pods/log：get；core/events：list。工作负载容器关闭自动挂载 ServiceAccount token。
- 断开 API 时保留最近一次观测和预留。恢复后按同一 namespace、确定性 Job 名、标签和已记录 UID 核对；已确认的 Job 消失且其 Pod 都已终止时记录 JobMissing，释放一次额度。
- 按执行查看缓存日志使用 GET /api/tenants/{tenant}/tasks/{id}/attempts/{number}/logs，沿用租户成员鉴权。容器日志按调度器最近一次成功读取展示。
