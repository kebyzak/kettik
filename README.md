# kettik

Pickup football in Astana. An organizer books a pitch and opens a game; players take places and each pays their share of the rent. If every place is paid by the deadline, the booking is confirmed; if not, everyone is refunded. Venues manage their fields, prices and calendar in kettik business.

Production: `https://kettik.duckdns.org`, venue cabinet at `/business/`.

## Parts

| Folder | What | Stack |
|---|---|---|
| [`backend/`](backend/README.md) | API and worker: email sign-in, bookings, games, the venue cabinet's API | Go, Postgres |
| [`business-web/`](business-web/README.md) | kettik business, the venue cabinet | React, TypeScript, Vite |
| [`mobile/`](mobile/README.md) | the player app, three languages | Flutter |
| `kettik-balance-green/` | logo and app icon, SVG | |
| [`docs/`](docs/) | booking rules, roadmap, venue onboarding (in Russian) | |

All three talk to one API. The cabinet is served from the same origin as the API, so there is no CORS.

## Docs

- [`docs/roadmap.md`](docs/roadmap.md): what is done and what is next.
- [`docs/booking-mvp.md`](docs/booking-mvp.md): rules for bookings, collecting money, leaving and refunds.
- [`docs/business-onboarding.md`](docs/business-onboarding.md): how venues join and what is left to build.
- [`mobile/GLOSSARY.md`](mobile/GLOSSARY.md): code terms and what the player sees.
- [`backend/README.md`](backend/README.md): every API request and error code.

## Run locally

```sh
# database
cd backend && docker compose up -d

# API on :8080; migrations run on start; the sign-in code is printed to the log
# DEV=1 credits payments for free; backend/README.md has the bank emulator instead
DEV=1 AUTH_SECRET=dev-secret-at-least-32-characters-long go run ./cmd/api
go run ./cmd/worker                       # second terminal

# venue cabinet: http://localhost:5173/business/
cd business-web && npm install && npm run dev

# player app; defaults to http://10.0.2.2:8080 (the host's localhost from the Android emulator)
cd mobile && flutter run
```

## Server

Contabo, ssh host `contabo`, in `/root/kettik`. [`compose.yaml`](compose.yaml) runs kettik in Docker as a project of its own, apart from the other projects there:

| Service | What |
|---|---|
| `db` | Postgres, data in the volume `kettik_db`, reachable only from the containers below |
| `api` | the API; runs the migrations on start |
| `worker` | deadlines, refunds, payment checks |
| `web` | the entry on `127.0.0.1:8080`: the cabinet at `/business/`, everything else to the API |

HTTPS is the host's own Caddy, shared with the other sites.

### First start

```sh
git clone https://github.com/kebyzak/kettik.git && cd kettik
install -m 600 .env.example .env
sed -i "s/^POSTGRES_PASSWORD=.*/POSTGRES_PASSWORD=$(openssl rand -hex 24)/; s/^AUTH_SECRET=.*/AUTH_SECRET=$(openssl rand -hex 32)/" .env
nano .env                                # SMTP_USER, SMTP_FROM, SMTP_PASSWORD
docker compose up -d --build --wait
```

`.env` holds secrets and stays on the server. `docker compose config` prints them, so don't share its output.

Then add the site to `/etc/caddy/Caddyfile`, once, next to the others:

```
kettik.duckdns.org {
	reverse_proxy 127.0.0.1:8080 {
		header_up X-Real-IP {remote_host}
	}
}
```

`X-Real-IP` is how the API tells visitors apart for the limit on sign-in codes. Apply it with `reload`, which keeps the other sites up:

```sh
caddy validate --config /etc/caddy/Caddyfile && systemctl reload caddy
```

### Update

```powershell
ssh contabo "cd /root/kettik && git pull && docker compose up -d --build --wait"
```

It rebuilds what changed and keeps the data. If a service doesn't start, the command says which one.

### Day to day

From `/root/kettik`:

```sh
docker compose ps
docker compose logs --tail 50 api        # or worker, web, db
docker compose up -d                     # after an edit of .env
docker compose exec db psql -U kettik
```

`docker compose down` stops kettik and keeps the data. `docker compose down -v` deletes the database.

### Migrations

Migrations live in `backend/migrations/` and run on API start. Never delete or edit one after it has run on the server: a fresh database would then come out wrong. Every schema change is a new file with the next number.
