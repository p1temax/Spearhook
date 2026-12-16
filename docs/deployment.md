# 部署说明

> 适用版本：包含 AI 助手、QR Relay 与无头浏览器克隆的当前版本。
> 两种方式：**单一 Linux 二进制 + systemd**，或 **Docker 镜像**。
> 一键脚本：`scripts/deploy.sh`；旧的 `scripts/deploy-remote.sh` 仍可用，但只支持二进制。

## 1. 选哪种

| 场景 | 推荐 |
|---|---|
| 单台 VPS、想少一层容器、直接 systemd 管理 | **binary** |
| 希望环境自包含、包含 Chromium、便于整体升级/回滚 | **docker** |
| 服务器没有 Docker | binary，或 `INSTALL_DOCKER=1` 让脚本安装 |
| 需要无头浏览器克隆 SPA/QR 页面 | 两者都支持；binary 需装 Chromium，Docker 镜像已内置 |

## 2. 环境要求

构建机（运行 `deploy.sh` 的机器）：

- Go 1.24+（binary 模式构建）；
- Node 20+ / npm（binary 模式构建前端，已有 `frontend/dist` 可跳过）；
- Docker 20+（docker 模式运行项目容器；首次启动按需构建共享 `spearhook-runtime:latest` 镜像）；
- SSH 客户端、`openssl`。

目标服务器：

- Linux x86_64 / arm64，systemd；
- 2 GB 内存起（无头 Chromium 渲染会额外占用内存）；
- 端口 `8000`（或自定义 `PORT`）对公网开放；
- root 或可免密 sudo 的用户（脚本默认 root）；
- `openssl`（生成密钥）、`curl`；
- binary 模式如需 SPA/QR 克隆：`chromium`（脚本默认安装）；
- docker 模式：本机 Docker（运行项目容器，共享轻量 `spearhook-runtime` 镜像）+ 目标机 Docker（运行）。

## 3. 一键部署

在仓库根目录执行。

### 3.1 二进制 + systemd

```bash
DB_DSN='host=127.0.0.1 port=5432 user=spearhook password=*** dbname=spearhook sslmode=disable' \
SSH_PASSWORD='***' ./scripts/deploy.sh binary 203.0.113.10 root 22
```

脚本会：

1. 必要时构建前端与目标架构（`linux/amd64|arm64`）的 `spearhook`、`spearhook-runtime` 二进制；
2. 上传到 `/opt/spearhook`；
3. 首次部署生成 `config.yaml`（随机密钥）；
4. 安装 `chromium`（`INSTALL_CHROMIUM=0` 可跳过）；内置 Go 运行时已随单一二进制分发，无需安装 Python/Flask；
5. 安装并启动 `spearhook.service`；
6. 尝试放行防火墙端口；
7. 打印初始管理员密码。

常用变量：

```bash
PORT=8001 \
REMOTE_DIR=/opt/spearhook \
SERVICE_NAME=spearhook \
PUBLIC_BASE_URL=http://203.0.113.10:8001 \
DB_DSN='host=127.0.0.1 port=5432 user=spearhook password=*** dbname=spearhook sslmode=disable' \
SSH_PASSWORD='***' \
./scripts/deploy.sh binary 203.0.113.10 root 22
```

### 3.2 Docker

```bash
DB_DSN='host=127.0.0.1 port=5432 user=spearhook password=*** dbname=spearhook sslmode=disable' \
SSH_PASSWORD='***' ./scripts/deploy.sh docker 203.0.113.10 root 22
```

首次在目标机安装 Docker：

```bash
DB_DSN='host=127.0.0.1 port=5432 user=spearhook password=*** dbname=spearhook sslmode=disable' \
SSH_PASSWORD='***' INSTALL_DOCKER=1 \
  ./scripts/deploy.sh docker 203.0.113.10 root 22
```

脚本会：

1. 本地构建 `linux/amd64|arm64` 镜像（内置 Chromium，无需 Python/Flask）；
2. `docker save | ssh docker load` 传到目标机；
3. 生成 `/opt/spearhook/config.yaml` 与 `data/`；
4. `docker run -d --network host`，挂载配置、数据、Docker socket；
5. 打印管理员密码。

