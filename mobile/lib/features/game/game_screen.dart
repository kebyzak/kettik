import 'package:material_ui/material_ui.dart';

import 'package:kettik/core/domain/game.dart';
import 'package:kettik/core/domain/money.dart';
import 'package:kettik/core/scope.dart';
import 'package:kettik/core/ui/format.dart';
import 'package:kettik/core/ui/parts.dart';
import 'package:kettik/core/ui/pitch_view.dart';
import 'package:kettik/core/ui/theme.dart';
import 'package:kettik/core/ui/words.dart';
import 'package:kettik/features/auth/sign_in.dart';
import 'package:kettik/features/booking/hold_screen.dart';
import 'package:kettik/features/game/invite_sheet.dart';
import 'package:kettik/features/ticket/ticket_screen.dart';

class GameScreen extends StatefulWidget {
  const GameScreen({super.key, required this.gameId});

  final String gameId;

  @override
  State<GameScreen> createState() => _GameScreenState();
}

class _GameScreenState extends State<GameScreen> {
  int? _selected;

  Future<void> _take(int number) async {
    final me = await signIn(context);
    if (me == null || !mounted) return;
    final store = AppScope.of(context).store;
    try {
      await store.hold(widget.gameId, number);
    } on BookingRejected catch (e) {
      if (mounted) _explain(e.reason);
      return;
    }
    if (mounted) {
      open(context, HoldScreen(gameId: widget.gameId, number: number));
    }
  }

  Future<void> _joinWaitlist() async {
    final me = await signIn(context);
    if (me == null || !mounted) return;
    await _try(AppScope.of(context).store.joinWaitlist(widget.gameId));
  }

  Future<void> _try(Future<void> request) async {
    try {
      await request;
    } on BookingRejected catch (e) {
      if (mounted) tell(context, e.reason);
    }
  }

