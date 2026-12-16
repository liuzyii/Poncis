# Self-hosting Poncis

[Try Poncis locally](#try-poncis-locally) or [deploy it on a server](#deploy-on-a-server). Both options use local file storage by default. Object storage and AI features are optional.

## Try Poncis locally

Use WSL 2 with systemd enabled. Install Git, Docker, OpenSSL, the Go version listed in [go.mod](../backend/go.mod), and Node.js 24.11 or a later 24.x release. Run the commands below from the repository root.

```bash
mkdir -p deploy/env
cp -n backend/configs/.env.example deploy/env/dev.env
chmod 600 deploy/env/dev.env
```

In `deploy/env/dev.env`, set `DB_PASSWORD`, `PG_ADMIN_PASSWORD`, `DB_INIT_PASSWORD`, and `SESSION_SECRET`. Run `openssl rand -hex 32` separately for each value.

If another instance already uses the default database or Redis ports, set `DB_PORT` and `REDIS_ADDRESS` to unused local ports. Run `export PONCIS_DEV_INSTANCE=trial` before all local commands to give this instance its own containers, database volume, and files. Ports 5173 and 8080 must still be free.

Start the services and create the first administrator account. Replace `admin@example.org` with your email address. The password must contain 6 to 16 printable ASCII characters with no spaces.

```bash
bash deploy/run.sh dev up
read -rsp 'Administrator password: ' PONCIS_USER_PASSWORD
echo
export PONCIS_USER_PASSWORD
bash deploy/run.sh dev cli user create --name=Admin --email=admin@example.org --admin
unset PONCIS_USER_PASSWORD
```

Sign in at <http://localhost:5173>. Run `bash deploy/run.sh dev down` to stop the services. The database and uploaded files remain on your machine.

## Deploy on a server

Use a Linux server with systemd, cgroup v2, and Docker Compose. Point your domain at the server and obtain a TLS certificate. Give the server read-only access to your container registry.

### Build the images

On a Linux amd64 build machine, sign in to your registry and start with a clean checkout. Replace `ghcr.io/<owner>/<repository>` with a registry namespace you can push to. Use the same namespace on the server.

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

### Configure the server

Check out the same commit on the server. As root, run the following commands from the repository root. Replace the two certificate paths with your own.

```bash
install -d -m 755 /opt/poncis/control /opt/poncis/shared/tls
install -m 700 deploy/run.sh /opt/poncis/control/run.sh
install -m 755 deploy/postgres-bootstrap.sh /opt/poncis/control/
install -m 644 deploy/compose.yaml deploy/poncis.slice /opt/poncis/control/
install -m 644 /path/to/fullchain.pem /opt/poncis/shared/tls/fullchain.pem
install -m 640 -o root -g 101 /path/to/privkey.pem /opt/poncis/shared/tls/privkey.pem
docker pull pgvector/pgvector:pg16
docker image inspect pgvector/pgvector:pg16 --format '{{index .RepoDigests 0}}'
```

Create `/opt/poncis/shared/product.env` with permissions `0600`. Use one `KEY=value` per line. Set `POSTGRES_IMAGE` to the full image reference printed above. Replace the example domain and all placeholders. Generate a separate value for each password and the session secret with `openssl rand -hex 32`.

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

### Start the services

Pull both images and pin their digests in `release.env`. Verify that all services are healthy before creating an account.

```bash
set -e
commit=$(git rev-parse HEAD)
namespace='ghcr.io/<owner>/<repository>'
for service in backend frontend; do docker pull "$namespace/$service:$commit"; done
printf 'COMMIT=%s\nAPP_IMAGE=%s\nFRONTEND_IMAGE=%s\n' "$commit" \
  "$(docker image inspect --format '{{index .RepoDigests 0}}' "$namespace/backend:$commit")" \
  "$(docker image inspect --format '{{index .RepoDigests 0}}' "$namespace/frontend:$commit")" > release.env
bash /opt/poncis/control/run.sh prod apply < release.env
bash /opt/poncis/control/run.sh prod status
```

On first deployment, replace the example email address below and create an administrator account. Choose a password of 6 to 16 printable ASCII characters with no spaces. Sign in at your HTTPS domain.

```bash
read -rsp 'Administrator password: ' PONCIS_USER_PASSWORD
echo
export PONCIS_USER_PASSWORD
bash /opt/poncis/control/run.sh prod compose exec -T -e PONCIS_USER_PASSWORD server \
  /poncis user create --name=Admin --email=admin@example.org --admin
unset PONCIS_USER_PASSWORD
```

### Update an installation

Back up the database, uploads, and private configuration before each upgrade. Build and push the new images, update the runtime files from the same commit, then repeat [Start the services](#start-the-services) with the new image digests. Skip account creation.

After renewing your certificate, replace both TLS files with the permissions shown above and reload Nginx.

```bash
bash /opt/poncis/control/run.sh prod compose exec -T nginx nginx -s reload
```

## Optional services

- **Alibaba Cloud OSS** — Set `STORAGE_PROVIDER=oss` and enter your region, endpoint, bucket, and credentials using the [configuration template](../backend/configs/.env.example). Create the matching thumbnail image style in the bucket.
- **AI assistance** — Set `LLM_API_BASE_URL`, `LLM_API_KEY`, and `LLM_MODEL` on the host running Poncis. Source text extraction requires a model that accepts images.
