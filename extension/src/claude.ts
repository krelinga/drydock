// The per-workspace mode's session presses from the editor (vscode-extension
// §6.1, the owner's decision of 2026-12-17): *Check Claude Sign-in*, *New*,
// *End* and *Restart Claude Session*, so a VS Code-first operator need not
// open Drydock for them. Each is the web card's press (web's ClaudeSection
// and its store) to the letter:
//
//  - Offered only where it can work: the per-workspace mode, a running
//    workspace, and the press in core's claudeCard buttons for that
//    workspace (Check always, there). The pick lists only those; with none,
//    the command says why instead of showing an empty or disabled list. In
//    the shared mode every one is refused with one sentence, before a pick.
//  - Mutating (§8 rule 1): the dispatcher refuses them outside a local or
//    SSH window, and they take no workspace id (rule 2): the operator picks.
//  - End and Restart confirm in a modal (rule 4); New and Check do not.
//  - Settled on the event, never the 202: a session press by its
//    workspace.job (settlesJobOr, with OVER.session's snapshot form), Check
//    by its workspace.claude or workspace.claude_checked (settlesClaudeCheck),
//    under the web store's own mark keys. Then the card's line is said.
//  - A refusal is core's sentence for its code; `not_signed_in` also offers
//    Open in Drydock, where Sign in is, and names the container's own
//    `drydock signin` (per-workspace-claude design, decision 20).
//
// The extension does not show the sign-in state as a feature of its own: the
// line said after a press is the card's, as the tree already words it.

import { ApiError } from '../../web/src/core/errors'
import { claudeCard, type ClaudeButton } from '../../web/src/core/lib/claudeCard'
import { OVER, claudeCheckOverIn, overIn, settlesBy, settlesClaudeCheck, settlesJobOr, type JobKind } from '../../web/src/core/settle'
import type { Entities, Workspace } from '../../web/src/core/reducer'
import { describeFailure } from './failure'
import { OPEN_IN_DRYDOCK, STREAM_ENDED, nameOf, nextChange, offerDrydock, openInDrydock, skewAllows, type FlowDeps } from './flows'
import { perWorkspaceCard, pickText } from './hub'
import type { Live } from './live'
import type { PickItem } from './ports'
import { pathFor } from './routes'

export type ClaudePress = 'check' | 'new' | 'end' | 'restart'

/** Said after `not_signed_in`: the sign-in a VS Code-first operator can run without Drydock's page. */
export const IN_CONTAINER_SIGNIN = 'Or run drydock signin in a terminal of the workspace’s container: once it ends signed in, the session starts.'

/** The press each of the card's buttons is; the card's other buttons (Sign in, View) are Drydock's terminal. */
const FROM_CARD: Partial<Record<ClaudeButton, ClaudePress>> = {
  new_session: 'new', end_session: 'end', restart_session: 'restart',
}

/** The web store's in-flight keys, so a press here and one on a card are one press. */
export const claudeSessionKey = (id: string) => `workspace:${id}:claude-session`
export const claudeCheckKey = (id: string) => `workspace:${id}:claude-check`

export const SHARED =
  'This Drydock shares one Claude Code login across every workspace, so a workspace has no Claude session of its own to check, start, end or restart. Drydock shows its session server.'
export const MODE_UNKNOWN =
  'Drydock has not said which Claude Code mode it runs, so no workspace\'s own Claude session can be checked, started, ended or restarted from here. Drydock shows each workspace\'s Claude Code.'
export const ALREADY = 'that is already in progress.'

interface PressDef {
  route: 'workspaces.claude.check' | 'workspaces.session.new' | 'workspaces.session.end' | 'workspaces.session.restart'
  method: 'POST' | 'DELETE'
  job: JobKind | null
  placeHolder: string
  /** What the command says when no workspace can take the press now. */
  none: string
  /** The progress notification's title, for a workspace's name. */
  doing: (name: string) => string
  /** The modal (§8 rule 4), for a workspace's name; none for New and Check. */
  confirm?: { text: (name: string) => string; action: string }
}