> 容器部署使用 `--network host` 让内置 Go 运行时项目与 Docker 模式项目直接绑定宿主机端口；同时挂载 `/var/run/docker.sock` 并设置 `DOCKER_HOST=unix:///var/run/docker.sock`，让项目容器在宿主机 Docker 上运行。目标机需为 Linux。

镜像标签与容器名：

```bash
IMAGE=spearhook:latest SERVICE_NAME=spearhook
```

## 4. Docker Compose（可选）

仓库根目录已提供 [docker-compose.yml](../docker-compose.yml)：

```bash
cp config.yaml.example config.yaml   # 修改 server.port、public_base_url、database.dsn
mkdir -p data
export POSTGRES_PASSWORD='change-me'
docker compose up -d --build
```

- PostgreSQL：`postgres:16-alpine`，数据在 `./data/postgres`
- 数据：`./data:/app/data`
- 配置：`./config.yaml:/app/config.yaml:ro`
- 网络：`network_mode: host`，应用端口以 `config.yaml` 的 `server.port` 为准；不通过 compose 映射端口
- 环境：`SPEARHOOK_DB_DSN`、`CHROME_PATH=/usr/bin/chromium`、`DOCKER_HOST=unix:///var/run/docker.sock`
- 运行时：镜像已包含 Chromium，内置 Go `net/http` 运行时无需额外依赖即可托管本地项目；Docker 模式仍需宿主机 Docker Daemon，并共享单一轻量 `spearhook-runtime:latest` 镜像（无 Python/Flask/PyPI、免逐项目构建）。首次启动 Docker 项目时会自动识别目标 Docker Daemon 架构（`amd64`/`arm64`）并校验同目录的 Linux ELF `spearhook-runtime`（Docker 镜像、GitHub Release 压缩包、`build-all.sh` 与 `deploy.sh binary` 均已自带，离线可直接 `FROM scratch` 构建且零外网拉取；若已有镜像架构不匹配会自动重建）；跨架构远程 Docker Daemon 或无预编译二进制时自动回退至内嵌源码（`golang:1.24-alpine`），也可通过 `SPEARHOOK_RUNTIME_BINARY` 指定对应架构的 Linux ELF，或通过 `SPEARHOOK_CONTAINER_BACKEND_BASE_URL` 覆盖容器回调控制面的地址
- 宿主机 Docker socket 让项目容器在宿主机上运行；容器内不再需要 Docker CLI
- Docker socket：挂载 `/var/run/docker.sock` 后，容器可创建宿主机上的项目容器（等同 root 权限，生产需评估）
- 不需要在宿主机额外安装 Chromium；宿主机需有 Docker daemon

如果由 `deploy.sh docker` 部署，容器已经启动；compose 只作为后续管理方式。宿主机需放行配置中的 `server.port`。

## 5. 配置

首次启动由脚本生成 `config.yaml`，关键项：

```yaml
server:
  port: 8000
  gin_mode: release
database:
  path: ./data/fishing.db   # data/、访问日志和初始密码文件的基准目录
  dsn: "host=127.0.0.1 port=5432 user=spearhook password=*** dbname=spearhook sslmode=disable"
security:
  encryption_key: "<random>"
  jwt_secret: "<random>"
  container_secret: "<random>"
  agent_registration_token: "<random>"
  platform_basic_auth_enabled: false
container:
  ssl_cert_path: /app/certificates/cert.pem
  ssl_key_path: /app/certificates/key.pem
public_base_url: "http://203.0.113.10:8000"
mail_tracking:
  enabled: true
  secret: ""
  allow_redirect_hosts: []
```

注意：

- `security.encryption_key` **一旦有数据就不要再改**，否则已加密凭据无法解密。
- `public_base_url` 用于 QR 公开地址、邮件追踪、占位符替换；换域名后要同步修改并重启/重建项目。
- 生成配置默认关闭平台 Basic Auth。对外生产建议开启，并配合反向代理/访问控制。
- 管理员初始密码在 `data/admin_password.txt`，登录后修改密码并删除该文件。

### 5.1 PostgreSQL

本版本运行环境**只支持 PostgreSQL**；SQLite 仅保留为一次性迁移来源和测试依赖。

配置：

