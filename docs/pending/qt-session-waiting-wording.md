# Pending notes: qt-session-waiting-wording (2026-12-25)
To fold into docs/STATUS.md.

## Done
- internal/web/templates/session.html: the waiting-list message now says who gets the games finished while waiting; internal/web/session_test.go checks the new text.
- Resolves this part of the "Follower" open issues: the "Full" text on /session ... change the text or move the mark? Ryan chose the text (2026-12-25).

## Behavior read from the code
- A waiting player never connects, so their follow mark is not touched (internal/follow/follow.go, Run).
- With no mark, the first connection starts one at that moment (internal/store/follow.go, FollowMark): earlier games are not added.
- With a mark, closeGap exports the rated games since it (internal/follow/player.go).
- Turning following on after it was off deletes the mark (internal/store/coach.go, SetFollowing).

## Deviations from brief
- The brief's sample wording treats everyone followed before as caught up. The condition is narrower: a place held since following was last turned on. Someone who turned it off and on, got a place again and is now waiting is caught up.
- CI not watched (launch prompt).

## Checks
- `GOFLAGS=-p=2 make check` exit 0: lint pass; Go tests pass with -race (some packages cached); ruff pass; pytest 111 passed, 8 skipped. 330 `func Test` lines, TestMain left out.
- `go test -race -count=1 ./internal/web` with the compose Postgres and Kafka: pass.

## Not verified
- /session in a browser while on the waiting list.

## Open issues
- Following turned off and on within 30 s keeps the open stream and leaves no mark until the next connection. If that next connection comes after a wait, the games in between are not added, although the message says they are (read, not tested; already noted in STATUS for the stream itself).

## Decisions
None.
