# Lite API

一个用 Go 编写的轻量级 OpenAI API 中转服务。单二进制部署，内置管理面板，支持多上游负载均衡、熔断重试、流式转发和细粒度的 Key 管控。

## 特性

- **多上游负载均衡** — 基于 Nginx 平滑加权轮询算法，支持模型感知路由，自动选择支持目标模型的上游
- **熔断保护** — 每个上游独立熔断器（Closed → Open → Half-Open），故障自动隔离
- **自动重试** — 指数退避策略，失败时自动切换到其他上游
- **流式转发** — SSE 逐块转发，零缓冲延迟，自动提取 Token 用量
- **细粒度管控** — 每个 Key 独立的 RPS 限流和并发数限制
- **内存缓存** — Key、上游、模型列表全部内存缓存，请求路径零数据库调用
- **异步日志** — 无阻塞批量写入，不影响请求延迟
- **管理面板** — 内置 Web UI，Key / 上游 / 模型 / 日志 / 状态一站管理
- **灵活存储** — 支持 SQLite（默认）和 PostgreSQL

## 截图

![管理面板](docs/admin-panel.png)

## 快速开始

### 编译

```bash
go build -o lite-api ./cmd
```

### 配置

编辑 `config.yaml`：

```yaml
server:
  host: 0.0.0.0
  port: 8080

database:
  driver: sqlite              # sqlite 或 postgres
  dsn: lite-api.db            # SQLite 文件路径，或 Postgres DSN

admin:
  token: your-admin-token     # 管理面板鉴权 Token

rate:
  default_rps: 10.0           # 全局默认 RPS
  default_concurrency: 5      # 全局默认并发数

proxy:
  max_idle_conns: 1000
  max_idle_conns_per_host: 100
  max_conns_per_host: 300
  idle_conn_timeout_sec: 90
  keep_alive_sec: 30
  response_header_timeout_sec: 30
  dial_timeout_sec: 10

retry:
  max_retries: 3
  initial_interval_ms: 500
  max_interval_sec: 5
  max_elapsed_time_sec: 10

circuit:
  failure_rate_threshold: 0.6   # 60% 失败率触发熔断
  min_requests: 5               # 最小请求数后才计算失败率
  open_timeout_sec: 30          # 熔断恢复超时
  half_open_max_requests: 3     # 半开状态最大并发探测数

log:
  buffer_size: 10000
  batch_size: 100
  flush_interval_ms: 2000
```

### 运行

```bash
./lite-api
```

首次启动会自动创建数据库表。访问 `http://localhost:8080/admin` 进入管理面板。

## 使用方式

### 1. 添加上游

在管理面板或通过 API 添加上游（即实际的 OpenAI 兼容 API 地址）：

```bash
curl -X POST http://localhost:8080/admin/upstreams \
  -H "X-Admin-Token: your-admin-token" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "openai-official",
    "base_url": "https://api.openai.com",
    "api_key": "sk-xxx",
    "weight": 100
  }'
```

### 2. 创建 API Key

```bash
curl -X POST http://localhost:8080/admin/keys \
  -H "X-Admin-Token: your-admin-token" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "user-alice",
    "rate_limit": 20,
    "concurrency_limit": 3
  }'
```

### 3. 发起请求

像调用 OpenAI API 一样使用，只需替换 Base URL 和 Key：

```bash
curl http://localhost:8080/v1/chat/completions \
  -H "Authorization: Bearer <your-api-key>" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gpt-4o",
    "messages": [{"role": "user", "content": "Hello"}]
  }'
```

## API 参考

### 代理端点

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/health` | 健康检查（无需鉴权） |
| ALL | `/v1/*` | 代理转发至上游（需 `Authorization: Bearer <key>`） |

代理层自动处理 `/v1/models`，返回所有上游的合并模型列表。

### 管理端点

所有管理端点需要 `X-Admin-Token` 或 `Authorization: Bearer <token>` 鉴权。

**Key 管理**

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/admin/keys` | Key 列表（分页） |
| GET | `/admin/keys/:id` | Key 详情 |
| POST | `/admin/keys` | 创建 Key |
| POST | `/admin/keys/batch` | 批量创建 |
| PUT | `/admin/keys/:id` | 更新 Key |
| PATCH | `/admin/keys/:id` | 部分更新 |
| DELETE | `/admin/keys/:id` | 删除 Key |
| POST | `/admin/keys/batch-delete` | 批量删除 |

**上游管理**

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/admin/upstreams` | 上游列表（分页） |
| GET | `/admin/upstreams/:id` | 上游详情 |
| POST | `/admin/upstreams` | 创建上游 |
| PUT | `/admin/upstreams/:id` | 更新上游 |
| PATCH | `/admin/upstreams/:id` | 部分更新 |
| DELETE | `/admin/upstreams/:id` | 删除上游 |
| POST | `/admin/upstreams/batch-delete` | 批量删除 |
| POST | `/admin/upstreams/:id/test` | 测试上游连接 |
| GET | `/admin/upstreams/:id/models` | 获取上游模型列表 |

**模型 / 日志 / 状态**

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/admin/models` | 所有已知模型 |
| POST | `/admin/models/refresh` | 刷新模型列表 |
| GET | `/admin/logs` | 请求日志（支持多维过滤） |
| GET | `/admin/logs/stats` | 日志统计汇总 |
| DELETE | `/admin/logs` | 清理日志 |
| GET | `/admin/status` | 系统总览 |
| GET | `/admin/status/upstreams` | 上游健康与熔断状态 |

日志查询支持的过滤参数：`api_key_id`、`api_key_name`、`upstream_id`、`model`、`status_code`、`has_error`、`min_tokens`、`max_tokens`、`start_time`、`end_time`、`sort`。

## 请求处理流程

```
客户端请求
  │
  ├─ 鉴权（Bearer Key，内存缓存查询）
  ├─ RPS 限流检查（per-key 令牌桶）
  ├─ 并发数检查（per-key 信号量）
  ├─ 解析请求体，提取模型名
  ├─ 负载均衡选择上游（模型感知 + 加权轮询）
  ├─ 熔断器检查
  │    ├─ 正常 → 转发请求
  │    └─ 失败 → 指数退避重试，切换上游
  ├─ 响应转发（流式 SSE / 非流式）
  └─ 异步记录日志（Token 用量、延迟、状态）
```

## 技术栈

| 组件 | 说明 |
|------|------|
| [Gin](https://github.com/gin-gonic/gin) | HTTP 框架 |
| [GORM](https://gorm.io) | ORM（SQLite / PostgreSQL） |
| [zerolog](https://github.com/rs/zerolog) | 结构化日志 |
| [gobreaker](https://github.com/sony/gobreaker) | 熔断器 |
| [backoff](https://github.com/cenkalti/backoff) | 指数退避重试 |
| [x/time/rate](https://pkg.go.dev/golang.org/x/time/rate) | 令牌桶限流 |
| Tailwind CSS | 管理面板样式 |
| Chart.js | 数据可视化 |
| Lucide | 图标库 |

## 许可证

MIT
