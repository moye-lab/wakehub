# WakeHub v0.5.0

**Self-hosted Wake-on-LAN & Remote Device Management Platform.**

[中文](README.md) | English

[![GitHub release](https://img.shields.io/github/v/release/moye-lab/wakehub)](https://github.com/moye-lab/wakehub/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Docker Hub](https://img.shields.io/docker/pulls/moyelab/wakehub)](https://hub.docker.com/r/moyelab/wakehub)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go)](https://go.dev/)
[![Vue](https://img.shields.io/badge/Vue-3-4FC08D?logo=vuedotjs)](https://vuejs.org/)

WakeHub is a self-hosted platform for waking and managing devices across
multiple network segments: one Server manages everything, and a lightweight
Agent in each LAN does the actual work — wake, check, schedule, and remotely
shut down PCs and NAS boxes from a web page.

## Screenshots

![Dashboard](docs/screenshots/dashboard.png)
![Devices](docs/screenshots/devices.png)
![Agents](docs/screenshots/agents.png)
![SSH Terminal](docs/screenshots/terminal.png)

## Use Cases

- Wake your NAS or PC from your phone while away, or have it up before
  you get home
- Manage wake and shutdown for office PCs spread across several subnets
  or VLANs from a single page
- Power a PC on every morning and off every night on a schedule, instead
  of leaving it running
- Shut down a Windows or Linux box remotely while travelling, or open a
  terminal to fix a config

## Features

- **Device Management** — Devices organized by group: name, MAC, IP,
  broadcast address, WOL port, check method, and sleep method configured
  once, applied everywhere
- **Wake-on-LAN** — Standard magic-packet wake, single or batch; strictly
  distinguishes "magic packet sent" from "device booted", the latter
  confirmed by a follow-up check
- **Online Status Detection** — Three check methods: ping, TCP port, and
  ARP cache; a failed check never marks a device offline by itself;
  periodic auto-checks keep status current
- **LAN Scanner** — Asynchronous LAN scans with checkbox import of new
  devices and vendor identification; scan ranges are constrained by each
  Agent's allowlist
- **Scheduled Tasks** — Cron + timezone scheduled wake and shutdown,
  persisted in SQLite and restored after restart; every run has its own
  record with per-device results
- **Multi-Agent Architecture** — One Agent per LAN, the Server only
  manages and dispatches; Agents reconnect automatically after a drop,
  and a new Agent needs admin approval before it can join
- **Remote Shutdown & Sleep** — Controlled shutdown / sleep / hibernate
  via an HTTP endpoint or direct SSH; Linux targets support sudo
  escalation, so NAS boxes that forbid root login can still be shut down
- **Web SSH Terminal** — An interactive terminal in the browser for any
  SSH-configured device, usable on phones; opening a terminal requires
  re-entering the device's SSH password, and audit logs record only
  session start and end — never keystrokes or output
- **Audit Logs & Security** — Every write is audited; bcrypt passwords,
  HttpOnly cookie sessions, login rate limiting, and refusal to start
  with placeholder secrets

## Architecture

```mermaid
flowchart TB
    Browser["Browser / PWA<br/>Vue 3"]
    Server["WakeHub Server<br/>Go · :8080"]
    DB[("SQLite<br/>devices · tasks · audit")]
    AgentA["Agent A<br/>LAN 1"]
    AgentB["Agent B<br/>LAN 2 / VLAN"]
    DevA1["PC / NAS"]
    DevA2["PC / NAS"]
    DevB1["PC / NAS"]
    DevB2["PC / NAS"]
    Browser --> Server
    Server --- DB
    Server --- AgentA
    Server --- AgentB
    AgentA --- DevA1
    AgentA --- DevA2
    AgentB --- DevB1
    AgentB --- DevB2
```

A WOL magic packet is a Layer 2 broadcast that only works inside its own
broadcast domain: **every broadcast domain with devices to wake needs its
own Agent** — packets do not cross subnets, VLANs, or the public internet.

## Quick Install (Single Container)

```bash
docker pull moyelab/wakehub:0.5.0
docker run -d \
  --name=wakehub \
  --restart unless-stopped \
  --network host \
  --cap-add NET_RAW \
  -e WAKEHUB_ADMIN_PASSWORD=your-password \
  -v ./data:/app/data \
  moyelab/wakehub:0.5.0
```

Open `http://<host-ip>:8080`, log in with the password above, and change
it after the first login.

- `--network host` is required: WOL magic packets are Layer 2 broadcasts
  and must share a broadcast domain with the target; they never leave a
  bridged network. With host networking the Server listens on the host's
  port 8080 directly.
- `--cap-add NET_RAW` is for the Agent's ping checks — without it, ping
  checks fail (TCP checks are unaffected).
- `-v ./data:/app/data` is the only data volume: database, audit logs,
  SSH ciphertext, Agent tokens, and auto-generated secrets all live there.
  Deleting the volume deletes the database — back it up before upgrading
  (`scripts/backup.sh`, or copy the whole data directory).
- The other two secrets (SECRET_KEY, enroll token) are auto-generated on
  first start and persisted in the volume if not provided. **Do not change
  them casually**: re-running `docker run` with a different
  `-e WAKEHUB_SECRET_KEY` overwrites the stored key and makes stored SSH
  passwords undecryptable (each must be re-entered); changing the enroll
  token drops deployed Agents back to re-enrollment.
- If no admin password is given, a random 16-character one is generated
  and printed in the startup log (`docker logs wakehub`), but setting your
  own is recommended.
- The local Agent enrolls automatically: Server and Agent run together in
  the container, so one container is enough for a single-LAN home; extra
  Agents are only needed for additional segments (see below).

**Multi-segment: use Compose.** For isolated deployments or several
segments, use the Compose installer:

```bash
git clone https://github.com/moye-lab/wakehub.git
cd wakehub
bash install.sh
```

The installer asks for the deployment mode first (mode 1: server + local
Agent, the single-segment default; mode 2: server only; mode 3: agent
only), then confirms each setting, and verifies health and login after
startup. See [docs/deployment.md](docs/deployment.md).

**Windows targets need OpenSSH Server first** (one-time setup on the PC,
in an Admin PowerShell):

```powershell
Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0; Start-Service sshd; Set-Service -Name sshd -StartupType 'Automatic'
```

The firewall rule is added automatically during install, and the service
starts on boot. SSH uses the Windows account password, not the PIN.
Without it, shutdown dial attempts fail with 502.

## Security Boundaries

- **Do not expose HTTP port 8080 directly to the public internet.** The
  Server has no built-in TLS; browsers connecting directly to the Server
  use HTTP; public browser access must go through an HTTPS reverse proxy
  or Tunnel.
- Remote Agents should use WSS; plaintext WS is forbidden on untrusted
  networks; WSS must verify the server certificate.
- The Sleep-on-LAN endpoint has no signature authentication — trusted LAN
  only.
- A single container is convenient, not strongly isolated: Server and
  Agent run as the same user in one container sharing one data directory.
  For isolation use Compose: Server and Agent are separate containers with
  separate volumes, and the Agent cannot reach the database file.
- Single-admin model, no multi-user or RBAC; login rate limiting,
  revocable sessions, and full write auditing.
- Full details: [docs/security.md](docs/security.md).

## Uninstall

### Single Container

1. Go to the directory where you ran `docker run` (the `./data`
   directory lives there):

   ```bash
   cd <directory where you ran docker run>
   ```

2. Stop and remove the container:

   ```bash
   docker rm -f wakehub
   ```

3. Remove the image:

   ```bash
   docker rmi moyelab/wakehub:0.5.0
   ```

4. The data directory `./data` (database, audit logs, SSH ciphertext,
   Agent tokens, auto-generated secrets) is kept by default; re-running
   `docker run` later picks up where you left off.

> ⚠️ **Deleting data (irreversible):** Once you are sure you no longer
> need it, back it up first (`scripts/backup.sh`, or copy the whole
> `data` directory), then delete the data directory:
>
> ```bash
> rm -rf ./data
> ```
>
> Devices, tasks, audit logs, and stored SSH passwords are then gone
> for good.

### Compose (installed via install.sh)

1. Go to the WakeHub directory:

   ```bash
   cd wakehub
   ```

2. Stop and remove the containers (data volumes are kept by default):

   ```bash
   docker compose --profile server --profile agent down
   ```

3. Remove the locally built image (and the official image too, if you
   pulled it):

   ```bash
   docker rmi wakehub:0.5.0
   docker rmi moyelab/wakehub:0.5.0
   ```

4. If you no longer need the configuration, delete the source directory
   (including the `.env` file with its secrets):

   ```bash
   cd ..
   rm -rf wakehub
   ```

> ⚠️ **Deleting data (irreversible):** Data lives in named volumes
> (with a project prefix, e.g. `wakehub_wakehub_data` and
> `wakehub_wakehub_agent_data`). Once you are sure you no longer need
> it, back it up first (`bash scripts/backup.sh backup`), then use
> `down -v` in step 2 to delete the volumes as well, or remove them
> manually afterwards:
>
> ```bash
> docker compose --profile server --profile agent down -v
> # or: docker volume ls | grep wakehub   # check the volume names first
> #     docker volume rm <project>_wakehub_data <project>_wakehub_agent_data
> ```
>
> Deleting the volumes deletes the database: devices, tasks, audit
> logs, SSH ciphertext, and Agent tokens are gone for good.

## Documentation

- [docs/deployment.md](docs/deployment.md) — Deployment, the three Compose
  modes, reverse proxy, backup/restore, FAQ
- [docs/security.md](docs/security.md) — Security model, authentication,
  Agent enrollment, known boundaries
- [docs/api.md](docs/api.md) — REST API quick reference (51 endpoints,
  `/api/v1`)
- [docs/upgrade.md](docs/upgrade.md) — Upgrade paths, migrations, rollback
- [docs/ssh-sleep.md](docs/ssh-sleep.md) — SSH shutdown adapter, sudo
  escalation

## Known Limitations

- Single admin account; no multi-user support or personal API tokens.
- The Server has no built-in TLS; public deployments need a reverse proxy
  or Tunnel for TLS termination.
- The sleep endpoint has no signature authentication — trusted LAN only.
- Scanning is a TCP light-touch plus ARP cache reads, not true active ARP;
  silent devices may be missed; OUI vendor identification covers only 27
  common prefixes.
- Scan jobs live only in server memory (latest 20) and are lost on
  restart; imported device rows are the persistent result.
- Groups have no update / delete API yet.
- The PWA service worker caches only static assets, never `/api/` requests.

## Development

```bash
go test ./...          # backend tests (CI also runs -race)
go vet ./...
cd web && npm ci && npm run build && npm run typecheck && npm test
```

Pushes and PRs to main run gofmt, go vet, go test, go test -race, plus
frontend typecheck, tests, and build in CI. Image publishing is still
triggered by `v*` tags via the docker-publish workflow.

## License

MIT (see the `LICENSE` file).
