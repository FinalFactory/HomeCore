# Deploying HomeCore Anywhere

HomeCore uses a **single deployment model** (no custom OS like HA OS). You only deploy **PostgreSQL 17 + HomeCore Core**, and Core installs, updates, starts, and stops isolated sibling modules (`Mail`, `Calendar`, `Local LLM Sorter`, `Tailscale`, or custom `module.yaml` apps) directly from the Web UI **Modules & Store** dashboard — with zero host port conflicts.

---

## Option 1 — Unraid Single Docker Template (if you already run PostgreSQL 17)

1. Download [unraid/my-homecore.xml](unraid/my-homecore.xml) into Unraid's user templates folder:
   ```bash
   curl -fsSL https://raw.githubusercontent.com/FinalFactory/HomeCore/master/deploy/unraid/my-homecore.xml \
     -o /boot/config/plugins/dockerMan/templates-user/my-homecore.xml
   ```
2. In Unraid UI → **Docker** → **Add Container** → select **HomeCore** from the template dropdown.
3. Fill in:
   - `DATABASE_URL` (your PostgreSQL 17 container URL)
   - `HOMECORE_MASTER_KEY` (`openssl rand -hex 32`)
   - `HOMECORE_INTERNAL_SECRET` (`openssl rand -hex 32`)
4. Click **Apply** and open `http://<UNRAID_IP>:8080`.
5. Go to **Modules & Store** and click **Install & Start** on any module you want — Core creates `homecore-net`, attaches itself as `core`, pulls the image, and starts the isolated sibling container automatically.

---

## Option 2 — Universal Core + Postgres Bootstrap (Unraid Compose Manager / Proxmox LXC / Any Linux)

Works identically inside a **Proxmox LXC with Docker**, on **Unraid Compose Manager**, or on **any Linux server**:

```bash
cp deploy/.env.example deploy/.env
# Fill POSTGRES_PASSWORD, HOMECORE_MASTER_KEY, HOMECORE_INTERNAL_SECRET in deploy/.env

docker compose -f deploy/docker-compose.core.yml --env-file deploy/.env up -d
```

Then open `http://<HOST_IP>:8080`, create your admin account, and install modules directly from **Modules & Store** (for the Local LLM Sorter, just enter your existing Ollama container's URL right inside the install dialog).

---

## Option 3 — Static Compose-Only Mode (No Docker Socket)

If you prefer not to mount `/var/run/docker.sock` at all, use [docker-compose.prod.yml](docker-compose.prod.yml), which starts Core + all first-party modules statically via Compose.

```bash
docker compose -f deploy/docker-compose.prod.yml --env-file deploy/.env up -d
```

---

## Private Registry Support (e.g. Forgejo)

Set `HOMECORE_MODULE_REGISTRY=git.example.com/<owner>` (and optionally `HOMECORE_MODULE_TAG=v0.1.0-rc.4`) on Core so UI Store installs pull from your private registry instead of `ghcr.io/finalfactory`.

---

## Emergency Account & Passkey Recovery (CLI)

If you ever lose your Passkey or forget an admin password, run the recovery CLI directly inside the Core container:

```bash
# List users and see usernames / passkey counts
docker exec -it homecore-core-1 /app/homecore auth list-users

# Generate a one-time 15-minute Passkey recovery link (no password needed)
docker exec -it homecore-core-1 /app/homecore auth reset-passkey --username florian

# Or set a temporary emergency password (prints generated password if --password omitted)
docker exec -it homecore-core-1 /app/homecore auth reset-password --username florian

# Remove all passkeys for a user and revoke active sessions
docker exec -it homecore-core-1 /app/homecore auth clear-passkeys --username florian
```