export const PRESSES: Record<ClaudePress, PressDef> = {
  check: {
    route: 'workspaces.claude.check', method: 'POST', job: null,
    placeHolder: 'Check Claude Code\'s sign-in in a running workspace',
    none: 'No workspace is running, so there is no Claude Code sign-in to check.',
    doing: (n) => `Drydock: checking Claude Code's sign-in in ${n}`,
  },
  new: {
    route: 'workspaces.session.new', method: 'POST', job: 'session_new',
    placeHolder: 'Start a new Claude session in a workspace',
    none: 'No running workspace can start a new Claude session now: one must be signed in, with no session running. Drydock shows each one\'s sign-in.',
    doing: (n) => `Drydock: starting a Claude session in ${n}`,
  },
  end: {
    route: 'workspaces.session.end', method: 'DELETE', job: 'session_end',
    placeHolder: 'End the Claude session in a workspace',
    none: 'No running workspace has a Claude session to end.',
    doing: (n) => `Drydock: ending the Claude session in ${n}`,
    confirm: {
      text: (n) => `End the Claude session in ${n}? Claude Code stops, and its Remote Control session is archived. Restart Claude Session resumes the newest conversation later.`,
      action: 'End session',
    },
  },
  restart: {
    route: 'workspaces.session.restart', method: 'POST', job: 'session_restart',
    placeHolder: 'Restart the Claude session in a workspace',
    none: 'No running workspace has a Claude session to restart.',
    doing: (n) => `Drydock: restarting the Claude session in ${n}`,
    confirm: {
      text: (n) => `Restart the Claude session in ${n}? Claude Code stops, then starts again and resumes the newest conversation in the folder.`,
      action: 'Restart session',
    },
  },
}

/**
 * The presses workspace `w` offers now, in the order of `PRESSES`: none
 * outside the per-workspace mode or a running workspace; there, Check always,
 * and New, End and Restart exactly when core's claudeCard shows them.
 */
export function claudePresses(w: Workspace, e: Entities, perWorkspace: boolean): ClaudePress[] {
  if (w.state !== 'running' || e.gone[w.id] !== undefined || !perWorkspaceCard(w, perWorkspace)) return []
  const card = new Set(claudeCard(w, e).buttons.flatMap((b) => FROM_CARD[b] ?? []))
  return (Object.keys(PRESSES) as ClaudePress[]).filter((p) => p === 'check' || card.has(p))
}

/** Whether this Drydock runs the per-workspace mode, as far as the window knows. */
export function perWorkspaceMode(live: Pick<Live, 'perWorkspace' | 'entities'>): boolean {
  return live.perWorkspace || Object.values(live.entities.workspaces).some((w) => w.claude !== null)
}

/** The workspaces offering `press`, for its pick. */
export function pressItems(e: Entities, press: ClaudePress, perWorkspace: boolean): PickItem<string>[] {
  return Object.values(e.workspaces)
    .filter((w) => claudePresses(w, e, perWorkspace).includes(press))
    .map((w) => ({ w, name: pickText(w.fullName ?? (w.repositoryId !== null ? e.repos[w.repositoryId]?.fullName : undefined) ?? w.id) }))
    .sort((a, b) => a.name.localeCompare(b.name))
    .map(({ w, name }) => ({ label: `$(vm-running) ${name}`, description: pickText(claudeCard(w, e).line), value: w.id }))
}

/**
 * The palette's context keys (package.json `commandPalette`): a press is
 * listed while the window does not yet know (no live stream), and once it
 * does, only when some workspace offers it; never in the shared mode.
 */
export function claudeContext(live: Pick<Live, 'perWorkspace' | 'entities' | 'meta' | 'streaming'>): Record<string, boolean> {
  const per = perWorkspaceMode(live)
  const offered = new Set(Object.values(live.entities.workspaces).flatMap((w) => claudePresses(w, live.entities, per)))
  return {
    'drydock.claudeShared': !per && live.meta?.claude_mode === 'shared',
    'drydock.claudeKnown': live.streaming && live.meta !== null,
    'drydock.claudeCheck': offered.has('check'),
    'drydock.claudeNew': offered.has('new'),
    'drydock.claudeEnd': offered.has('end'),
    'drydock.claudeRestart': offered.has('restart'),
  }
}