  void _explain(Rejection reason) => showModalBottomSheet<void>(
    context: context,
    backgroundColor: K.sheet,
    shape: const RoundedRectangleBorder(
      borderRadius: BorderRadius.vertical(top: Radius.circular(28)),
    ),
    builder: (sheet) => Padding(
      padding: const EdgeInsets.fromLTRB(20, 24, 20, 28),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(context.l10n.takeFailedTitle, style: display(22)),
          const SizedBox(height: 8),
          Text(
            rejectionText(context.l10n, reason),
            style: body(15, color: K.ink2),
          ),
          const SizedBox(height: 20),
          PillButton(
            context.l10n.pickAnother,
            onPressed: () => Navigator.of(sheet).pop(),
          ),
        ],
      ),
    ),
  );

  void _confirmLeave(Game g, int number, bool organizer) =>
      showModalBottomSheet<void>(
        context: context,
        backgroundColor: K.sheet,
        shape: const RoundedRectangleBorder(
          borderRadius: BorderRadius.vertical(top: Radius.circular(28)),
        ),
        builder: (sheet) => Padding(
          padding: const EdgeInsets.fromLTRB(20, 24, 20, 28),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                organizer
                    ? context.l10n.cancelGameQuestion
                    : context.l10n.leaveGameQuestion,
                style: display(22),
              ),
              const SizedBox(height: 8),
              Text(
                organizer
                    ? context.l10n.cancelGameBody
                    : context.l10n.leaveGameBody(
                        formatTenge(g.shareOf(number)),
                        number,
                      ),
                style: body(15, color: K.ink2),
              ),
              const SizedBox(height: 20),
              PillButton(
                organizer ? context.l10n.cancelGame : context.l10n.leave,
                onPressed: () async {
                  Navigator.of(sheet).pop();
                  try {
                    await AppScope.of(context).store
                        .leave(widget.gameId, number);
                  } on BookingRejected catch (e) {
                    if (mounted) tell(context, e.reason);
                  }
                },
              ),
              PillButton(
                context.l10n.stay,
                style: PillStyle.quiet,
                height: 44,
                onPressed: () => Navigator.of(sheet).pop(),
              ),
            ],
          ),
        ),
      );

  @override
  Widget build(BuildContext context) {
    final scope = AppScope.of(context);
    return ListenableBuilder(
      listenable: scope.store,
      builder: (context, _) => EverySecond(
        builder: (context) {
          final now = scope.now();
          final me = scope.me;
          final g = scope.store.game(widget.gameId, now);
          final kinds = kindsOf(g, me);
          final (status, statusColor) = statusWords(context.l10n, g);
          return Scaffold(
            body: SafeArea(
              child: ListView(
                padding: const EdgeInsets.fromLTRB(20, 0, 20, 24),
                children: [
                  Row(
                    children: [
                      Transform.translate(
                        offset: const Offset(-12, 0),
                        child: const Back(),
                      ),
                      const Spacer(),
                      Text(
                        status,
                        style: body(13, weight: 600, color: statusColor),
                      ),
                      if (_taking(g) && now.isBefore(g.replaceDeadline))
                        Transform.translate(
                          offset: const Offset(12, 0),
                          child: IconButton(
                            tooltip: context.l10n.invite,
                            icon: const Icon(
                              Icons.share_rounded,
                              size: 22,
                              color: K.ink,
                            ),
                            onPressed: () => showInvite(context, g),
                          ),
                        ),
                    ],
                  ),
                  Text(g.venue.name, style: display(22)),
                  const SizedBox(height: 4),
                  Text(
                    '${longDate(context.l10n, g.start)} · ${timeRange(g.start, g.end)} · ${g.venue.address}',
                    style: body(15, color: K.ink2),
                  ),
                  const SizedBox(height: 16),
                  ClipRRect(
                    borderRadius: BorderRadius.circular(24),
                    child: ColoredBox(
                      color: K.verge,
                      child: PitchView(
                        kinds: kinds,
                        selected: _selected,
                        overlay: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text.rich(
                              TextSpan(
                                children: [
                                  TextSpan(
                                    text: '${g.paidCount}',
                                    style: display(28),
                                  ),
                                  TextSpan(
                                    text: '/${g.size}',
                                    style: display(
                                      28,
                                      weight: 500,
                                      color: K.ink2,
                                    ),
                                  ),
                                ],
                              ),
                            ),
                            Text(
                              context.l10n.paidCaption,
                              style: body(13, color: K.ink2),
                            ),
                          ],
                        ),
                      ),
                    ),
                  ),
                  const SizedBox(height: 12),
                  Text(
                    '${formatName(context.l10n, g.size, g.teams)} · ${levelName(context.l10n, g.level).toLowerCase()}',
                    style: body(13, color: K.ink2),
                  ),
                  const SizedBox(height: 16),
                  Sheet(
                    padding: const EdgeInsets.fromLTRB(12, 16, 12, 8),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Padding(
                          padding: const EdgeInsets.only(left: 4, bottom: 8),
                          child: Text(
                            context.l10n.lineup,
                            style: display(13, weight: 500, color: K.ink2),
                          ),
                        ),
                        _Lineup(
                          game: g,
                          me: me,
                          now: now,
                          selected: _selected,
                          onSelect: (n) => setState(
                            () => _selected = _selected == n ? null : n,
                          ),
                          onTake: _take,
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(height: 16),
                  RuleLine(
                    refundPromise(
                      context.l10n,
                      g,
                      g.shareOf(g.numberOf(me) ?? g.size),
                    ),
                  ),
                  const SizedBox(height: 8),
                  RuleLine(refundAfterConfirm(context.l10n, g), caveat: true),
                ],
              ),
            ),
            bottomNavigationBar: SafeArea(
              minimum: const EdgeInsets.fromLTRB(20, 8, 20, 16),
              child: _action(context, g, me, now),
            ),
          );
        },
      ),
    );
  }

  bool _taking(Game g) =>
      g.status == GameStatus.funding || g.status == GameStatus.confirmed;

  Widget _action(BuildContext context, Game g, Player? me, DateTime now) {
    final mine = g.numberOf(me);
    if (mine != null && g.placeAt(mine) is HeldPlace) {
      return PillButton(
        context.l10n.payPlace(mine, formatTenge(g.shareOf(mine))),
        onPressed: () => open(context, HoldScreen(gameId: g.id, number: mine)),
      );
    }
    if (mine != null && g.status == GameStatus.confirmed) {
      return PillButton(
        context.l10n.openTicket,
        onPressed: () => open(context, TicketScreen(gameId: g.id)),
      );
    }
    if (mine != null) {
      final inSquad = Text(
        context.l10n.inSquad(mine),
        textAlign: TextAlign.center,
        style: body(13, color: K.ink2),
      );
      if (g.status != GameStatus.funding) return inSquad;
      final organizer = me!.id == g.organizerId;
      return Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          inSquad,
          const SizedBox(height: 8),
          if (organizer) ...[
            PillButton(
              context.l10n.invite,
              onPressed: () => showInvite(context, g),
            ),
            const SizedBox(height: 8),
          ],
          PillButton(
            organizer ? context.l10n.cancelGame : context.l10n.leaveWithRefund,
            style: PillStyle.outline,
            height: 44,
            onPressed: () => _confirmLeave(g, mine, organizer),
          ),
        ],
      );
    }
    final free = kindsOf(g, me).indexOf(SpotKind.free) + 1;
    final taking = _taking(g);
    if (taking && free > 0) {
      return PillButton(
        context.l10n.takePlace(free, formatTenge(g.shareOf(free))),
        onPressed: () => _take(free),
      );
    }
    if (taking && now.isBefore(g.replaceDeadline)) {
      return _waitlist(context, g, me);
    }
    return PillButton(statusWords(context.l10n, g).$1, onPressed: null);
  }

  Widget _waitlist(BuildContext context, Game g, Player? me) {
    if (g.isWaiting(me)) {
      return Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          PillButton(
            context.l10n.waitlistIn,
            onPressed: null,
            style: PillStyle.outline,
          ),
          PillButton(
            context.l10n.waitlistQuit,
            style: PillStyle.quiet,
            height: 44,
            onPressed: () =>
                _try(AppScope.of(context).store.quitWaitlist(g.id)),
          ),
        ],
      );
    }
    if (g.waitlistUntil case final until?) {
      return PillButton(
        context.l10n.waitlistFirstUntil(hm(until)),
        onPressed: null,
      );
    }
    return Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        PillButton(context.l10n.waitlistJoin, onPressed: _joinWaitlist),
        const SizedBox(height: 4),
        Text(
          context.l10n.waitlistLead(waitlistWindow.inMinutes),
          textAlign: TextAlign.center,
          style: body(13, color: K.ink2),
        ),
      ],
    );
  }
}

