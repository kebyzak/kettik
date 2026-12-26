import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';

import 'package:kettik/core/domain/game.dart';
import 'package:kettik/core/domain/money.dart';
import 'package:kettik/core/scope.dart';
import 'package:kettik/core/ui/format.dart';
import 'package:kettik/core/ui/parts.dart';
import 'package:kettik/core/ui/pitch_view.dart';
import 'package:kettik/core/ui/theme.dart';
import 'package:kettik/core/ui/words.dart';
import 'package:kettik/features/booking/confirmed_screen.dart';
import 'package:kettik/features/game/game_screen.dart';

class HoldScreen extends StatefulWidget {
  const HoldScreen({
    super.key,
    required this.gameId,
    required this.number,
    this.openPage = _openInApp,
  });

  final String gameId;
  final int number;
  final Future<bool> Function(Uri page) openPage;

  static Future<bool> _openInApp(Uri page) =>
      launchUrl(page, mode: LaunchMode.inAppBrowserView);

  @override
  State<HoldScreen> createState() => _HoldScreenState();
}

class _HoldScreenState extends State<HoldScreen> {
  static const _askEvery = Duration(seconds: 3);

  Timer? _asking;
  var _opening = false;

  String get gameId => widget.gameId;
  int get number => widget.number;

  @override
  void dispose() {
    _asking?.cancel();
    super.dispose();
  }

  Future<void> _pay(BuildContext context) async {
    final scope = AppScope.of(context);
    final lang = context.l10n.localeName;
    setState(() => _opening = true);
    try {
      final page = await scope.store.pay(gameId, number);
      if (page == null) {
        if (context.mounted) _land(context);
        return;
      }
      final opened = await widget.openPage(
        page.replace(queryParameters: {'lang': lang}),
      );
      if (!opened) throw const BookingRejected(Rejection.failed);
      if (!mounted) return;
      _asking?.cancel();
      _asking = Timer.periodic(_askEvery, (_) => _ask());
    } on BookingRejected catch (e) {
      if (context.mounted) tell(context, e.reason);
    } on PlatformException {
      if (context.mounted) tell(context, Rejection.failed);
    } finally {
      if (mounted) setState(() => _opening = false);
    }
  }

  /// The bank tells the server, not the app, so ask until the place is paid.
  Future<void> _ask() async {
    final scope = AppScope.of(context);
    await scope.store.reload(gameId);
    if (!mounted || _asking == null) return;
    final place = scope.store.game(gameId, scope.now()).placeAt(number);
    if (place is! PaidPlace || place.player.id != scope.me?.id) return;
    _asking?.cancel();
    _asking = null;
    if (await supportsCloseForLaunchMode(LaunchMode.inAppBrowserView)) {
      await closeInAppWebView();
    }
    if (mounted) _land(context);
  }

  void _land(BuildContext context) {
    final scope = AppScope.of(context);
    final confirmed =
        scope.store.game(gameId, scope.now()).status == GameStatus.confirmed;
    landOn(
      context,
      confirmed ? ConfirmedScreen(gameId: gameId) : GameScreen(gameId: gameId),
    );
  }

  Future<void> _release(BuildContext context) async {
    try {
      await AppScope.of(context).store.release(gameId, number);
    } on BookingRejected catch (e) {
      if (context.mounted) tell(context, e.reason);
      return;
    }
    if (context.mounted) Navigator.of(context).pop();
  }

