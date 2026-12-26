import 'package:kettik/core/data/api.dart';

/// The link an invited player opens. The server answers it with a page about
/// the game, for phones that don't hand it to the app.
Uri inviteLink(String gameId, String lang) =>
    Uri.parse('$apiUrl/g/$gameId?lang=$lang');

/// Telegram's own "send to" screen, with the link and the text filled in.
Uri telegramShare(Uri link, String text) => Uri.parse(
  'https://t.me/share/url?url=${Uri.encodeComponent('$link')}&text=${Uri.encodeComponent(text)}',
);

final _id = RegExp(r'^[0-9a-fA-F-]{36}$');

/// The game a link leads to, or null when it leads to none. The system passes
/// `https://<server>/g/<id>` and `kettik://open/g/<id>`, at times without the
/// host.
String? invitedGame(String link) => switch (Uri.tryParse(link)?.pathSegments) {
  ['g', final id] when _id.hasMatch(id) => id,
  _ => null,
};
