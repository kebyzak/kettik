# kettik mobile

The player app: find a pickup football game in Astana, take a place, pay your share of the pitch rent. Flutter, Android and iOS, in Russian, Kazakh and English.

## What it does

- **Sign-in** with a code sent by email, then a display name on first sign-in.
- **Feed** of games that are collecting players, or are confirmed and need a replacement.
- **Game:** the line-up on a pitch view, the deadline, and each player's share of the rent.
- **Booking a place:** hold a free place for 10 minutes, then pay. Payment opens the bank's page in an in-app browser; a server with `DEV=1` credits it at once instead.
- **Waiting list** of a full game: a place someone leaves is the list's alone for 10 minutes.
- **Inviting** with a link: send it in Telegram or copy it. The link opens the game in the app.
- **Leaving** a paid place with a refund, or being replaced after the game is confirmed.
- **My games** (the ticket) and **profile**.
- **Create a game:** venue, field, day, slot, size and level. The organizer holds place 1.

The rules behind holds, deadlines and refunds are in [`docs/booking-mvp.md`](../docs/booking-mvp.md). Code terms and what the player sees are in [`GLOSSARY.md`](GLOSSARY.md).

## Run

```sh
flutter pub get
flutter run                                              # API at http://10.0.2.2:8080, the host's localhost from the Android emulator
flutter run --dart-define=API_URL=https://kettik.duckdns.org   # against production
```

The API URL is a compile-time constant in [`lib/core/data/api.dart`](lib/core/data/api.dart), so pass `API_URL` to `flutter build` too. To run the API locally, see [`backend/README.md`](../backend/README.md).

An invitation link opens `API_URL`'s page `/g/{id}`. To try the app's side without a server that vouches for it:

```sh
adb shell am start -a android.intent.action.VIEW -d "kettik://open/g/<game id>"
```

## Layout

```
lib/
  app/          app root, theme and locale setup
  core/
    data/       API client, session token (flutter_secure_storage), games store with polling
    domain/     Game, places, money and auth models
    ui/         theme, shared widgets, pitch view, formatting
  features/     one folder per screen group: auth, feed, game, booking, create, ticket, profile
  l10n/         translations
```

## Translations

Strings are in `lib/l10n/app_ru.arb` (the template), `app_kk.arb` and `app_en.arb`. Add a key to all three; `flutter pub get` or any build regenerates `app_localizations*.dart`.

## Branding

Fonts (Montserrat, Onest) and brand SVGs are in `assets/`. The app icon is built from `branding/` with `dart run flutter_launcher_icons`. The source logo files are in [`kettik-balance-green/`](../kettik-balance-green/).
