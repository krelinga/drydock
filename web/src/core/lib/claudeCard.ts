// The card's Claude half in the per-workspace mode (per-workspace-claude
// design, *What the operator does*): each workspace's own sign-in and its one
// conversation, read from the workspace's `claude` entity and nothing else —
// never a guess at what a press will do.
//
// It says one line, what it is about, and the buttons that can work now, in
// the order they are offered: Sign in while signed out; New session once
// signed in; View, Restart and End while a session lives. A button that
// cannot work is not shown disabled; it is not shown (frontend §6.6).

import { secretsChanged, sessionLive, type Entities, type Workspace } from '../reducer'
import type { Tone } from './workspaceCard'

/** The presses the Claude half offers. */
export type ClaudeButton = 'signin' | 'new_session' | 'view_session' | 'restart_session' | 'end_session' | 'check_signin'

export interface ClaudeCard {
  line: string
  tone: Tone
  /** Drydock's sentence about the last press, or why nothing is offered. */
  note: string | null
  buttons: ClaudeButton[]
  /** *Claude Code `<version>`*, with the fallback marked; null before a session started. */
  version: string | null
  /** *Restart to apply secret changes*. */
  restartForSecrets: boolean
  /** When the sign-in was last checked; shown with a stopped workspace's state. */
  checkedAt: string | null
}

/** The command the laptop's VS Code terminal attaches with (*The laptop*): the Feature's `drydock attach` (decision 20). */
export const ATTACH_COMMAND = 'drydock attach'

export function claudeCard(w: Workspace, e: Entities): ClaudeCard {
  const c = w.claude
  const running = w.state === 'running'
  const version = c?.version != null ? `Claude Code ${c.version}${c.versionFallback ? ' (the Feature’s fallback)' : ''}` : null
  const base = { note: c?.sessionDetail ?? null, version, restartForSecrets: false, checkedAt: c?.signinCheckedAt ?? null }

  if (!running) {
    // A stopped workspace shows its last sign-in, dated; nothing to press here.
    const line = c?.signin === 'signed_in' ? 'Claude Code was signed in'
      : c?.signin === 'signed_out' ? 'Claude Code was signed out'
        : 'Claude Code'
    return { ...base, line, tone: 'idle', note: null, buttons: [] }
  }
  switch (c?.signin ?? null) {
    case null:
      return { ...base, line: 'Checking Claude Code’s sign-in…', tone: 'busy', buttons: [] }
    case 'unknown':
      return { ...base, line: 'Could not tell whether Claude Code is signed in', tone: 'bad', buttons: ['check_signin', 'signin'] }
    case 'signed_out':
      return { ...base, line: 'Claude Code is signed out', tone: 'bad', buttons: ['signin'] }
    case 'no_organization':
      return {
        ...base, line: 'Signed in without an organization', tone: 'bad', buttons: ['signin'],
        note: base.note ?? 'Remote Control needs your Claude subscription: sign in again and choose it.',
      }
  }
  const restart = sessionLive(c) && secretsChanged(w, e)
  switch (c!.session) {
    case 'running':
      return { ...base, line: 'Session running', tone: 'ok', restartForSecrets: restart, buttons: ['view_session', 'restart_session', 'end_session'] }
    case 'backoff':
      return { ...base, line: 'Session crashed; restarting', tone: 'busy', restartForSecrets: restart, buttons: ['view_session', 'end_session'] }
    case 'parked':
      // The reason is the pane's sentence, which the card does not read.
      return {
        ...base, line: 'Session parked. View session shows why.', tone: 'bad', restartForSecrets: restart,
        buttons: ['view_session', 'restart_session', 'end_session'],
      }
    case 'unknown':
      return { ...base, line: 'Could not read the session’s state', tone: 'bad', buttons: ['view_session', 'restart_session', 'end_session'] }
  }
  // Drydock starting it by itself after a Sign in (decision 19): nobody
  // pressed anything, so no in-flight mark shows it; the server's word does,
  // until the start settles. New session would only be refused meanwhile.
  if (c!.sessionStarting) {
    return { ...base, line: 'Starting the session…', tone: 'busy', buttons: [] }
  }
  // No session (or none observed yet): a New one, or a Restart that resumes
  // the last conversation once there was one.
  const buttons: ClaudeButton[] = c!.sessionStartedAt !== null ? ['new_session', 'restart_session'] : ['new_session']
  return { ...base, line: 'No session', tone: 'idle', buttons }
}