/** drydock.checkClaudeSignIn, newClaudeSession, endClaudeSession, restartClaudeSession. */
export async function claudePress(d: FlowDeps, press: ClaudePress): Promise<void> {
  const def = PRESSES[press]
  const release = await d.live.hold()
  try {
    const per = perWorkspaceMode(d.live)
    if (!per) {
      // Shared only when the server said so (as claudeContext reads it); a
      // server that has not said (no handshake yet, or an older one) is not.
      await offerDrydock(d, 'info', d.live.meta?.claude_mode === 'shared' ? SHARED : MODE_UNKNOWN)
      return
    }
    if (!(await skewAllows(d))) return
    const items = pressItems(d.live.entities, press, per)
    if (items.length === 0) {
      await offerDrydock(d, 'info', def.none)
      return
    }
    const id = await d.prompter.pick(items, { placeHolder: def.placeHolder })
    if (id === undefined) return
    const offered = () => {
      const w = d.live.entities.workspaces[id]
      return w !== undefined && claudePresses(w, d.live.entities, perWorkspaceMode(d.live)).includes(press)
    }
    const name = () => nameOf(d.live.entities, d.live.entities.workspaces[id])
    // The pick may have been open a while: what it offered may not hold now.
    if (!offered()) {
      await offerDrydock(d, 'info', `${name()} cannot do that now.${lineOf(d, id)}`, id)
      return
    }
    if (def.confirm !== undefined && !(await d.prompter.confirm(def.confirm.text(name()), def.confirm.action))) return
    const key = press === 'check' ? claudeCheckKey(id) : claudeSessionKey(id)
    if (d.live.marks.has(key)) {
      await d.prompter.message('info', `${name()}: ${ALREADY}`)
      return
    }
    const since = d.live.entities.lastEventId
    if (def.job === null) {
      d.live.marks.begin(key, settlesClaudeCheck(id, since), claudeCheckOverIn(id, d.live.entities.workspaces[id]?.claude?.signinCheckedAt ?? null))
    } else {
      d.live.marks.begin(key, settlesJobOr(id, def.job, since, settlesBy(id, OVER.session)), overIn(id, OVER.session))
    }
    try {
      await d.client.send(def.method, pathFor(def.route, { id }))
      d.live.marks.accepted(key)
    } catch (e) {
      d.live.marks.end(key)
      if (e instanceof ApiError && e.code === 'not_signed_in') {
        // Sign in is Drydock's terminal, which no token reaches.
        d.log.warn(`${def.route}: not_signed_in`)
        if ((await d.prompter.message('warning', `${describeFailure(e, undefined)} ${IN_CONTAINER_SIGNIN}`, [OPEN_IN_DRYDOCK])) === OPEN_IN_DRYDOCK) await openInDrydock(d, id)
        return
      }
      throw e
    }
    d.log.info(`${def.route} for workspace ${id}`)
    let dismissed = false
    await d.prompter.progress(def.doing(name()), async (_report, isDismissed) => {
      while (d.live.marks.has(key) && d.live.streaming) {
        if (isDismissed()) {
          dismissed = true
          return
        }
        await nextChange(d, 1_000)
      }
    })
    // Dismissed: the press goes on in Drydock, but nothing here waits for it
    // any more, so its mark ends now rather than hold the window's stream
    // open (live.ts) until its event; a second press meets the server's
    // own in_progress.
    if (dismissed) {
      d.live.marks.end(key)
      return
    }
    // A stopped stream takes every mark with it (live.ts) and will carry no
    // settling event: say why, never the card's line as if it had settled.
    if (!d.live.streaming) {
      d.live.marks.end(key)
      await d.prompter.message('warning', `Stopped waiting for ${name()}: ${STREAM_ENDED[d.live.endedBy ?? 'closed']}`)
      return
    }
    const w = d.live.entities.workspaces[id]
    if (w === undefined || d.live.entities.gone[id] !== undefined) {
      await d.prompter.message('info', `${name()} was deleted.`)
      return
    }
    const card = claudeCard(w, d.live.entities)
    await d.prompter.message(card.tone === 'bad' ? 'warning' : 'info', `${name()}: ${card.line}.${card.note !== null ? ` ${card.note}` : ''}`)
  } finally {
    release()
  }
}

/** ` <the card's line>.` for workspace `id`, or nothing when it has none. */
function lineOf(d: FlowDeps, id: string): string {
  const w = d.live.entities.workspaces[id]
  return w === undefined ? '' : ` ${claudeCard(w, d.live.entities).line}.`
}
