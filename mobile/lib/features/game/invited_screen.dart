import 'package:material_ui/material_ui.dart';

import 'package:kettik/core/data/invite_link.dart';
import 'package:kettik/core/domain/game.dart';
import 'package:kettik/core/scope.dart';
import 'package:kettik/core/ui/parts.dart';
import 'package:kettik/core/ui/theme.dart';
import 'package:kettik/core/ui/words.dart';
import 'package:kettik/features/game/game_screen.dart';

/// A game opened by an invitation link: it may be in neither the feed nor the
/// player's games, so load it first.
class InvitedScreen extends StatefulWidget {
  const InvitedScreen({super.key, required this.link});

  final String link;

  @override
  State<InvitedScreen> createState() => _InvitedScreenState();
}

class _InvitedScreenState extends State<InvitedScreen> {
  late final _gameId = invitedGame(widget.link);
  var _loaded = false;
  Rejection? _failed;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    final id = _gameId;
    if (id == null) {
      _failed = Rejection.notFound;
      return;
    }
    final store = context.getInheritedWidgetOfExactType<AppScope>()!.store;
    try {
      await store.load(id);
      if (mounted) setState(() => _loaded = true);
    } on BookingRejected catch (e) {
      if (mounted) setState(() => _failed = e.reason);
    }
  }

  @override
  Widget build(BuildContext context) {
    if (_loaded) return GameScreen(gameId: _gameId!);
    final failed = _failed;
    return Scaffold(
      body: SafeArea(
        child: Padding(
          padding: const EdgeInsets.fromLTRB(20, 0, 20, 24),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Transform.translate(
                offset: const Offset(-12, 0),
                child: const Back(),
              ),
              const Spacer(),
              Center(
                child: failed == null
                    ? const CircularProgressIndicator(color: K.ink)
                    : Text(
                        rejectionText(context.l10n, failed),
                        textAlign: TextAlign.center,
                        style: body(15, color: K.ink2),
                      ),
              ),
              const Spacer(),
              if (failed != null && failed != Rejection.notFound)
                PillButton(
                  context.l10n.tryAgainShort,
                  onPressed: () {
                    setState(() => _failed = null);
                    _load();
                  },
                ),
            ],
          ),
        ),
      ),
    );
  }
}
