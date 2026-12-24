# kettik backend

Go, Postgres + PostGIS. Migrations run on API start. Booking rules: `docs/booking-mvp.md`.

```sh
docker compose up -d
DEV=1 AUTH_SECRET=dev-secret-at-least-32-characters-long go run ./cmd/api
go run ./cmd/worker                                    # second terminal
```

`DEV=1` adds `POST /dev/payments/{id}/succeed`, a fake provider that credits a place for free. Without it and without Halyk ePay nobody can pay.
With `SMTP_HOST`, `SMTP_USER`, `SMTP_PASSWORD` and `SMTP_FROM` (optional `SMTP_PORT`, default 587, STARTTLS) the sign-in code is mailed; without them it is printed to the API log.

## Payments

Halyk ePay is on when these are set, for the API and the worker alike. They can't be combined with `DEV=1`.

| | |
| --- | --- |
| `HALYK_CLIENT_ID`, `HALYK_CLIENT_SECRET`, `HALYK_TERMINAL` | the merchant; the public test one is in [ePay's docs](https://epayment.kz/en-US/docs/Test-credentials). The terminal must be one-step, ePay's default |
| `PUBLIC_URL` | API only: its address for the bank and the player's browser, `https://kettik.duckdns.org` |
| `HALYK_LIVE=1` | real money; ePay's test hosts otherwise |
| `HALYK_URL` | the emulator below, instead of ePay |

The emulator plays the bank locally, with "pay" and "decline" buttons:

```sh
go run ./cmd/fakehalyk                                 # http://localhost:8090
export HALYK_URL=http://localhost:8090 HALYK_CLIENT_ID=test HALYK_CLIENT_SECRET=secret \
       HALYK_TERMINAL=00000000-0000-0000-0000-00000000test PUBLIC_URL=http://localhost:8080
AUTH_SECRET=dev-secret-at-least-32-characters-long go run ./cmd/api
go run ./cmd/worker
```

`GET /pay/{id}?lang=ru|kk|en` sends the player to the bank, `GET /pay/{id}/done` takes them back, `POST /pay/{id}/notify` is the bank's notification. None of them is trusted: each asks ePay for the status first.

What needs a person ends up in `review`, with the reason in `note`:

```sql
select 'payment' as what, id, status, note, charge_id from payments where status = 'review'
union all
select 'refund', r.payment_id, r.status, r.note, p.charge_id from refunds r join payments p on p.id = r.payment_id where r.status = 'review';
-- after settling a refund in ePay's cabinet:
update refunds set status = 'done' where payment_id = '…';
-- or to let the worker try again:
update refunds set status = 'pending', attempts = 0, next_try = now() where payment_id = '…';
```

## Invitation links

`GET /g/{id}?lang=ru|kk|en` is a page about one game: what a chat shows under the link, and a button that opens the app (`kettik://open/g/{id}`).

Android opens the link in the app at once, without the page, when the server vouches for the app's signing certificate. Set `ANDROID_CERTS` to its SHA-256 fingerprint, or to several separated by commas, and the API answers `GET /.well-known/assetlinks.json`. For a build signed with the debug key (`build.gradle.kts` does that for release too, for now):

```sh
keytool -list -v -keystore $HOME/.android/debug.keystore -alias androiddebugkey -storepass android
```

Android asks when the app is installed, so set it first, then reinstall the app. The host is in `mobile/android/app/src/main/AndroidManifest.xml`.

## Tests

```sh
docker compose exec db createdb -U kettik kettik_test
TEST_DATABASE_URL=postgres://kettik:kettik@localhost:5432/kettik_test go test ./...
```

Without `TEST_DATABASE_URL` the tests that need Postgres are skipped.

## Sign-in

```sh
curl -i localhost:8080/auth/code -d '{"email":"me@example.com"}'
curl localhost:8080/auth/verify -d '{"email":"me@example.com","code":"123456"}'
curl localhost:8080/me -H "Authorization: Bearer <token>" -d '{"name":"Арман"}'
```

`GET /me` (`{id, name, email}`), `POST /auth/logout`.

## Games

| | |
| --- | --- |
| `GET /venues` | venues with their open fields |
| `GET /fields/{id}/slots?date=YYYY-MM-DD&minutes=60\|90\|120` | free starts that day `{start, end, rent}` |
| `GET /games` | feed: collecting, or confirmed and seeking a replacement |
| `GET /games/{id}` | one game |
| `GET /g/{id}` | the same for a person: the invitation page |
| `GET /me/games` | the player's games, past included, and those they wait for |
| `POST /games {fieldId, start, end, size, teams, level}` | create; the organizer holds place 1 |
| `POST /games/{id}/places/{n}/hold` | hold a free place, or a leaving one after confirmation |
| `DELETE /games/{id}/places/{n}/hold` | release an unpaid hold |
| `POST /games/{id}/places/{n}/pay` | the payment attempt for the hold `{id, amount, status, url}`; `url` is the page to pay on, absent with `DEV=1` |
| `POST /games/{id}/places/{n}/leave` | leave a paid place |
| `POST /games/{id}/places/{n}/stay` | take back a leave after confirmation |
| `POST /games/{id}/waitlist`, `DELETE /games/{id}/waitlist` | join, quit the waiting list of a full game |

Venues, fields and tariffs come from kettik business (`business-web/`); a field opens only in its tariffs' hours, Astana time.

A game's `status` is `funding`, `confirmed`, `expired` or `cancelled`. A place's `state` is `free`, `held` or `paid`; a replacement's hold shows the leaver in `replacing`. A leaving place with `openAt` is the waiting list's alone until then; `waiting` lists the ids of those on it. Money in the API is whole tenge, except payment `amount` in tiyn.

## Business

A person who signs in to the cabinet with no business fills in a form (`POST /biz/businesses`) and becomes its owner; owner is the only role. A business can also be added by hand:

```sql
with b as (insert into businesses (name) values ('NIS Mangilik Arena') returning id),
     p as (insert into players (email) values ('owner@example.com')
           on conflict (email) do update set email = excluded.email returning id)
insert into business_members (business_id, player_id) select b.id, p.id from b, p;
```

| | |
| --- | --- |
| `GET /biz/me` | the owner's businesses `{id, name}` |
| `POST /biz/businesses {name, contactName, phone}` | sign up a business and own it, one per person (`has_business` 409, `bad_business` 400) |
| `GET /biz/venues` | their venues with fields and tariffs |
| `POST /biz/venues {businessId, name, address}`, `PUT /biz/venues/{id} {name, address}` | add, edit a venue |
| `POST /biz/venues/{id}/fields {name}`, `PUT /biz/fields/{id} {name}` | add, rename a field |
| `PUT /biz/fields/{id}/tariffs {tariffs: [{days, from, to, price}]}` | replace the tariffs: ISO weekdays, minutes from midnight on half hours, tenge per hour |
| `GET /biz/venues/{id}/day?date=YYYY-MM-DD` | live bookings that day; a kettik game carries `game` |
| `POST /biz/bookings {fieldId, start, end, kind: manual\|block, note}` | an offline booking or a closed interval |
| `DELETE /biz/bookings/{id}` | free it; a game is cancelled and refunded |

## Errors

`{"error": "<reason>"}`:

- sign-in: `bad_email`, `bad_name`, `wrong_code` (with `attemptsLeft`), `code_burned`, `code_expired`, `too_many`, `unauthorized`
- business (400): `bad_text`, `bad_tariffs`, `bad_booking`
- games (409 unless noted): `place_taken`, `already_in_game`, `funding_closed`, `hold_expired`, `not_held`, `cannot_leave`, `too_late`, `slot_taken`, `closed`, `waitlist_first`, `places_open`, `not_found` (404), `no_name` (403), `bad_game` (400)