class _Lineup extends StatelessWidget {
  const _Lineup({
    required this.game,
    required this.me,
    required this.now,
    required this.selected,
    required this.onSelect,
    required this.onTake,
  });

  final Game game;
  final Player? me;
  final DateTime now;
  final int? selected;
  final ValueChanged<int> onSelect;
  final ValueChanged<int> onTake;

  @override
  Widget build(BuildContext context) {
    final half = (game.size / 2).ceil();
    Widget column(int from, int to) => Expanded(
      child: Column(
        children: [for (var n = from; n <= to; n++) _row(context, n)],
      ),
    );
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        column(1, half),
        const SizedBox(width: 12),
        column(half + 1, game.size),
      ],
    );
  }

  Widget _row(BuildContext context, int n) {
    final place = game.placeAt(n);
    final kind = kindOf(place, me, waiting: game.isWaiting(me));
    final (name, meta, metaColor) = switch (place) {
      FreePlace() => (context.l10n.take, '', K.ink2),
      HeldPlace(:final player, :final until) => (
        player.id == me?.id ? context.l10n.you : player.name,
        countdown(until.difference(now)),
        K.signal,
      ),
      PaidPlace(:final player, leaving: true) when player.id == me?.id => (
        context.l10n.you,
        context.l10n.seekingReplacement,
        K.signal,
      ),
      PaidPlace(:final player, leaving: true) when kind != SpotKind.free => (
        player.name,
        context.l10n.seekingReplacement,
        K.ink2,
      ),
      PaidPlace(:final player, leaving: true) => (
        context.l10n.take,
        context.l10n.insteadOf(player.name),
        K.ink2,
      ),
      PaidPlace(:final player) => (
        player.id == me?.id ? context.l10n.you : player.name,
        '',
        K.ink2,
      ),
    };
    final free = kind == SpotKind.free;
    final isOrganizer = place is PaidPlace &&
        !place.leaving &&
        place.player.id == game.organizerId;
    return Material(
      color: selected == n ? K.chalk : Colors.transparent,
      borderRadius: BorderRadius.circular(20),
      child: InkWell(
        borderRadius: BorderRadius.circular(20),
        onTap: () => free ? onTake(n) : onSelect(n),
        child: SizedBox(
          height: 44,
          child: Row(
            children: [
              PlaceChip(n, kind),
              const SizedBox(width: 8),
              Expanded(
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.baseline,
                  textBaseline: TextBaseline.alphabetic,
                  children: [
                    Flexible(
                      child: Text(
                        name,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: body(
                          15,
                          weight: free ? 600 : 400,
                          color: free ? K.pitchText : K.ink,
                        ),
                      ),
                    ),
                    if (isOrganizer) ...[
                      const SizedBox(width: 4),
                      Text(
                        '(${context.l10n.organizer})',
                        style: body(11, color: K.ink2),
                      ),
                    ],
                  ],
                ),
              ),
              if (meta.isNotEmpty)
                Text(
                  meta,
                  style:
                      (meta.contains(':') ? display(11, weight: 600) : body(11))
                          .copyWith(color: metaColor),
                ),
              const SizedBox(width: 4),
            ],
          ),
        ),
      ),
    );
  }
}
