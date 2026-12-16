# 自托管粉本

## 在本机试用

在启用 systemd 的 WSL 2 中安装 Git、Docker、OpenSSL、Go 和 Node.js 24.11 或更高的 24.x 版本。Go 版本见 [go.mod](../backend/go.mod)。以下命令在克隆后的仓库根目录执行。

```bash
mkdir -p deploy/env
cp -n backend/configs/.env.example deploy/env/dev.env
chmod 600 deploy/env/dev.env
```

在 `deploy/env/dev.env` 填写 `DB_PASSWORD`、`PG_ADMIN_PASSWORD`、`DB_INIT_PASSWORD` 和 `SESSION_SECRET`。每个值各用一次 `openssl rand -hex 32` 生成。默认使用本机文件存储，试用时可将 OSS 和 AI 配置留空。

```bash
bash deploy/run.sh dev up
read -rsp '首个管理员密码（6 至 16 个字符）: ' PONCIS_USER_PASSWORD
echo
export PONCIS_USER_PASSWORD
bash deploy/run.sh dev cli user create --name=管理员 --email=admin@example.org --admin
unset PONCIS_USER_PASSWORD
```

将示例邮箱替换为自己的邮箱，在 <http://localhost:5173> 登录。使用 `bash deploy/run.sh dev down` 停止本机服务。数据库和上传文件保存在本机。

如果本机已有另一套数据库和 Redis，请在所有本机命令前先设置 `export PONCIS_DEV_INSTANCE=trial`，并在新配置中将 `DB_PORT` 和 `REDIS_ADDRESS` 改为未使用的本机端口。实例使用独立容器、数据卷和本地文件。应用端口 5173 和 8080 仍需空闲。

## 部署到自己的服务器

准备支持 systemd、cgroup v2 和 Docker Compose 的 Linux 服务器，将自己的域名解析到该主机并准备 TLS 证书。为服务器配置自己镜像仓库的只读凭据。

在干净的 Linux amd64 构建机上登录自己的容器仓库，从仓库根目录构建两个镜像。将下方命名空间替换为你可以推送的地址。

```bash
set -e
namespace='ghcr.io/<owner>/<repository>'
version=$(cat VERSION)
commit=$(git rev-parse HEAD)
git diff --quiet HEAD
for service in backend frontend; do
  context=.
  if [ "$service" = backend ]; then context=backend; fi
  docker build --platform linux/amd64 -f "$service/Dockerfile" \
    --build-arg APP_VERSION="$version" --build-arg PONCIS_REVISION="$commit" \
    --label org.opencontainers.image.version="$version" \
    --label org.opencontainers.image.revision="$commit" \
    -t "$namespace/$service:$commit" "$context"
  docker push "$namespace/$service:$commit"
done
```

在服务器上以 root 安装运行文件。以下命令从源码根目录执行。

```bash
install -d -m 755 /opt/poncis/control /opt/poncis/shared/tls
install -m 700 deploy/run.sh /opt/poncis/control/run.sh
install -m 755 deploy/postgres-bootstrap.sh /opt/poncis/control/
install -m 644 deploy/compose.yaml deploy/poncis.slice /opt/poncis/control/
install -m 644 /path/to/fullchain.pem /opt/poncis/shared/tls/fullchain.pem
install -m 640 -o root -g 101 /path/to/privkey.pem /opt/poncis/shared/tls/privkey.pem
```

在服务器上使用同一提交的源码，先在命令行运行 `docker pull pgvector/pgvector:pg16` 和 `docker image inspect pgvector/pgvector:pg16 --format '{{index .RepoDigests 0}}'`，将得到的完整镜像引用填入下方的 `POSTGRES_IMAGE`。

在服务器创建权限为 `0600` 的 `/opt/poncis/shared/product.env`，每行一个 `KEY=value`。使用以下最小配置时，请替换所有占位值，分别生成三个数据库密码，并确保镜像命名空间与发布清单中的镜像路径一致。

```dotenv
APP_PUBLIC_URL=https://poncis.example.org
PONCIS_IMAGE_NAMESPACE=ghcr.io/<owner>/<repository>
POSTGRES_IMAGE=pgvector/pgvector@sha256:<verified-pg16-digest>
DB_PASSWORD=<random>
PG_ADMIN_PASSWORD=<random>
DB_INIT_PASSWORD=<random>
SESSION_SECRET=<at-least-32-random-bytes>
STORAGE_PROVIDER=local
```

```bash
commit=$(git rev-parse HEAD)
namespace='ghcr.io/<owner>/<repository>'
for service in backend frontend; do docker pull "$namespace/$service:$commit"; done
printf 'COMMIT=%s\nAPP_IMAGE=%s\nFRONTEND_IMAGE=%s\n' "$commit" \
  "$(docker image inspect --format '{{index .RepoDigests 0}}' "$namespace/backend:$commit")" \
  "$(docker image inspect --format '{{index .RepoDigests 0}}' "$namespace/frontend:$commit")" > release.env
bash /opt/poncis/control/run.sh prod apply < release.env
bash /opt/poncis/control/run.sh prod status
read -rsp '首个管理员密码（6 至 16 个字符）: ' PONCIS_USER_PASSWORD
echo
export PONCIS_USER_PASSWORD
bash /opt/poncis/control/run.sh prod compose exec -T -e PONCIS_USER_PASSWORD server \
  /poncis user create --name=管理员 --email=admin@example.org --admin
unset PONCIS_USER_PASSWORD
```

打开自己的 HTTPS 域名登录。更新前备份数据库、上传文件和私有配置，核对版本所需的运行文件，再用新版本的 `release.env` 执行 `prod apply`。证书续期后更新上述两个文件，再执行 `prod compose exec -T nginx nginx -s reload`（经同一 `run.sh` 入口）。

## 可选服务

- **阿里云 OSS**。将 `STORAGE_PROVIDER` 设为 `oss`，按[配置模板](../backend/configs/.env.example)填写账号自己的区域、端点、桶和凭据。为缩略图配置桶内对应的图片样式。
- **AI 辅助**。在使用服务的主机上设置 `LLM_API_BASE_URL`、`LLM_API_KEY` 和 `LLM_MODEL`。原文提取需要支持图片输入的模型。