```yaml
database:
  dsn: "host=127.0.0.1 port=5432 user=spearhook password=*** dbname=spearhook sslmode=disable"
  path: ./data/fishing.db   # data/、访问日志和初始密码文件的基准目录
  max_open_conns: 25
  max_idle_conns: 5
  conn_max_lifetime_seconds: 1800
```

或使用环境变量覆盖 DSN：

```bash
SPEARHOOK_DB_DSN='host=127.0.0.1 port=5432 user=spearhook password=*** dbname=spearhook sslmode=disable'
```

Docker 方式：

```bash
export POSTGRES_PASSWORD='change-me'
docker compose up -d
```

从 SQLite 迁移到 PostgreSQL：

```bash
# 1. 停服务并备份 SQLite
systemctl stop spearhook
cp data/fishing.db data/fishing.db.bak-$(date +%F-%H%M%S)

# 2. 准备空 PostgreSQL 数据库
#    不要先启动新版本写入数据

# 3. 复制数据（保留 ID、加密后的密码/密钥原样复制）
go run ./cmd/migrate-db \
  -sqlite ./data/fishing.db \
  -postgres "host=127.0.0.1 port=5432 user=spearhook password=*** dbname=spearhook sslmode=disable"

# Docker 镜像内也包含迁移工具：
# docker run --rm -v "$PWD/data:/app/data" spearhook:latest \
#   /app/migrate-db -sqlite /app/data/fishing.db \
#   -postgres "host=127.0.0.1 port=5432 user=spearhook password=*** dbname=spearhook sslmode=disable"

# 4. 更新 config.yaml 的 database.dsn
# 5. 启动并检查
systemctl start spearhook
curl -fsS http://127.0.0.1:8000/healthz
curl -fsS http://127.0.0.1:8000/readyz
```

注意事项：

- 迁移工具要求目标库为空；不要覆盖已有 PostgreSQL 数据。
- 必须保持 `security.encryption_key` 不变，否则迁移后的密码/密钥无法解密。
- 迁移前备份 SQLite；迁移后保留旧库直到验证完成。
- 迁移工具会复制 `robot_projects` 关联表并修正 PostgreSQL 自增序列。
- 之后不要再让旧 SQLite 实例和新 PostgreSQL 实例同时对外服务。

### 5.2 正式环境命名规范

`preview` 只用于本地临时预览，**正式环境禁止使用 `preview` 命名**。

生产环境统一使用：

| 项 | 命名 |
|---|---|
| Compose 项目 | `spearhook` |
| 应用容器 | `spearhook` |
| PostgreSQL 容器 | `spearhook-postgres` |
| 安装目录 | `/opt/spearhook` |
| 配置文件 | `/opt/spearhook/config.yaml` |
| 数据目录 | `/opt/spearhook/data` |
| PostgreSQL 数据 | `/opt/spearhook/data/postgres` |
| 应用端口 | `8000` |
| PostgreSQL 端口 | `5432`，仅本机/内网监听 |

生产启动示例：

```bash
cd /opt/spearhook
COMPOSE_PROJECT_NAME=spearhook \
POSTGRES_PASSWORD='***' \
docker compose up -d --build
```

不要使用：

```text
spearhook-preview
spearhook-preview-pg
/tmp/spearhook-preview
-p spearhook-preview
```

## 6. 无头浏览器与 QR 克隆

- **binary**：脚本默认安装 Debian `chromium`，systemd 设置 `CHROME_PATH=/usr/bin/chromium`；
- **docker**：镜像内置 Chromium，环境变量同样指向 `/usr/bin/chromium`；
- 渲染触发：URL 带 `#fragment`，或静态 HTML 含 SPA/`canvas` 标记；
- 渲染流程：Chromium 打开页面 → 等待 4 秒 → 收集 canvas → QR 线索/解码；
- **Canvas/动态 QR：整页截图 + 原 QR 遮白 + 实时 relay QR 覆盖层**。截图页面保留原布局与背景图，移除全部脚本；不再做 AI 改写，避免冻结 DOM 后布局塌陷/竖排。覆盖层使用真实 `innerWidth/innerHeight` 计算百分比，原 QR 会被白色区域盖住；
- 非 Canvas QR：替换为 `{{QR_RELAY_URL}}` → 移除脚本 → AI 改写；
- 同一时间只跑一个渲染任务，避免内存被打满；
- 若服务器无 Chromium，静态 QR `<img>` 和直接 QR 图片仍可克隆，但 SPA/canvas 页面会报错。

