// Package terminal is the web terminal's relay (per-workspace-claude design,
// *The web terminal* and stage 1): a program on a pseudo-terminal Drydock
// owns, rendered on the server by Screen (a VT subset), shown to the one
// auth session that opened it as rendered frames, and typed into by that
// session's POSTs.
//
// The rules it keeps, each of which fails silently when broken:
//
//   - **A relay belongs to the auth session that opened it.** Watch, Input
//     and Resize take the owner and answer ErrNotFound for any other, the
//     same answer as an unknown id. An id is not a secret (terminal.opened
//     carries it to every session's stream); the owner check is the guard.
//     Any session may Close (End) one, since Drydock has one operator and a
//     sign-in left open on one device must not lock out the rest. CloseOwner
//     ends every relay a session opened, which a sign-out calls.
//   - **Redact by default** (design §13.5). Everything typed — a login code
//     included — arrives as bytes, is written to the PTY and zeroed; it is
//     never logged, stored, made an event or put in an error. The rendered
//     screen exists only in memory, only while the program runs, and is wiped
//     when it ends; Drydock keeps no output buffer beyond the live screen and
//     its bounded scrollback. Events carry the View alone: id, kind, state,
//     reason, exit status and times, never a byte of the stream.
//   - **The stream is not an event-log subscription.** A watcher reads frames
//     from the relay itself (Watcher.Next); nothing here subscribes to
//     internal/events, which keeps TestOnlySSESubscribes true.
//   - **Nothing runs unwatched for ever.** A relay ends when its program
//     exits, when it is closed, when its owner signs out — or its session
//     is found ended at the relay's own recheck (OwnerAlive), stream or no
//     stream — after Idle with nothing
//     typed and no resize (watching is not activity: a phone left on the page
//     must not keep a signed-in `claude` running), and when the manager's
//     life.Group stops. Every end kills the local process, then removes what
//     the Launcher made (Remove, under sys.Cleanup on the injected clock), and
//     only then announces terminal.ended — so a relay reported over has
//     nothing left running, and the next can open at once.
//   - **Caps.** One relay per key (a Kind and its workspace: one fleet-wide
//     sign-in under the shared layout) and MaxPerOwner per auth session. A
//     second Open of a key already held returns that relay's View with
//     ErrInProgress: its owner re-attaches (*Sign in* pressed again), and
//     another device is offered *End*.
//
// # Rules and details
//
// Manager.Open writes terminal.opened before it returns (the route's 202), so
// a client that reads the stream from its request's position always sees it,
// then the relay's goroutine — one per relay, in the manager's life.Group
// (Start), with its launch, reader and writer as helpers in the same group —
// starts the program through the Kind's Launcher on a PTY of the size asked
// for. The PTY start is subproc.PTYRunner.StartPTY (StartProc), the one PTY
// start, with the program resolved by name and no shell.
//
// Input is a line (its text, a 60 ms pause, then CR, as Spike 11's line box
// sends it: Ink reads a CR in the same write as a paste, not as Enter), text
// with no Enter, or a named key (Keys); arrows follow the program's cursor
// key mode (DECCKM). Each write's buffer is zeroed once written. A queue that
// the program has not drained (256 writes) refuses more (ErrBacklog) rather
// than dropping a keystroke silently. Screen's replies to the program's
// queries (cursor position, device attributes, colours) go through the same
// queue.
//
// Watcher.Next returns the current frame and a channel closed at the next
// change; the frame after the end carries the final View and no screen. The
// scrollback is sent only when its version moved. Rate limiting is the
// route's.
//
// Shared layout (stage 1): the one Kind is KindSignIn, fleet-wide, whose
// Launcher (in production, internal/login's helper on the shared volume)
// runs plain interactive `claude`; the server's OnEnd asks the identity watch
// for a check, since only the credential file can say whether a login
// happened. In the per-workspace mode (stage 2) KindSignIn is a workspace's:
// its Launcher (internal/wsclaude) execs the Feature's `drydock signin --web
// <id>` straight on the relay's PTY in that workspace's container — no tmux
// between (signin-without-tmux design), so Claude Code's OSC 8 link to the
// sign-in URL arrives whole — keyed by the workspace, and CloseWorkspace
// ends a workspace's relays when it stops or goes (reason workspace). The
// command's exit code is the relay's, and a sign-in relay's natural end
// says what it means (message): 75 taken over from a terminal in the
// container (ExitTakenOver), 73 declined beside a sign-in already running
// (ExitDeclined), 64 or 127 a Feature too old for --web (ExitUsage,
// ExitNoCommand), which says to rebuild the workspace. Live tells whether a
// relay of a kind is open for a workspace (the session start after a Sign
// in waits for none). KindSession is View session: a tmux client attached
// to =drydock in a workspace's container, whose end only detaches; it
// declares what Screen draws (wsclaude.TmuxClient: UTF-8, 256 colours, RGB,
// hyperlinks) and turns its session's status line off.
//
// A snapshot adds two things to the screen's text (present.go): an http(s)
// URL the program printed as bare text is a link to the whole URL on every
// row it spans, for a tmux older than 3.4 that drops OSC 8 (View session's
// still; a test can switch it off, SetNoBareLinks) — found across
// soft wraps (autowrap marks a row's last cell) and, by a heuristic resting
// on Claude Code's output, across a URL a program broke at the row's edge
// itself, as Claude Code breaks its sign-in URL (a whole row of URL
// characters in one style other than the default, the next row going on in
// that style and not starting a URL of its own); and a single emoji whose
// default presentation is text (⚠ ✔ ⏺ …) gets VS15, so the page never draws
// it as a colour emoji ignoring its run's colour.
package terminal