  @override
  Widget build(BuildContext context) {
    final scope = AppScope.of(context);
    return ListenableBuilder(
      listenable: scope.store,
      builder: (context, _) => EverySecond(
        builder: (context) {
          final now = scope.now();
          final me = scope.me;
          final g = scope.store.game(gameId, now);
          final place = g.placeAt(number);
          final held = place is HeldPlace && place.player.id == me?.id;
          return Scaffold(
            body: SafeArea(
              child: ListView(
                padding: const EdgeInsets.fromLTRB(20, 0, 20, 24),
                children: [
                  Align(
                    alignment: Alignment.centerLeft,
                    child: Transform.translate(
                      offset: const Offset(-12, 0),
                      child: Back(tooltip: context.l10n.backToGame),
                    ),
                  ),
                  ClipRRect(
                    borderRadius: BorderRadius.circular(24),
                    child: ColoredBox(
                      color: K.verge,
                      child: PitchView(
                        kinds: kindsOf(g, me),
                        numbers: false,
                        pulse: held ? number : null,
                        overlay: Text(
                          held
                              ? context.l10n.placeYours(number)
                              : context.l10n.placeFreed,
                          style: display(22),
                        ),
                      ),
                    ),
                  ),
                  const SizedBox(height: 12),
                  if (held)
                    _Timer(left: place.until.difference(now))
                  else
                    const _Lapsed(),
                  const SizedBox(height: 12),
                  Sheet(
                    padding: const EdgeInsets.fromLTRB(20, 16, 20, 16),
                    child: Column(
                      children: [
                        _Fact(context.l10n.factGame, g.venue.name),
                        _Fact(
                          context.l10n.factWhen,
                          '${shortDay(context.l10n, g.start)} · ${hm(g.start)}',
                        ),
                        _Fact(
                          context.l10n.factRent,
                          context.l10n.rentFor(formatTenge(g.rent), g.size),
                        ),
                        const Divider(height: 16, color: K.line),
                        Row(
                          children: [
                            Text(
                              context.l10n.yourShare,
                              style: body(15, weight: 600),
                            ),
                            const Spacer(),
                            Text(
                              formatTenge(g.shareOf(number)),
                              style: display(15),
                            ),
                          ],
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(height: 16),
                  if (g.status == GameStatus.confirmed)
                    RuleLine(context.l10n.alreadyFull)
                  else ...[
                    RuleLine(refundPromise(context.l10n, g, g.shareOf(number))),
                    const SizedBox(height: 8),
                    RuleLine(context.l10n.changeMind),
                  ],
                  const SizedBox(height: 8),
                  RuleLine(refundAfterConfirm(context.l10n, g), caveat: true),
                ],
              ),
            ),
            bottomNavigationBar: SafeArea(
              minimum: const EdgeInsets.fromLTRB(20, 8, 20, 16),
              child: held
                  ? Column(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        PillButton(
                          context.l10n.payAmount(
                            formatTenge(g.shareOf(number)),
                          ),
                          onPressed: _opening ? null : () => _pay(context),
                        ),
                        const SizedBox(height: 4),
                        Text(
                          _asking == null
                              ? context.l10n.payByCard
                              : context.l10n.payWaiting,
                          textAlign: TextAlign.center,
                          style: body(13, color: K.ink2),
                        ),
                        PillButton(
                          me!.id == g.organizerId &&
                                  g.status == GameStatus.funding
                              ? context.l10n.cancelGame
                              : context.l10n.releasePlace,
                          style: PillStyle.quiet,
                          height: 44,
                          onPressed: () => _release(context),
                        ),
                      ],
                    )
                  : PillButton(
                      context.l10n.backToGame,
                      onPressed: () => Navigator.of(context).pop(),
                    ),
            ),
          );
        },
      ),
    );
  }
}

class _Timer extends StatelessWidget {
  const _Timer({required this.left});

  final Duration left;

  @override
  Widget build(BuildContext context) {
    final urgent = left < const Duration(minutes: 2);
    final color = urgent ? K.signal : K.ink;
    return Sheet(
      padding: const EdgeInsets.fromLTRB(20, 16, 20, 16),
      child: Row(
        children: [
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  context.l10n.holdingWhilePay,
                  style: body(15, weight: 600),
                ),
                const SizedBox(height: 8),
                ClipRRect(
                  borderRadius: BorderRadius.circular(3),
                  child: LinearProgressIndicator(
                    value: left.inSeconds / placeHold.inSeconds,
                    minHeight: 6,
                    color: color,
                    backgroundColor: K.line,
                  ),
                ),
              ],
            ),
          ),
          const SizedBox(width: 16),
          Semantics(
            liveRegion: false,
            label: context.l10n.timeLeft,
            child: Text(countdown(left), style: display(22, color: color)),
          ),
        ],
      ),
    );
  }
}

class _Lapsed extends StatelessWidget {
  const _Lapsed();

  @override
  Widget build(BuildContext context) => Sheet(
    padding: const EdgeInsets.all(20),
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(context.l10n.timeUp, style: body(15, weight: 600)),
        const SizedBox(height: 4),
        Text(context.l10n.timeUpBody, style: body(13, color: K.ink2)),
      ],
    ),
  );
}

class _Fact extends StatelessWidget {
  const _Fact(this.label, this.value);

  final String label;
  final String value;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.symmetric(vertical: 4),
    child: Row(
      children: [
        Text(label, style: body(15, color: K.ink2)),
        const SizedBox(width: 16),
        Expanded(
          child: Text(
            value,
            textAlign: TextAlign.end,
            overflow: TextOverflow.ellipsis,
          ),
        ),
      ],
    ),
  );
}
