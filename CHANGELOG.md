# Changelog

## [0.29.0](https://github.com/krelinga/drydock/compare/v0.28.0...v0.29.0) (2026-12-19)


### Features

* the Feature switches off claude.ai connectors in every workspace (Feature 2.2.0) ([#295](https://github.com/krelinga/drydock/issues/295)) ([7bf0043](https://github.com/krelinga/drydock/commit/7bf00435faffd2b9d0a89f0324bdfabf668113df))

## [0.28.0](https://github.com/krelinga/drydock/compare/v0.27.0...v0.28.0) (2026-12-17)


### Features

* drydock signin runs claude without tmux, with a takeover (Feature 2.1.0) ([#291](https://github.com/krelinga/drydock/issues/291)) ([453d6ad](https://github.com/krelinga/drydock/commit/453d6ada48e8fbff18c897dcbb709e155785179b))
* Sign in runs drydock signin without tmux, and withholds New while a sign-in runs ([#290](https://github.com/krelinga/drydock/issues/290)) ([c7d3c2d](https://github.com/krelinga/drydock/commit/c7d3c2dd0a3188a38dd1729a51286a09001e2f80))

## [0.27.0](https://github.com/krelinga/drydock/compare/v0.26.1...v0.27.0) (2026-12-17)


### ⚠ BREAKING CHANGES

* Feature 2.0.0 removes the claudeMode option, and Drydock now installs `:2`.
* `drydock serve` no longer accepts `--claude-mode`, `--claude-volume`, `--identity-expiring-window` or `--identity-check-timeout`; `GET /api/meta` no longer returns `claude_mode`; migration 13 drops the shared mode's tables (`supervisor`, `rc_session`, `claude_identity`) and `workspace.environment_id`.
* a database that recorded the shared Claude Code mode is refused, and v0.27.0 has no rollback path; see docs/deploy/first-deployment.md#upgrading-to-v0270

### Features

* refuse a database that recorded the shared Claude Code mode ([#274](https://github.com/krelinga/drydock/issues/274)) ([5b4b4bc](https://github.com/krelinga/drydock/commit/5b4b4bc2363718b7b4d0f4866b76e3d473090cd5))
* workspaces use the drydock Feature 2.0.0, which drops the shared mode ([#284](https://github.com/krelinga/drydock/issues/284)) ([34b590a](https://github.com/krelinga/drydock/commit/34b590a5b836e585118a450326a682a64aaaea2b))


### Bug Fixes

* drydock-session prints its parked message before it records the state ([#287](https://github.com/krelinga/drydock/issues/287)) ([448f1db](https://github.com/krelinga/drydock/commit/448f1db65e4365826a5e0fc4974359c517ad01f8))
* Sign in's URL is one link on every row through a tmux that drops OSC 8 ([#275](https://github.com/krelinga/drydock/issues/275)) ([78968df](https://github.com/krelinga/drydock/commit/78968dfd41b6917899135a95143913e5ee696951))


### Code Refactoring

* remove the shared mode's server half and its tables ([#285](https://github.com/krelinga/drydock/issues/285)) ([55f0573](https://github.com/krelinga/drydock/commit/55f0573ed213aa2409e8ffb2998f67f553fa0a7c))

## [0.26.1](https://github.com/krelinga/drydock/compare/v0.26.0...v0.26.1) (2026-12-17)


### Bug Fixes

* the session wrapper never misses an End that lands as it parks ([#270](https://github.com/krelinga/drydock/issues/270)) ([e75df12](https://github.com/krelinga/drydock/commit/e75df12080dd6241b09decea8799fb074d07fe42))

## [0.26.0](https://github.com/krelinga/drydock/compare/v0.25.0...v0.26.0) (2026-12-17)


### Features

* a drydock command in per-workspace containers signs in, shows status and attaches without the web UI ([#268](https://github.com/krelinga/drydock/issues/268)) ([b3e6aa2](https://github.com/krelinga/drydock/commit/b3e6aa226d0d2fb101ead97b0e8925e1c9f361ff))

## [0.25.0](https://github.com/krelinga/drydock/compare/v0.24.0...v0.25.0) (2026-12-17)


### Features

* a Sign in that ends signed in starts the workspace's session by itself ([#264](https://github.com/krelinga/drydock/issues/264)) ([74a886d](https://github.com/krelinga/drydock/commit/74a886d7e83072c0c1527b0c598a7d8abbcdce25))
* the VS Code extension's per-workspace Claude presses (check sign-in, new, end, restart session) ([#265](https://github.com/krelinga/drydock/issues/265)) ([61b122f](https://github.com/krelinga/drydock/commit/61b122ffe207187d6e9b9fcd29b0673b8b6fa4c0))

## [0.24.0](https://github.com/krelinga/drydock/compare/v0.23.1...v0.24.0) (2026-12-16)


### Features

* an open tab offers a reload once Drydock is updated under it ([#263](https://github.com/krelinga/drydock/issues/263)) ([da897e3](https://github.com/krelinga/drydock/commit/da897e33f9c0c1b3aefaf23d63c6e29b53bc7902))
* the sign-in terminal has a one-press /exit ([#261](https://github.com/krelinga/drydock/issues/261)) ([34ac10a](https://github.com/krelinga/drydock/commit/34ac10a6c6bed51f9cc826e92d8a987f66cfedf8))

## [0.23.1](https://github.com/krelinga/drydock/compare/v0.23.0...v0.23.1) (2026-12-16)


### Bug Fixes

* a terminal open on another device is ended and opened here from the refusal ([#257](https://github.com/krelinga/drydock/issues/257)) ([c4f0905](https://github.com/krelinga/drydock/commit/c4f0905257dbba85a4af2b0497504f79664f5ce8))
* the per-workspace web terminal draws Claude Code's symbols, colours and sign-in link through tmux ([#258](https://github.com/krelinga/drydock/issues/258)) ([0a67e75](https://github.com/krelinga/drydock/commit/0a67e75b56b00c0e21a86d230d229c28d74e98da))

## [0.23.0](https://github.com/krelinga/drydock/compare/v0.22.1...v0.23.0) (2026-12-15)


### Features

* the Claude Code mode switch and per-workspace config volumes ([#246](https://github.com/krelinga/drydock/issues/246)) ([0d7414f](https://github.com/krelinga/drydock/commit/0d7414f5fbfccb0878e3aeacb3e7eace8c9ac0f5))
* the Feature's per-workspace mode: the claude shim, drydock-session and tmux ([#248](https://github.com/krelinga/drydock/issues/248)) ([5c5524d](https://github.com/krelinga/drydock/commit/5c5524d25f89e70349682bfb8596090ead155901))
* the installer's --claude-mode, and the per-workspace mode's runbook ([#255](https://github.com/krelinga/drydock/issues/255)) ([14a5100](https://github.com/krelinga/drydock/commit/14a51008c98c2c7e687bae30a490ef3ab2e6c42e))
* the per-workspace mode's card, and the mode is no longer gated ([#253](https://github.com/krelinga/drydock/issues/253)) ([4df2ecb](https://github.com/krelinga/drydock/commit/4df2ecb91e2fc387b5a9cc9de062a326b5eac27a))
* the per-workspace mode's delete logs out first ([#252](https://github.com/krelinga/drydock/issues/252)) ([d994ee2](https://github.com/krelinga/drydock/commit/d994ee2078c249b6f459b421f1e5ae75f0fd67cb))
* the per-workspace mode's sign-in: its check, its terminal, and step 7's look at the Feature ([#249](https://github.com/krelinga/drydock/issues/249)) ([4b9f853](https://github.com/krelinga/drydock/commit/4b9f85362ba6986228206b61ee246520250033c6))
* the per-workspace session: New, View, End and Restart, its observation, and Restart to apply secret changes ([#250](https://github.com/krelinga/drydock/issues/250)) ([ea85d14](https://github.com/krelinga/drydock/commit/ea85d149470fafffe51136c468d7ab1424deb6ec))


### Bug Fixes

* the per-workspace mode's card in the extension, Check now and the sign-in page settle, and the browser tier's mode switch ([#254](https://github.com/krelinga/drydock/issues/254)) ([31a8d21](https://github.com/krelinga/drydock/commit/31a8d21e452a67ae8f1cc8a135ca93bd031647dd))
* the per-workspace session's observation never undoes a press, and its name and tmux answer are held ([#251](https://github.com/krelinga/drydock/issues/251)) ([656d386](https://github.com/krelinga/drydock/commit/656d3868b60e069b96dbdb441fb8e7d47a047606))

## [0.22.1](https://github.com/krelinga/drydock/compare/v0.22.0...v0.22.1) (2026-12-14)


### Bug Fixes

* retry the Feature install's downloads ([#234](https://github.com/krelinga/drydock/issues/234)) ([3cec63a](https://github.com/krelinga/drydock/commit/3cec63a902fe153ddb6e6eaef98812bcf7d2f55b))

## [0.22.0](https://github.com/krelinga/drydock/compare/v0.21.0...v0.22.0) (2026-12-14)


### Features

* Sign in to Claude through the web terminal ([#232](https://github.com/krelinga/drydock/issues/232)) ([4a65d3f](https://github.com/krelinga/drydock/commit/4a65d3fdfb9e5fd89d7fccdd3d82b866ec5dd806))

## [0.21.0](https://github.com/krelinga/drydock/compare/v0.20.0...v0.21.0) (2026-12-14)


### Features

* serve the web terminal's Sign in ([#230](https://github.com/krelinga/drydock/issues/230)) ([10fbaf5](https://github.com/krelinga/drydock/commit/10fbaf500f9efcbffe0ca7cadcee59a5f17a2732))

## [0.20.0](https://github.com/krelinga/drydock/compare/v0.19.4...v0.20.0) (2026-12-14)


### Features

* the web terminal's relay, with the server-side renderer ([#227](https://github.com/krelinga/drydock/issues/227)) ([035c520](https://github.com/krelinga/drydock/commit/035c5209f93f745609b25739167e41950c30f287))

## [0.19.4](https://github.com/krelinga/drydock/compare/v0.19.3...v0.19.4) (2026-12-11)


### Bug Fixes

* park a session server that keeps hanging before it serves, instead of restarting it forever ([#219](https://github.com/krelinga/drydock/issues/219)) ([2259134](https://github.com/krelinga/drydock/commit/22591344b75c95b7a6b7b2920aa3832157d2d560))

## [0.19.3](https://github.com/krelinga/drydock/compare/v0.19.2...v0.19.3) (2026-12-11)


### Bug Fixes

* say why Drydock could not be reached, and where to look ([#214](https://github.com/krelinga/drydock/issues/214)) ([cbb768d](https://github.com/krelinga/drydock/commit/cbb768dcffa8f87de558ce5ab9089784d96f5e9f))

## [0.19.2](https://github.com/krelinga/drydock/compare/v0.19.1...v0.19.2) (2026-10-30)


### Bug Fixes

* say an approval exposes the host to every running workspace ([#202](https://github.com/krelinga/drydock/issues/202)) ([f2aeb09](https://github.com/krelinga/drydock/commit/f2aeb0934c1b6ed5187c01f8178b2f9b67d9064d))

## [0.19.1](https://github.com/krelinga/drydock/compare/v0.19.0...v0.19.1) (2026-10-30)


### Bug Fixes

* match Open in VS Code to Open in Claude, and confirm a delete with Enter ([#197](https://github.com/krelinga/drydock/issues/197)) ([858bf2e](https://github.com/krelinga/drydock/commit/858bf2ee233dd6c1bf73240fba1da4bb0836c513))

## [0.19.0](https://github.com/krelinga/drydock/compare/v0.18.0...v0.19.0) (2026-10-29)


### Features

* name each workspace's clone folder after its repository ([#195](https://github.com/krelinga/drydock/issues/195)) ([19cb214](https://github.com/krelinga/drydock/commit/19cb21461dfd03c3fe05721c176ece49dc518d5c))

## [0.18.0](https://github.com/krelinga/drydock/compare/v0.17.6...v0.18.0) (2026-10-29)


### Features

* name workspace containers after their repository ([#193](https://github.com/krelinga/drydock/issues/193)) ([955d82a](https://github.com/krelinga/drydock/commit/955d82a995b59bf2891b78f9cfb0c41db7df524c))


### Bug Fixes

* open the Open in VS Code link in a new window ([#192](https://github.com/krelinga/drydock/issues/192)) ([96bda23](https://github.com/krelinga/drydock/commit/96bda23e659a6f505ead71efe4667cf51c0897a2))

## [0.17.6](https://github.com/krelinga/drydock/compare/v0.17.5...v0.17.6) (2026-10-17)


### Bug Fixes

* stop a cancelled devcontainer up's docker clients, and wait for the container it was creating ([#187](https://github.com/krelinga/drydock/issues/187)) ([24acacf](https://github.com/krelinga/drydock/commit/24acacff9855fc54abc9f2a910e3832e36f2cd09))

## [0.17.5](https://github.com/krelinga/drydock/compare/v0.17.4...v0.17.5) (2026-10-17)


### Bug Fixes

* give read-configuration its own time limit ([#185](https://github.com/krelinga/drydock/issues/185)) ([c4d8b61](https://github.com/krelinga/drydock/commit/c4d8b61b51657167f9d418e170784c04eb178fb1))

## [0.17.4](https://github.com/krelinga/drydock/compare/v0.17.3...v0.17.4) (2026-10-17)


### Bug Fixes

* give each devcontainer up its own buildx config, so no workspace builds another's Feature ([#183](https://github.com/krelinga/drydock/issues/183)) ([0b10dd7](https://github.com/krelinga/drydock/commit/0b10dd79ae230b01a01d8d34a675d36cc7083a52))

## [0.17.3](https://github.com/krelinga/drydock/compare/v0.17.2...v0.17.3) (2026-10-13)


### Bug Fixes

* a failed window refresh never reports a successful sign-in as an error ([#175](https://github.com/krelinga/drydock/issues/175)) ([8057bf4](https://github.com/krelinga/drydock/commit/8057bf4bc89024470efe0a57d1151fbd94707261))

## [0.17.2](https://github.com/krelinga/drydock/compare/v0.17.1...v0.17.2) (2026-10-13)


### Bug Fixes

* apply a sign-in to the extension's stream before the command returns, and never wait on a stopped stream ([#173](https://github.com/krelinga/drydock/issues/173)) ([7a0c958](https://github.com/krelinga/drydock/commit/7a0c958a7a5a22ebc1ca17071d3e347214675e3d))

## [0.17.1](https://github.com/krelinga/drydock/compare/v0.17.0...v0.17.1) (2026-10-13)


### Bug Fixes

* skip the vsix only when the tag truly has no package script, and record only real dismissals ([#170](https://github.com/krelinga/drydock/issues/170)) ([d241ed9](https://github.com/krelinga/drydock/commit/d241ed979883f211c8894cbe5ae445d409dc6a72))

## [0.17.0](https://github.com/krelinga/drydock/compare/v0.16.0...v0.17.0) (2026-10-13)


### Features

* ship the VS Code extension as drydock-vscode.vsix on every release ([#168](https://github.com/krelinga/drydock/issues/168)) ([6d093bd](https://github.com/krelinga/drydock/commit/6d093bd2bfc24b56d416a22760e452ad60ecebe7))

## [0.16.0](https://github.com/krelinga/drydock/compare/v0.15.0...v0.16.0) (2026-10-13)


### Features

* approve host access from VS Code, and check the approval's baseline on the server ([#164](https://github.com/krelinga/drydock/issues/164)) ([e883a61](https://github.com/krelinga/drydock/commit/e883a6135928fda7e619585e58a91a2c02f62ae6))

## [0.15.0](https://github.com/krelinga/drydock/compare/v0.14.0...v0.15.0) (2026-10-13)


### Features

* the extension's tree views and its extension-host tier, with Spike 05 ([#162](https://github.com/krelinga/drydock/issues/162)) ([0d84cf9](https://github.com/krelinga/drydock/commit/0d84cf94a8419268ce2bb1f1d0677ef24cf64796))

## [0.14.0](https://github.com/krelinga/drydock/compare/v0.13.0...v0.14.0) (2026-10-13)


### Features

* the extension's hub, clone and follow, connect, and status bar ([#160](https://github.com/krelinga/drydock/issues/160)) ([b44f656](https://github.com/krelinga/drydock/commit/b44f6565dd189fbc8773046aa290f8b3b4c803b3))

## [0.13.0](https://github.com/krelinga/drydock/compare/v0.12.2...v0.13.0) (2026-10-13)


### Features

* the VS Code extension's skeleton: sign in with a token, and its client ([#156](https://github.com/krelinga/drydock/issues/156)) ([10f64ab](https://github.com/krelinga/drydock/commit/10f64abee8e4b47ca8194c11b1f9cbd71b65b2a0))

## [0.12.2](https://github.com/krelinga/drydock/compare/v0.12.1...v0.12.2) (2026-10-13)


### Bug Fixes

* escape invisible and bidi characters in repo-sourced text, on a shared web/src/core ([#153](https://github.com/krelinga/drydock/issues/153)) ([92f5eb2](https://github.com/krelinga/drydock/commit/92f5eb21fa613ea6b3b7337e1e8b06cc839a3bb1))

## [0.12.1](https://github.com/krelinga/drydock/compare/v0.12.0...v0.12.1) (2026-10-13)


### Bug Fixes

* answer 503, not 401, when the session store fails, and sweep the logs for tokens ([#152](https://github.com/krelinga/drydock/issues/152)) ([7a8f7b7](https://github.com/krelinga/drydock/commit/7a8f7b7ae3e75b6d9411776b72ebb782e4e2e8a8))

## [0.12.0](https://github.com/krelinga/drydock/compare/v0.11.0...v0.12.0) (2026-10-13)


### Features

* scoped API tokens on the server (phase T) ([#149](https://github.com/krelinga/drydock/issues/149)) ([cf38b10](https://github.com/krelinga/drydock/commit/cf38b100e6895240e2fd07e93dd98eb04a5a2c5d))
* Settings section for API tokens ([#150](https://github.com/krelinga/drydock/issues/150)) ([fe74708](https://github.com/krelinga/drydock/commit/fe74708c237151e616177b57a28226d7e92e8a2f))

## [0.11.0](https://github.com/krelinga/drydock/compare/v0.10.0...v0.11.0) (2026-10-13)


### Features

* say on the approval card that initializeCommand runs on the host ([#141](https://github.com/krelinga/drydock/issues/141)) ([3393fc3](https://github.com/krelinga/drydock/commit/3393fc370510bf01e330841a87b02957eff22069))
* warn when the workspace root is not mounted nosuid,nodev ([#142](https://github.com/krelinga/drydock/issues/142)) ([a765790](https://github.com/krelinga/drydock/commit/a765790c9d139e9685461320bc171ee04ab07e63))

## [0.10.0](https://github.com/krelinga/drydock/compare/v0.9.2...v0.10.0) (2026-10-10)


### Features

* open a workspace in VS Code, and label its container as a dev container ([#135](https://github.com/krelinga/drydock/issues/135)) ([955b4cf](https://github.com/krelinga/drydock/commit/955b4cff54ec2552c03cb499c15f51a5db0e9c1c))

## [0.9.2](https://github.com/krelinga/drydock/compare/v0.9.1...v0.9.2) (2026-10-09)


### Bug Fixes

* stamp upgrade traffic before the write, and start the watch after the 101 ([#126](https://github.com/krelinga/drydock/issues/126)) ([8098c60](https://github.com/krelinga/drydock/commit/8098c60015b17d58b39c62ca5be92d26f808d0f6))

## [0.9.1](https://github.com/krelinga/drydock/compare/v0.9.0...v0.9.1) (2026-10-09)


### Bug Fixes

* keep the reported discovery state in step with its event, and let a raced read pass ([#124](https://github.com/krelinga/drydock/issues/124)) ([24036bf](https://github.com/krelinga/drydock/commit/24036bf9530b8b541599a4d9845c69124ab38a52))

## [0.9.0](https://github.com/krelinga/drydock/compare/v0.8.0...v0.9.0) (2026-10-09)


### Features

* tell the operator why a preview port can't be reached ([#122](https://github.com/krelinga/drydock/issues/122)) ([c87c2f0](https://github.com/krelinga/drydock/commit/c87c2f0ea347cfc184a7f531b8b97ac5186640be))

## [0.8.0](https://github.com/krelinga/drydock/compare/v0.7.4...v0.8.0) (2026-10-09)


### Features

* discover listening ports in a workspace and list them, off ([#120](https://github.com/krelinga/drydock/issues/120)) ([ad63e6b](https://github.com/krelinga/drydock/commit/ad63e6b508bfaaeff31ddfd7a9acb69802f8513b))


### Bug Fixes

* retire every supervisor-loop write with its owner, and pin the stop-wait bounds ([#118](https://github.com/krelinga/drydock/issues/118)) ([4504ca0](https://github.com/krelinga/drydock/commit/4504ca0abbf27d5f4dd1dd1938d727f03b521cb6))

## [0.7.4](https://github.com/krelinga/drydock/compare/v0.7.3...v0.7.4) (2026-10-09)


### Bug Fixes

* make each supervisor loop the only signaller of its server ([#114](https://github.com/krelinga/drydock/issues/114)) ([a69f732](https://github.com/krelinga/drydock/commit/a69f73299433b71355a6d033cd580b9144bcfd2d))

## [0.7.3](https://github.com/krelinga/drydock/compare/v0.7.2...v0.7.3) (2026-10-09)


### Bug Fixes

* resume session servers after a sign-in as provision jobs, and never lose one beside a park ([#112](https://github.com/krelinga/drydock/issues/112)) ([48f2863](https://github.com/krelinga/drydock/commit/48f28635fdb9e10b83762a395a3b8317336bad2a))

## [0.7.2](https://github.com/krelinga/drydock/compare/v0.7.1...v0.7.2) (2026-10-09)


### Bug Fixes

* remove a cut-off volume-owner helper, by running every helper through one package ([#111](https://github.com/krelinga/drydock/issues/111)) ([f127ce4](https://github.com/krelinga/drydock/commit/f127ce4c712610c8e30eafec523a2f3531754f52))
* run the session supervisors on life.Group, and record starting as a start is asked ([#108](https://github.com/krelinga/drydock/issues/108)) ([6124a29](https://github.com/krelinga/drydock/commit/6124a29f689d7e99dde7de56541a5f2af29c46cd))
* write each row and its event in one commit, for the supervisor and secrets ([#110](https://github.com/krelinga/drydock/issues/110)) ([f0784ba](https://github.com/krelinga/drydock/commit/f0784ba045e02fb9000199982543c5379e69769a))

## [0.7.1](https://github.com/krelinga/drydock/compare/v0.7.0...v0.7.1) (2026-10-09)


### Bug Fixes

* run provision's jobs on life.Group, and leave a paused workspace parked at boot ([#106](https://github.com/krelinga/drydock/issues/106)) ([a8a4a30](https://github.com/krelinga/drydock/commit/a8a4a300f33391388e04361cf286d240aa615da3))

## [0.7.0](https://github.com/krelinga/drydock/compare/v0.6.1...v0.7.0) (2026-10-09)


### Features

* the port registry: enable, open and disable a preview from the workspace page ([#97](https://github.com/krelinga/drydock/issues/97)) ([7598d41](https://github.com/krelinga/drydock/commit/7598d41a455b0f974ac0096f145fd5cb182f1615))


### Bug Fixes

* unpause a paused workspace before stopping its session server ([#96](https://github.com/krelinga/drydock/issues/96)) ([975445d](https://github.com/krelinga/drydock/commit/975445d94acb6baa1f3a8778e1aacfeca1196ca1))

## [0.6.1](https://github.com/krelinga/drydock/compare/v0.6.0...v0.6.1) (2026-10-09)


### Bug Fixes

* accept the daemon's default log configuration on a guarded start ([#94](https://github.com/krelinga/drydock/issues/94)) ([4fa98cb](https://github.com/krelinga/drydock/commit/4fa98cba253259115d86fb53a13df53f1d466cfb))
* make the CLI's empty build context before the docker guard checks it ([#91](https://github.com/krelinga/drydock/issues/91)) ([317f8e2](https://github.com/krelinga/drydock/commit/317f8e294e17c1da53d6c70d2ce71b82b4e5e470))
* never call a paused container's session server stopped ([#93](https://github.com/krelinga/drydock/issues/93)) ([aa51a58](https://github.com/krelinga/drydock/commit/aa51a58391223673768996eebb31927b9974e489))

## [0.6.0](https://github.com/krelinga/drydock/compare/v0.5.0...v0.6.0) (2026-10-09)


### Features

* name the cause and the fix for every §12 failure the UI can show ([#79](https://github.com/krelinga/drydock/issues/79)) ([011cc6b](https://github.com/krelinga/drydock/commit/011cc6ba4bde258213054994d46d42150b1067bc))
* proxy a preview to the container's dev server, websockets included ([#87](https://github.com/krelinga/drydock/issues/87)) ([1bef223](https://github.com/krelinga/drydock/commit/1bef2237937a76674132946456aceebc5168c754))
* show memory and disk on each workspace, and refuse new work on a full disk ([#75](https://github.com/krelinga/drydock/issues/75)) ([5b8575c](https://github.com/krelinga/drydock/commit/5b8575c74c77b2e3f6c91e3029f28016420ee76a))
* sign a device into a preview with a one-time token and a host-only cookie ([#82](https://github.com/krelinga/drydock/issues/82)) ([d5bcb80](https://github.com/krelinga/drydock/commit/d5bcb8081eaa5be7574216e7530ef13f0b67a3f6))


### Bug Fixes

* cancel and wait for a triggered catalog refresh at shutdown ([#83](https://github.com/krelinga/drydock/issues/83)) ([ae90c88](https://github.com/krelinga/drydock/commit/ae90c889f9ad5520056494aafdbf786c11fd0143))
* check the docker arguments devcontainer actually runs against the approval ([#78](https://github.com/krelinga/drydock/issues/78)) ([8bb408d](https://github.com/krelinga/drydock/commit/8bb408d1b9bc7491e9075ed9ad31a213919b8f09))
* settle "Check now" even when the Claude login hasn't changed ([#85](https://github.com/krelinga/drydock/issues/85)) ([f417657](https://github.com/krelinga/drydock/commit/f4176579258c3455d709f4278fe16d902883cbaa))
* settle "Restart session server" when the old server won't stop ([#86](https://github.com/krelinga/drydock/issues/86)) ([d24e350](https://github.com/krelinga/drydock/commit/d24e350fa65929fb6fe6d7cdcf94bac2327afa8f))

## [0.5.0](https://github.com/krelinga/drydock/compare/v0.4.5...v0.5.0) (2026-10-08)


### Features

* serve the preview front door — every preview URL answers 401 and none reaches the API ([#76](https://github.com/krelinga/drydock/issues/76)) ([d5faf61](https://github.com/krelinga/drydock/commit/d5faf61e040de1599713fea65a4f01669d6d9b1a))

## [0.4.5](https://github.com/krelinga/drydock/compare/v0.4.4...v0.4.5) (2026-10-08)


### Bug Fixes

* stop warning that an 8-hour access token is the login expiring ([#74](https://github.com/krelinga/drydock/issues/74)) ([7739cf9](https://github.com/krelinga/drydock/commit/7739cf9866f65a1de7d5f5cdf4ea5a744612576e))

## [0.4.4](https://github.com/krelinga/drydock/compare/v0.4.3...v0.4.4) (2026-10-08)


### Bug Fixes

* close a step left started when Drydock stopped mid-step, at boot ([#72](https://github.com/krelinga/drydock/issues/72)) ([f4f6e11](https://github.com/krelinga/drydock/commit/f4f6e1101b4f5625d646330add823b8833a51184))

## [0.4.3](https://github.com/krelinga/drydock/compare/v0.4.2...v0.4.3) (2026-10-07)


### Bug Fixes

* close the low-severity findings from the post-merge review ([#63](https://github.com/krelinga/drydock/issues/63)) ([fdceed9](https://github.com/krelinga/drydock/commit/fdceed97f1d9deb7caa5ea8116ab544fd4e89d17))
* never leave a login container behind after a cancel, and stop the login PTY test racing docker ps ([#65](https://github.com/krelinga/drydock/issues/65)) ([de507f9](https://github.com/krelinga/drydock/commit/de507f9418eb686030b163e574684971fd02ae7d))

## [0.4.2](https://github.com/krelinga/drydock/compare/v0.4.1...v0.4.2) (2026-10-07)


### Bug Fixes

* bound identity checks, fix the credential volume's owner, and let an expired access token refresh ([#61](https://github.com/krelinga/drydock/issues/61)) ([ce7dcef](https://github.com/krelinga/drydock/commit/ce7dcef88d9130b93470b98ab93d0aeaf48bf077))
* mount each workspace's broker socket directory so a restart does not strand it ([#59](https://github.com/krelinga/drydock/issues/59)) ([2f4cf85](https://github.com/krelinga/drydock/commit/2f4cf85812908555fe4c83ac77be3fca66088180))
* never leave the old binary running after a refused key, and pin the docs to a real release ([#62](https://github.com/krelinga/drydock/issues/62)) ([4c313b0](https://github.com/krelinga/drydock/commit/4c313b09cfc14cea60408d0be08e4ac4cea738e4))
* redact every supervisor log line and drop a removed repository's grants ([#56](https://github.com/krelinga/drydock/issues/56)) ([65a13ce](https://github.com/krelinga/drydock/commit/65a13ceb9c45bd353817de019e27325f9ffb8ab5))
* require operator approval before a dev container config reaches the host ([#58](https://github.com/krelinga/drydock/issues/58)) ([cddbab3](https://github.com/krelinga/drydock/commit/cddbab3c40d31cc0584e227a9ae9c88bf66e8af6))
* settle in-flight actions after a resync and refuse a secret create that would overwrite ([#60](https://github.com/krelinga/drydock/issues/60)) ([c6d117e](https://github.com/krelinga/drydock/commit/c6d117ee5e6e1b566b696a03ac13990071ab6091))

## [0.4.1](https://github.com/krelinga/drydock/compare/v0.4.0...v0.4.1) (2026-10-06)


### Bug Fixes

* never close an event subscription twice when it starts after shutdown ([#54](https://github.com/krelinga/drydock/issues/54)) ([2a50c0e](https://github.com/krelinga/drydock/commit/2a50c0ee4c49b7660553dffaff0523b7f540d1fb))

## [0.4.0](https://github.com/krelinga/drydock/compare/v0.3.0...v0.4.0) (2026-10-06)


### Features

* install Claude Code pinned in the Feature and create the shared credential volume ([#38](https://github.com/krelinga/drydock/issues/38)) ([b57e22a](https://github.com/krelinga/drydock/commit/b57e22a06551ba51a666d4b6977b934bec555d61))
* sign the shared volume into Claude Code from the UI ([#53](https://github.com/krelinga/drydock/issues/53)) ([f975570](https://github.com/krelinga/drydock/commit/f975570cda91093970818e7e55ee5d62a25b1986))
* supervise one remote-control server per workspace and discover its sessions ([#52](https://github.com/krelinga/drydock/issues/52)) ([ec84ceb](https://github.com/krelinga/drydock/commit/ec84cebb881956220f4817aee820a37b73f15b3c))
* watch the shared Claude login and show it fleet-wide ([#37](https://github.com/krelinga/drydock/issues/37)) ([4ab4fc1](https://github.com/krelinga/drydock/commit/4ab4fc19b186497e74c69102294ba6234c2c8757))


### Bug Fixes

* tell a GitHub App permission the broker lacks apart from a revoked repository ([#49](https://github.com/krelinga/drydock/issues/49)) ([069e6f4](https://github.com/krelinga/drydock/commit/069e6f4a9659533458bbbb272934a7b5fac08a81))

## [0.3.0](https://github.com/krelinga/drydock/compare/v0.2.1...v0.3.0) (2026-10-06)


### Features

* let the installer take the secrets master key from a file ([#46](https://github.com/krelinga/drydock/issues/46)) ([fd7ddf9](https://github.com/krelinga/drydock/commit/fd7ddf9b883445cfb06f960ab8810e396c0b85ef))


### Bug Fixes

* send Drydock's real Origin from the UI under its no-referrer policy ([#47](https://github.com/krelinga/drydock/issues/47)) ([fec2486](https://github.com/krelinga/drydock/commit/fec2486f80c9dfeba0478f40c30d637f5e91b1c9))

## [0.2.1](https://github.com/krelinga/drydock/compare/v0.2.0...v0.2.1) (2026-10-06)


### Bug Fixes

* create /etc/drydock before installing the App key on a first install ([#44](https://github.com/krelinga/drydock/issues/44)) ([afdd3f7](https://github.com/krelinga/drydock/commit/afdd3f782f78f5fe9f2bb105172d4b382751caf3))

## [0.2.0](https://github.com/krelinga/drydock/compare/v0.1.0...v0.2.0) (2026-10-05)


### Features

* add the clone button, the workspace card's state, and the workspace detail view ([#23](https://github.com/krelinga/drydock/issues/23)) ([89ec1c8](https://github.com/krelinga/drydock/commit/89ec1c8935f7a1ac1992a2236d6c7f5e01829625))
* add the drydock devcontainer Feature's GitHub half ([#17](https://github.com/krelinga/drydock/issues/17)) ([02ec0f4](https://github.com/krelinga/drydock/commit/02ec0f4395ce63b7673ca69fe43bd405c475505d))
* add the Phase 2 skeleton: event stream, workspace states, boot reconciliation ([#12](https://github.com/krelinga/drydock/issues/12)) ([5aa483c](https://github.com/krelinga/drydock/commit/5aa483c59974581f2c39a4b9854059c10fef6f9e))
* add the secrets UI — list, write-only form, grants, rotate result ([#29](https://github.com/krelinga/drydock/issues/29)) ([5129da0](https://github.com/krelinga/drydock/commit/5129da0425bdf46abcabe618021d030c1c78455f))
* add the Stop, Rebuild and Delete buttons, with the typed-name confirm ([#33](https://github.com/krelinga/drydock/issues/33)) ([d7cc131](https://github.com/krelinga/drydock/commit/d7cc1316aa4257c80952f720f0e5e5586f071855))
* add the stream store, the reducer, and the repository catalog on the home screen ([#20](https://github.com/krelinga/drydock/issues/20)) ([dedff88](https://github.com/krelinga/drydock/commit/dedff8855ead9b89209cfbf4cc07f55b447d2bae))
* add the token broker and its in-container git and gh clients ([#16](https://github.com/krelinga/drydock/issues/16)) ([830b426](https://github.com/krelinga/drydock/commit/830b4264a4ab44e110c538e796271282e7d14aec))
* clone a workspace's repository with no token left behind ([#18](https://github.com/krelinga/drydock/issues/18)) ([f02e1dc](https://github.com/krelinga/drydock/commit/f02e1dc1b04590ea87c1f04733cdb089c26a84ec))
* list the GitHub App's repositories ([#14](https://github.com/krelinga/drydock/issues/14)) ([3b36855](https://github.com/krelinga/drydock/commit/3b368556740bed66c822b4bf48540f428a0ca05d))
* provision a workspace end to end behind POST /api/workspaces ([#25](https://github.com/krelinga/drydock/issues/25)) ([dac8ba6](https://github.com/krelinga/drydock/commit/dac8ba673412fef260675a6b7c2b12ba6e0df41f))
* stop, rebuild and delete a workspace ([#30](https://github.com/krelinga/drydock/issues/30)) ([c54d69d](https://github.com/krelinga/drydock/commit/c54d69d7325079d8a8e3d617a8f4fdc26ce498f7))
* store repository secrets and deliver them before every command ([#24](https://github.com/krelinga/drydock/issues/24)) ([09bd1fd](https://github.com/krelinga/drydock/commit/09bd1fd1bea5c50bb9ef029b3f6d68956d9dd748))


### Bug Fixes

* align the workspace UI with the provisioning backend as built ([#26](https://github.com/krelinga/drydock/issues/26)) ([fd7b0c7](https://github.com/krelinga/drydock/commit/fd7b0c7780699f5deca71cf0772cb8d291379435))
* answer a wrong method with method_not_allowed, not bad_request ([08b5b6b](https://github.com/krelinga/drydock/commit/08b5b6b8d5cb577b7b13504f7a342d97245ab2d1))
* close the gaps the parallel agents found ([#22](https://github.com/krelinga/drydock/issues/22)) ([6c75319](https://github.com/krelinga/drydock/commit/6c75319be691d1d3b6585c3b2306dafa3d74a246))
* fail the secrets prelude closed when the helper cannot run ([#27](https://github.com/krelinga/drydock/issues/27)) ([cc1d0da](https://github.com/krelinga/drydock/commit/cc1d0da34d8a961fac24801d79b2e69d7e6f9fad))
* honour a committed devcontainer-lock.json as VS Code does ([#28](https://github.com/krelinga/drydock/issues/28)) ([ff4a705](https://github.com/krelinga/drydock/commit/ff4a70595bfa4c9e4d00e855b5d698ef3b61df85))
* keep a failed stop and the cap readable after a reload, and sweep stray cleanup helpers at boot ([#39](https://github.com/krelinga/drydock/issues/39)) ([af06fef](https://github.com/krelinga/drydock/commit/af06fefa381fa111163b402c26ac499cb45670c0))
* remove root-owned files on delete, and close a failed run's socket ([#32](https://github.com/krelinga/drydock/issues/32)) ([41fa3fe](https://github.com/krelinga/drydock/commit/41fa3fe04403139a357365d06f5bcbedfdcbe176))
* report undeliverable secrets in the list, edit prose without the value, split the long-reach code ([#31](https://github.com/krelinga/drydock/issues/31)) ([211a642](https://github.com/krelinga/drydock/commit/211a6423fc430f143c278e87c2f8f06a421cdcd1))
* verify installs against a private CA, lowercase the UI host, publish releases once verified ([#40](https://github.com/krelinga/drydock/issues/40)) ([ad812be](https://github.com/krelinga/drydock/commit/ad812be21a685c469c0647d505cb9d3a9cae5e8b))

## 0.1.0 (2026-10-04)


### Features

* add `drydock version` and `passwd --if-unset` for the installer ([8f793a1](https://github.com/krelinga/drydock/commit/8f793a1e9f05919d1da158102b2682ff257e8524))
* add an installer that installs and upgrades from a release ([6c0cf41](https://github.com/krelinga/drydock/commit/6c0cf41cd6dabfbcf339c755b6b5f37937aa6d9f))