Binary 部署时 Debian Chromium 额外占用：

```text
/usr/lib/chromium  约 332 MB
```

主程序约 **49 MB**（`-s -w` 静态构建）。Docker 镜像基于 Alpine + Chromium 构建（内置 Go 运行时零 Python/Flask 依赖）。

## 7. 验证

```bash
curl -I http://203.0.113.10:8000/
```

二进制：

```bash
systemctl status spearhook
journalctl -u spearhook -n 50 --no-pager
```

Docker：

```bash
docker ps
docker logs --tail 50 spearhook
```

首次登录：

```text
http://203.0.113.10:8000/
用户名：admin
密码：/opt/spearhook/data/admin_password.txt
```

然后到 **AI 设置** 启用一个 AI Profile；AI 助手、页面镜像、信息搜集都需要它。

## 8. 升级与回滚

### binary

```bash
# 备份配置、data/ 和 PostgreSQL
tar -czf /root/spearhook-data-$(date +%F).tar.gz -C /opt/spearhook config.yaml data
pg_dump "$DATABASE_URL" > /root/spearhook-db-$(date +%F).sql

# 升级（保留 config/data）
DB_DSN="$DATABASE_URL" SSH_PASSWORD='***' ./scripts/deploy.sh binary 203.0.113.10 root 22
```

脚本会替换二进制并重启 systemd；已有 `config.yaml` 和 `data/` 不覆盖。

回滚：保留旧二进制并替换回去，必要时恢复 PostgreSQL dump 后重启。

### docker

```bash
pg_dump "$DATABASE_URL" > /root/spearhook-db-$(date +%F).sql
tar -czf /root/spearhook-data-$(date +%F).tar.gz -C /opt/spearhook config.yaml data
DB_DSN="$DATABASE_URL" SSH_PASSWORD='***' ./scripts/deploy.sh docker 203.0.113.10 root 22
```

控制面数据库在 PostgreSQL 卷 `data/postgres`，升级镜像不影响数据。回滚使用旧镜像标签重新 `docker run`，必要时恢复 dump。

### 8.1 版本化发布目录（binary）

生产建议使用版本目录 + 稳定 symlink，而不是直接覆盖运行中的文件：

```text
/opt/spearhook/
├── releases/
│   ├── 2026-11-23-1/
│   │   ├── spearhook
│   │   └── spearhook-runtime
│   └── 2026-11-22-1/
│       ├── spearhook
│       └── spearhook-runtime
├── current -> releases/2026-11-23-1
├── config.yaml
└── data/
```

systemd 的 `ExecStart` 指向 `/opt/spearhook/current/spearhook`（如使用本地 Docker 模式，建议将同架构的 `spearhook-runtime` 或 `spearhook-runtime-linux-<arch>` 一并放入对应版本目录，支持离线免拉取镜像）。升级时：

```bash
# 1. 备份
pg_dump "$DATABASE_URL" > data/postgres-backup-$(date +%F-%H%M%S).sql
cp config.yaml config.yaml.bak-$(date +%F-%H%M%S)

# 2. 上传新版本到 releases/<version>/
chmod +x releases/<version>/spearhook releases/<version>/spearhook-runtime

# 3. 切换 symlink
ln -sfn releases/<version> current
systemctl restart spearhook
```

回滚：

```bash
ln -sfn releases/<previous> current
systemctl restart spearhook
# 如迁移不兼容，再从 PostgreSQL dump 恢复
```

### 8.2 健康检查与优雅停机

服务提供：

```text
GET /healthz   进程存活
GET /readyz    数据库可用
```

systemd 建议：

```ini
[Service]
KillSignal=SIGTERM
TimeoutStopSec=30
Restart=on-failure
```

升级前检查：

```bash
curl -fsS http://127.0.0.1:8000/healthz
curl -fsS http://127.0.0.1:8000/readyz
```

升级后确认：

- `/readyz` 返回 `ready`
- systemd 状态为 `active (running)`
- 管理员可登录
- Agent 在线
- 最近凭据事件可以在项目记录中看到

### 8.3 零停机升级前置

当前版本已经使用 PostgreSQL、支持优雅退出和健康检查，但**仍不是零停机升级**：

