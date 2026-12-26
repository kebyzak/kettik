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

Contabo, ssh host `contabo`. Caddy serves the API and `/business/` over HTTPS. Postgres runs in Docker; `kettik-api` and `kettik-worker` are systemd services.

| What | Where |
|---|---|
| API | `/opt/kettik/kettik-api`, service `kettik-api` |
| worker | service `kettik-worker` |
| cabinet | `/opt/kettik/business` |
| Caddy | `/etc/caddy/Caddyfile` |

### Deploy the API

From `backend/`, in PowerShell:

```powershell
$env:GOOS='linux'; $env:GOARCH='amd64'; $env:CGO_ENABLED='0'; go build -o kettik-api ./cmd/api; Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED
scp kettik-api contabo:/opt/kettik/kettik-api.new
ssh contabo "mv /opt/kettik/kettik-api.new /opt/kettik/kettik-api && chmod +x /opt/kettik/kettik-api && systemctl restart kettik-api && sleep 2 && systemctl is-active kettik-api"
```

It should print `active`. A binary copied from Windows loses its execute bit, so without `chmod +x` systemd fails with `203/EXEC`. Logs: `ssh contabo "journalctl -u kettik-api -n 50 --no-pager"`. Deploy the worker the same way when `cmd/worker` or the `booking` package changes.

### Deploy the cabinet

From `business-web/`:

```powershell
npm run build
ssh contabo "rm -rf /opt/kettik/business.new"
scp -r dist contabo:/opt/kettik/business.new
ssh contabo "rm -rf /opt/kettik/business.old && mv /opt/kettik/business /opt/kettik/business.old && mv /opt/kettik/business.new /opt/kettik/business"
```

To roll back, swap `business` and `business.old`. If the new cabinet calls new API requests, deploy the API first.

### Migrations

Migrations live in `backend/migrations/` and run on API start. Never delete or edit one after it has run on the server: a fresh database would then come out wrong. Every schema change is a new file with the next number.
