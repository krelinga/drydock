# shellcheck shell=bash
# A run's state as run.sh writes it, for the example record in
# vscode-connect.md ("The run record"): test/docs renders this with lib.sh
# and requires the document's example to be exactly that rendering. The
# values are made up but shaped like a real run's.

rec_set run.id 20261212T150405Z
rec_set run.commit 0123456789abcdef0123456789abcdef01234567
rec_set run.started 2026-12-12T15:04:05Z
rec_set run.finished 2026-12-12T15:58:40Z
rec_set ver.release vX.Y.Z
rec_set ver.server 'vX.Y.Z (api 1)'
rec_set ver.vsix 'X.Y.Z (sha256 5e1f…, matches SHA256SUMS)'
rec_set ver.os 'macOS 26.5.1 (25F80)'
rec_set ver.vscode '1.150.0 (c1c08d4bc39acf595a956a93846b9cd257d466af, arm64)'
rec_set ver.remotessh 0.128.0
rec_set ver.devcontainers '0.489.0 (newer than the 0.470.0 internal/vscode was read from: vscode-bump.md part B is owed)'
rec_set host.ssh devbox
rec_set host.link devbox

for s in 1.1 1.2 1.3 1.4 1.5 1.7 1.9 2.1 2.2 2.3 2.4 2.5 2.6 2.7 3; do check "$s" ok measured; finish "$s"; done
rec_set time.1.3 '1 min 12 s'
check 1.6 ok hello-world
finish 1.6
step_note 1.6 "the approval half not run: owner/dind's host access was approved before (an earlier run), so nothing stopped; a fresh repository exercises it"
skip 1.8 'clone is drydock-only: the SSH user cannot read /srv/drydock/ws/01JF…/drydock-testbed-a'

rec_set spike.2 holds
rec_set spike.3.attached attached-container
rec_set spike.3.dev 'not run (the clone is drydock-only, 0700)'
rec_set spike.4.native holds
rec_set spike.4.notfound 'workbench.action.quickInputAccept, workbench.action.dialog.accept'
rec_set spike.5 can
rec_set spike.6 holds
rec_set spike.6.control 'failed as expected'
rec_set probe.digest '8692c10daac5b359d84a160da80cab4320410d424d71a035221e3a74676f0160 (packed on the laptop from 0123456789abcdef0123456789abcdef01234567)'
rec_set probe.config 'no (as of 2.2; 2.7 and part 3 look again)'

answer Q1.2a 'Which message appeared?' 'r (Drydock refused this token: it was revoked or has expired, …)'
answer Q1.2b "Did it say 'Signed in to Drydock vX.Y.Z as \"VS Code on mac (drydock ritual 20261212T150405Z)\".'?" y
answer Q1.3a "Did the notification end 'krelinga/drydock-testbed-a is running. Connect opens it over SSH to devbox.' with a Connect button, naming exactly devbox?" y

evidence 1.2 '2026-12-12 15:06:01.112 [info] signed in to https://drydock.example.com (Drydock vX.Y.Z, api 1) as "VS Code on mac (drydock ritual 20261212T150405Z)", scopes read, lifecycle, approve'
evidence 1.5 '2026-12-12 15:09:44.020 [info] drydock.refreshRepositories: refused in a attached-container window (§8 rule 1)'
evidence 2.3 'probe: #2 drydock.refreshRepositories: ran, returned undefined'

note 'drydock.url was unset in user settings; the script set it to https://drydock.example.com (and leaves it)'
