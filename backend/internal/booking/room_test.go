package booking

import (
	"slices"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

// fullRoom is a confirmed game of three paid players, a day ahead.
func fullRoom(waiting ...string) *room {
	r := &room{Status: confirmed, Organizer: "a", Start: t0.Add(24 * time.Hour), Deadline: t0.Add(time.Hour), Waiting: waiting}
	for i, id := range []string{"a", "b", "c"} {
		player, payment := id, "pay-"+id
		r.Places = append(r.Places, place{Number: i + 1, Share: 1000, Player: &player, Payment: &payment})
	}
	return r
}

func want(t *testing.T, what string, got, want error) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: got %v, want %v", what, got, want)
	}
}

func TestLeftPlaceGoesToTheWaitingListFirst(t *testing.T) {
	r := fullRoom("w1", "w2")
	want(t, "leave", r.leave(2, "b", t0), nil)
	want(t, "stranger inside the window", r.hold(2, "x", t0.Add(9*time.Minute)), waitlistFirst)
	want(t, "joining inside the window", r.wait("x", t0.Add(9*time.Minute)), placesOpen)
	want(t, "either waiter may take it", r.hold(2, "w2", t0.Add(9*time.Minute)), nil)
	want(t, "the other is too late", r.hold(2, "w1", t0.Add(9*time.Minute)), placeTaken)

	r.credit("pay-w2", *r.Places[1].ReplHold, t0.Add(10*time.Minute))
	if !is(r.Places[1].Player, "w2") || !slices.Equal(r.Waiting, []string{"w1"}) {
		t.Fatalf("after paying: place %+v, waiting %v", r.Places[1], r.Waiting)
	}
	if !slices.Equal(r.refunds, []refund{{"pay-b", "replaced"}}) {
		t.Fatalf("refunds %v", r.refunds)
	}
}

func TestLeftPlaceOpensToEveryoneAfterTheWindow(t *testing.T) {
	r := fullRoom("w1")
	want(t, "leave", r.leave(2, "b", t0), nil)
	want(t, "stranger", r.hold(2, "x", t0.Add(10*time.Minute)), nil)
}

func TestLeftPlaceOpensAtOnceWithNobodyWaiting(t *testing.T) {
	r := fullRoom()
	want(t, "leave", r.leave(2, "b", t0), nil)
	want(t, "stranger", r.hold(2, "x", t0), nil)
}

// A waiter who takes the place but doesn't pay keeps their turn, and the
// place goes back on offer.
func TestWaiterKeepsTheirTurnUntilPaid(t *testing.T) {
	r := fullRoom("w1")
	want(t, "leave", r.leave(2, "b", t0), nil)
	want(t, "hold", r.hold(2, "w1", t0), nil)
	want(t, "release", r.release(2, "w1", t0.Add(time.Minute)), nil)
	want(t, "stranger still waits", r.hold(2, "x", t0.Add(2*time.Minute)), waitlistFirst)
	want(t, "hold again", r.hold(2, "w1", t0.Add(2*time.Minute)), nil)
}

func TestJoiningTheWaitingList(t *testing.T) {
	r := fullRoom()
	want(t, "someone in the game", r.wait("a", t0), alreadyInGame)
	want(t, "join", r.wait("x", t0), nil)
	want(t, "join twice", r.wait("x", t0), nil)
	if !slices.Equal(r.Waiting, []string{"x"}) {
		t.Fatalf("waiting %v", r.Waiting)
	}
	want(t, "too late for a replacement", r.wait("y", r.replaceDeadline()), fundingClosed)

	r = fullRoom()
	r.Status = held
	r.Places[2].free()
	want(t, "a free place", r.wait("x", t0), placesOpen)
}
