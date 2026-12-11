// How every command runs (vscode-extension §8.1). The adapter registers each
// command in COMMANDS as `dispatcher.run(id)`, and nothing else, so these
// hold for all of them:
//
//  1. A mutating command, in a window that is neither local nor SSH, sends
//     nothing and runs nothing: it says to do it elsewhere and offers Open in
//     Drydock (rule 1, the primary control).
//  2. Arguments are ignored (rule 2): a handler takes none, so a caller
//     cannot choose a target, a hash or an answer.
//  3. Every command returns undefined (rule 3): no caller can read anything
//     back.
//  4. A failure is shown as core's sentence for its code, never thrown to
//     the caller.

import { ApiError } from '../../web/src/core/errors'
import { NotConfigured, SignInNeeded } from './client'
import { COMMANDS, type CommandDef, type CommandId } from './commands'
import { describeFailure } from './failure'
import { errorLine } from './log'
import type { Log, Opener, Prompter, Settings, Window } from './ports'
import { originOf } from './settings'
import { ELSEWHERE, mayMutate } from './windowRule'

export const OPEN_IN_DRYDOCK = 'Open in Drydock'
export const SIGN_IN = 'Sign In'
/** The one 401 path's sentence (§4.2): the client has already cleared the token. */
export const TOKEN_ENDED = 'Your Drydock token was revoked or has expired. Sign in again with a new one.'

export interface DispatchDeps {
  prompter: Prompter
  window: Window
  opener: Opener
  settings: Settings
  log: Log
  /** Runs Sign In, for the action a SignInNeeded offers. */
  signIn: () => Promise<void>
  /** Node's process.platform, from the adapter (failure.ts). */
  platform?: string
}

/** A command's work. `id` is a workspace id from a tree item, only for a command that takes one. */
export type Handler = (id?: string) => Promise<void>

/** A workspace id as the server writes one: a ULID, and nothing a caller could use to aim elsewhere. */
const WORKSPACE_ID = /^[0-9A-HJKMNP-TV-Z]{26}$/

/**
 * The workspace id a command was given: a tree item's command passes the id
 * itself, and a tree item's context menu passes the node (tree.ts), whose
 * key is the id. Anything else is no id.
 */
function workspaceIdOf(arg: unknown): string | undefined {
  const v = typeof arg === 'string' ? arg
    : arg !== null && typeof arg === 'object' && typeof (arg as { key?: unknown }).key === 'string' ? (arg as { key: string }).key : undefined
  return v !== undefined && WORKSPACE_ID.test(v) ? v : undefined
}

export class Dispatcher {
  constructor(
    private readonly deps: DispatchDeps,
    private readonly handlers: Readonly<Record<CommandId, Handler>>,
  ) {}

  /**
   * The command `id` as VS Code calls it: nothing returned, and arguments
   * ignored — but for a command that takes a workspace id (a read or a
   * connect), which gets its first argument when it is one.
   */
  run(id: CommandId): (...args: unknown[]) => Promise<undefined> {
    const def: CommandDef | undefined = COMMANDS.find((c) => c.id === id)
    if (def === undefined) throw new Error(`unknown command ${id}`)
    return async (...args: unknown[]) => {
      const target = def.takesId === true && !def.mutating ? workspaceIdOf(args[0]) : undefined
      if (def.mutating && !mayMutate(this.deps.window.remoteName())) {
        this.deps.log.info(`${id}: refused in a ${this.deps.window.remoteName() ?? 'local'} window (§8 rule 1)`)
        await this.offerDrydock(ELSEWHERE)
        return undefined
      }
      try {
        await this.handlers[id](target)
      } catch (e) {
        await this.report(id, e)
      }
      return undefined
    }
  }

  private async report(id: CommandId, e: unknown): Promise<void> {
    const p = this.deps.prompter
    if (e instanceof SignInNeeded) {
      if ((await p.message('warning', e.message, [SIGN_IN])) === SIGN_IN) await this.deps.signIn()
      return
    }
    if (e instanceof NotConfigured) {
      await p.message('warning', e.sentence)
      return
    }
    if (e instanceof ApiError && e.status === 401) {
      this.deps.log.warn(`${id}: 401, the stored token was cleared`)
      if ((await p.message('warning', TOKEN_ENDED, [SIGN_IN])) === SIGN_IN) await this.deps.signIn()
      return
    }
    if (e instanceof ApiError) {
      this.deps.log.warn(`${id}: ${errorLine(e)}`)
      await p.message('error', describeFailure(e, this.deps.platform))
      return
    }
    this.deps.log.warn(`${id}: ${errorLine(e)}`)
    await p.message('error', 'Something went wrong in the Drydock extension. Show Log has the details.')
  }

  /** `sentence`, with Open in Drydock when there is a Drydock to open. */
  async offerDrydock(sentence: string): Promise<void> {
    const o = originOf(this.deps.settings.url())
    if (!o.ok) {
      await this.deps.prompter.message('warning', sentence)
      return
    }
    if ((await this.deps.prompter.message('warning', sentence, [OPEN_IN_DRYDOCK])) === OPEN_IN_DRYDOCK) {
      await this.deps.opener.openExternal(o.origin + '/')
    }
  }
}