- `models.AutoMigrate` 仍在启动时执行，迁移与应用启动耦合。
- 邮件发送、Docker 构建等后台任务仍在 Web 进程内。
- 还没有 socket activation/双实例流量切换。

真正零停机需要以下改造完成后再使用双实例/滚动发布：

1. 版本化迁移（expand/contract），迁移从实例启动中拆出。
2. 后台任务外置到 worker/outbox。
3. systemd socket activation、`SO_REUSEPORT` 或反向代理双上游。
4. 代理 healthy 检查通过后再摘除旧实例。
5. Agent/项目容器 API 保持 N-1 版本兼容。

在上述改造完成前，请使用“备份 → 迁移 → 替换 → 重启 → 健康检查”的短停机升级流程。

### 8.4 本版本数据与配置注意事项

升级到包含账号提交事件与推送语言字段的版本时：

- 首次启动会自动创建 `credential_submission_events`、`credential_accounts`、`credential_attempts`，并把旧 `credentials` 回填为事件；启动前务必备份 PostgreSQL（`pg_dump`）。
- 旧凭据表保留用于兼容；项目记录页改为账号视图，历史数据回填后仍可查看。
- 机器人新增 `locale` 字段：内置 Go 运行时（`run_mode=local`）与 Docker 模式（`run_mode=docker`，容器仅回调控制面统一入库/推送）每次提交都实时查询机器人配置与语言，修改后**即时生效**，无需重启项目或重建镜像。
- IP 黑名单现在拒绝私网/保留地址和 CIDR 交集；已有的私网条目可以查看/删除，但重新启用会被拒绝。
- 验证健康检查：
  ```bash
  curl -fsS http://127.0.0.1:8000/healthz
  curl -fsS http://127.0.0.1:8000/readyz
  ```

## 9. 常见问题

| 现象 | 处理 |
|---|---|
| SSH `Connection closed` | 检查 SSH 端口、云安全组/防火墙、fail2ban；脚本支持 `SSH_PASSWORD` |
| 端口被占用 | 改 `PORT`；binary 检查 `ss -ltnp`，docker 检查 `docker ps` |
| Docker 未安装 | `INSTALL_DOCKER=1`，或手动安装 Docker |
| 镜像构建失败 | 本机需 Docker；检查网络、`Dockerfile`、`frontend/package-lock.json` |
| Docker 项目首次启动失败 | 共享 `spearhook-runtime:latest` 会按目标 Docker Daemon 架构（`amd64`/`arm64`）按需构建并校验 Linux ELF：同架构可直接使用 Release 包、Docker 镜像或 `deploy.sh binary` 携带的 `spearhook-runtime` 离线构建；跨架构会回退内嵌源码（需可拉取 `golang:1.24-alpine`），也可通过 `SPEARHOOK_RUNTIME_BINARY` 指定对应目标架构的 Linux ELF（容器内 HTTPS 默认监听非特权端口 `8443`，宿主机仍映射项目配置端口） |
| SPA/QR 克隆报 Chromium 错误 | 安装 `chromium`，设置 `CHROME_PATH`；binary 默认已安装 |
| 克隆页面没有二维码 | 页面可能是 canvas/JS 动态渲染；确认已启用无头渲染，或改用直接 QR 图片 URL |
| AI 助手无响应 | 到 `/ai-settings` 启用 AI Profile |
| 内置运行项目重启后未恢复 | 启动时会自动恢复 `run_mode=local` 且上次为 `running` 的项目；若端口冲突会记录日志并将项目置为 `stopped`，检查端口后在项目页重新启动 |
| 公网打不开 | 检查云安全组、`ufw`/`firewalld`、`public_base_url` |

## 10. 安全注意

- 脚本默认 root 部署；生产建议使用专用低权限用户 + systemd hardening。
- Chromium 以 `--no-sandbox` 运行（容器/root 需要）；渲染的是不可信页面，建议隔离渲染器或限制并发。
- 生成配置默认关闭 Basic Auth；公网部署请加认证、反向代理、TLS 和来源限制。
- `config.yaml`、`data/`、SSH 密码和 AI API Key 都不要提交到仓库。
- 管理员初始密码文件登录后删除；定期轮换 AI/搜索 Key 和 SSH 凭据。
