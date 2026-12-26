import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';

import 'package:kettik/core/data/invite_link.dart';
import 'package:kettik/core/domain/game.dart';
import 'package:kettik/core/domain/money.dart';
import 'package:kettik/core/ui/format.dart';
import 'package:kettik/core/ui/parts.dart';
import 'package:kettik/core/ui/theme.dart';
import 'package:kettik/core/ui/words.dart';

Future<void> showInvite(BuildContext context, Game g) {
  final l = context.l10n;
  final link = inviteLink(g.id, l.localeName);

  Future<void> send() async {
    final text = l.inviteText(
      longDate(l, g.start),
      timeRange(g.start, g.end),
      g.venue.name,
      formatTenge(g.shareOf(g.size)),
    );
    var opened = false;
    try {
      opened = await launchUrl(
        telegramShare(link, text),
        mode: LaunchMode.externalApplication,
      );
    } on PlatformException {
      // told below
    }
    if (!opened && context.mounted) tell(context, Rejection.failed);
  }

  Future<void> copy() async {
    await Clipboard.setData(ClipboardData(text: '$link'));
    if (!context.mounted) return;
    ScaffoldMessenger.of(context)
        .showSnackBar(SnackBar(content: Text(l.inviteCopied)));
  }

  return showModalBottomSheet<void>(
    context: context,
    backgroundColor: K.sheet,
    shape: const RoundedRectangleBorder(
      borderRadius: BorderRadius.vertical(top: Radius.circular(28)),
    ),
    builder: (sheet) => SafeArea(
      minimum: const EdgeInsets.fromLTRB(20, 24, 20, 28),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(l.invite, style: display(22)),
          const SizedBox(height: 8),
          Text(l.inviteLead, style: body(15, color: K.ink2)),
          const SizedBox(height: 20),
          PillButton(
            l.inviteTelegram,
            onPressed: () {
              Navigator.of(sheet).pop();
              send();
            },
          ),
          const SizedBox(height: 8),
          PillButton(
            l.inviteCopy,
            style: PillStyle.outline,
            onPressed: () {
              Navigator.of(sheet).pop();
              copy();
            },
          ),
        ],
      ),
    ),
  );
}
